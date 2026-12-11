package application

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// orderedStoreFixture 在并发测试中串行保护持久证据；plan 模拟数据库已经固定的时间倒序。
type orderedStoreFixture struct {
	indexStoreFixture
	mu   sync.Mutex
	plan []domain.ContentInventoryOrder
}

// PlanOrderedInventory 返回独立排序快照，ctx 取消立即失败。
func (s *orderedStoreFixture) PlanOrderedInventory(ctx context.Context) ([]domain.ContentInventoryOrder, error) {
	return append([]domain.ContentInventoryOrder(nil), s.plan...), ctx.Err()
}

// InventorySource 仅按 id 读取合成来源；不存在时拒绝，ctx 取消保持原错误。
func (s *orderedStoreFixture) InventorySource(ctx context.Context, id string) (domain.ContentInventorySource, error) {
	if err := ctx.Err(); err != nil {
		return domain.ContentInventorySource{}, err
	}
	for _, source := range s.sources {
		if source.ID == id {
			return source, nil
		}
	}
	return domain.ContentInventorySource{}, errors.New("Missing synthetic source")
}

// ContentIndexSignature 在锁内读取有效证据，模拟生产的并发安全数据库查询。
func (s *orderedStoreFixture) ContentIndexSignature(ctx context.Context, source domain.ContentInventorySource, signature string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.indexStoreFixture.ContentIndexSignature(ctx, source, signature)
}

// RecordInventory 在锁内保存单文件状态，不允许并发测试的 map 发生数据竞争。
func (s *orderedStoreFixture) RecordInventory(ctx context.Context, record domain.ContentInventoryRecord) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.indexStoreFixture.RecordInventory(ctx, record)
}

// orderedFilesFixture 用 started 观察首次计算，用 release 阻塞照片以检查跨类型屏障。
type orderedFilesFixture struct {
	started chan string
	release <-chan struct{}
	bad     string
}

// InventorySignature 返回稳定合成签名，不读取生产文件。
func (s *orderedFilesFixture) InventorySignature(ctx context.Context, source domain.ContentInventorySource) (string, error) {
	return "stable", ctx.Err()
}

// InspectInventory 报告 id 后可阻塞照片；ctx 取消立即退出，bad 模拟可持久化的文件失败。
func (s *orderedFilesFixture) InspectInventory(ctx context.Context, source domain.ContentInventorySource) (domain.ContentInventoryRecord, error) {
	s.started <- source.ID
	if s.release != nil && source.ID != "video" {
		select {
		case <-s.release:
		case <-ctx.Done():
			return domain.ContentInventoryRecord{}, ctx.Err()
		}
	}
	out := domain.ContentInventoryRecord{Source: source, Signature: "stable"}
	if source.ID == s.bad {
		out.Failure = "fingerprint-failed"
	}
	return out, ctx.Err()
}

// TestOrderedInventoryPhotoBarrier 验证照片仍在途时视频不能开始，单文件失败保留且不饿死视频。
// t 只观察合成来源、完成摘要及未发生封存，不访问图库、数据库或网络。
func TestOrderedInventoryPhotoBarrier(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	store := &orderedStoreFixture{indexStoreFixture: indexStoreFixture{valid: map[string]bool{}, sources: []domain.ContentInventorySource{{ID: "new-photo"}, {ID: "old-photo"}, {ID: "video"}}}, plan: []domain.ContentInventoryOrder{{ID: "new-photo", Type: "IMAGE"}, {ID: "old-photo", Type: "IMAGE"}, {ID: "video", Type: "VIDEO"}}}
	started := make(chan string, 3)
	release := make(chan struct{})
	factory := func(context.Context) (ports.ContentIndexFiles, func()) {
		return &orderedFilesFixture{started: started, release: release, bad: "old-photo"}, func() {}
	}
	done := make(chan error, 1)
	var summary ContentInventorySummary
	go func() {
		var err error
		summary, err = RunOrderedContentInventory(ctx, store, 2, factory, func(any) error { return ctx.Err() })
		done <- err
	}()
	for range 2 {
		select {
		case id := <-started:
			if id == "video" {
				t.Fatal("Video overtook a photo")
			}
		case <-ctx.Done():
			t.Fatal("Photos did not start")
		}
	}
	select {
	case <-started:
		t.Fatal("Video started before photo barrier")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("Ordered inventory did not finish")
	}
	if summary.Scanned != 3 || summary.Verified != 2 || summary.Failed != 1 || store.seals != 0 {
		t.Fatal("Incorrect evidence or implicit seal")
	}
}

// TestOrderedInventoryOrderReuseAndCancel 验证单协程精确领取顺序、重入复用及检查点取消不启动视频。
func TestOrderedInventoryOrderReuseAndCancel(t *testing.T) {
	for _, stop := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		store := &orderedStoreFixture{indexStoreFixture: indexStoreFixture{valid: map[string]bool{"ready": true}, sources: []domain.ContentInventorySource{{ID: "ready"}, {ID: "new"}, {ID: "old"}, {ID: "video"}}}, plan: []domain.ContentInventoryOrder{{ID: "ready", Type: "IMAGE"}, {ID: "new", Type: "IMAGE"}, {ID: "old", Type: "IMAGE"}, {ID: "video", Type: "VIDEO"}}}
		started := make(chan string, 4)
		factory := func(context.Context) (ports.ContentIndexFiles, func()) {
			return &orderedFilesFixture{started: started}, func() {}
		}
		checkpoint := func(any) error {
			if stop {
				cancel()
			}
			return ctx.Err()
		}
		summary, err := RunOrderedContentInventory(ctx, store, 1, factory, checkpoint)
		cancel()
		if stop {
			if !errors.Is(err, context.Canceled) || len(started) != 0 {
				t.Fatal("Cancellation read additional sources")
			}
			continue
		}
		if err != nil || summary.Verified != 4 || store.writes != 3 {
			t.Fatal("Ready evidence was not reused")
		}
		for _, want := range []string{"new", "old", "video"} {
			if got := <-started; got != want {
				t.Fatal("Capture order changed")
			}
		}
	}
}

// pendingStoreFixture 把既有持久成功项排除，不把失败记录或已变化的源算作成功。
type pendingStoreFixture struct{ orderedStoreFixture }

func (s *pendingStoreFixture) PlanPendingInventory(ctx context.Context) ([]domain.ContentInventoryOrder, error) {
	var pending []domain.ContentInventoryOrder
	for _, item := range s.plan {
		if !s.valid[item.ID] {
			pending = append(pending, item)
		}
	}
	return pending, ctx.Err()
}

// TestPendingInventoryRetainsCompletedMedia 验证恢复不读已完成照片/视频，失败保留但不饿死视频。
func TestPendingInventoryRetainsCompletedMedia(t *testing.T) {
	store := &pendingStoreFixture{orderedStoreFixture: orderedStoreFixture{indexStoreFixture: indexStoreFixture{valid: map[string]bool{"photo": true, "old-video": true}, sources: []domain.ContentInventorySource{{ID: "photo"}, {ID: "failed-photo"}, {ID: "old-video"}, {ID: "video"}}}, plan: []domain.ContentInventoryOrder{{ID: "photo", Type: "IMAGE"}, {ID: "failed-photo", Type: "IMAGE"}, {ID: "old-video", Type: "VIDEO"}, {ID: "video", Type: "VIDEO"}}}}
	started := make(chan string, 10)
	factory := func(context.Context) (ports.ContentIndexFiles, func()) {
		return &orderedFilesFixture{started: started, bad: "failed-photo"}, func() {}
	}
	summary, err := RunPendingContentInventory(context.Background(), store, 1, factory, func(any) error { return nil })
	if err != nil || summary.Scanned != 2 || summary.Failed != 1 || summary.Verified != 1 {
		t.Fatal("Resume lost failures or repeated completed work", summary, err)
	}
	if first, second := <-started, <-started; first != "failed-photo" || second != "video" || len(started) != 0 {
		t.Fatal("Completed media was recalculated", first, second)
	}
	summary, err = RunPendingContentInventory(context.Background(), store, 1, factory, func(any) error { return nil })
	if err != nil || summary.Scanned != 1 || summary.Failed != 1 || <-started != "failed-photo" || len(started) != 0 || store.seals != 0 {
		t.Fatal("Restart repeated a completed video or hid failure", summary, err)
	}
}
