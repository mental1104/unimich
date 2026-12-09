package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"testing"
)

// indexStoreFixture 显式保存测试证据，避免用空队列状态冒充存量已核验。
type indexStoreFixture struct {
	sources       []domain.ContentInventorySource
	valid         map[string]bool
	failSeal      bool
	seals, writes int
}

// InventorySources 以稳定 UUID 游标返回本测试来源；ctx 取消立即失败。
func (s *indexStoreFixture) InventorySources(ctx context.Context, after string, limit int) ([]domain.ContentInventorySource, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := []domain.ContentInventorySource{}
	for _, source := range s.sources {
		if source.ID > after {
			out = append(out, source)
			if len(out) == limit {
				break
			}
		}
	}
	return out, nil
}

// RecordInventory 保存成功状态，失败条目仍未核验；模拟同版本写入成功。
func (s *indexStoreFixture) RecordInventory(ctx context.Context, r domain.ContentInventoryRecord) (bool, error) {
	s.writes++
	s.valid[r.Source.ID] = r.Failure == ""
	return true, nil
}

// InventoryPendingCount 统计本夹具全部未核验源，不依赖任务已完成数量。
func (s *indexStoreFixture) InventoryPendingCount(ctx context.Context) (int64, error) {
	var n int64
	for _, source := range s.sources {
		if !s.valid[source.ID] {
			n++
		}
	}
	return n, nil
}

// PlanContentIndex 返回本测试的固定范围，不读取实际文件。
func (s *indexStoreFixture) PlanContentIndex(ctx context.Context) ([]domain.ContentIndexRange, error) {
	return []domain.ContentIndexRange{{After: "00000000-0000-0000-0000-000000000000", Through: "ffffffff-ffff-ffff-ffff-ffffffffffff"}}, nil
}

// ContentIndexCounts 从夹具持久证据计算进度。
func (s *indexStoreFixture) ContentIndexCounts(ctx context.Context) (domain.ContentIndexCounts, error) {
	n, _ := s.InventoryPendingCount(ctx)
	return domain.ContentIndexCounts{Total: int64(len(s.sources)), Ready: int64(len(s.sources)) - n, Pending: n, Sealed: s.seals > 0}, nil
}

// ContentIndexSignature 只对已完成的相同源返回可复用证据。
func (s *indexStoreFixture) ContentIndexSignature(ctx context.Context, source domain.ContentInventorySource, signature string) (bool, error) {
	return s.valid[source.ID], nil
}

// SealInventory 拒绝未覆盖或显式模拟的封存错误，成功才增加封存次数。
func (s *indexStoreFixture) SealInventory(ctx context.Context) error {
	n, _ := s.InventoryPendingCount(ctx)
	if n > 0 || s.failSeal {
		return errors.New("Unresolved inventory")
	}
	s.seals++
	return nil
}

// indexFilesFixture 记录真实计算次数，允许模拟单文件解析失败。
type indexFilesFixture struct {
	bad   string
	reads int
}

// InventorySignature 返回稳定测试签名，不替代首次指纹计算。
func (s *indexFilesFixture) InventorySignature(ctx context.Context, source domain.ContentInventorySource) (string, error) {
	return "stable", ctx.Err()
}

// InspectInventory 模拟完整读取；bad 文件保留失败码，其他文件生成可持久证据。
func (s *indexFilesFixture) InspectInventory(ctx context.Context, source domain.ContentInventorySource) (domain.ContentInventoryRecord, error) {
	s.reads++
	out := domain.ContentInventoryRecord{Source: source, Signature: "stable"}
	if source.ID == s.bad {
		out.Failure = "fingerprint-failed"
	}
	return out, ctx.Err()
}

// TestContentIndexRetryAndSeal 验证失败批次可重入、成功文件复用、覆盖补齐和封存失败均不越过门禁。
func TestContentIndexRetryAndSeal(t *testing.T) {
	ctx := context.Background()
	store := &indexStoreFixture{sources: []domain.ContentInventorySource{{ID: "10000000-0000-0000-0000-000000000000"}, {ID: "20000000-0000-0000-0000-000000000000"}}, valid: map[string]bool{}}
	files := &indexFilesFixture{bad: store.sources[1].ID}
	r := domain.ContentIndexRange{After: "00000000-0000-0000-0000-000000000000", Through: store.sources[1].ID, Seal: true}
	checkpoints := 0
	checkpoint := func(any) error { checkpoints++; return nil }
	if _, err := RunContentIndexNode(ctx, store, files, "scan", r, checkpoint); err == nil {
		t.Fatal("Failed file allowed batch completion")
	}
	if _, err := RunContentIndexNode(ctx, store, files, "finish", r, checkpoint); err == nil || store.seals != 0 {
		t.Fatal("Unresolved source allowed seal")
	}
	files.bad = ""
	if _, err := RunContentIndexNode(ctx, store, files, "scan", r, checkpoint); err != nil {
		t.Fatal(err)
	}
	if files.reads != 3 || store.writes != 3 || checkpoints != 4 {
		t.Fatal("Retry reread verified unchanged content or lost checkpoint")
	}
	// 旧上传在批次计划后新增资产；覆盖节点必须补算，不能只相信原批次列表。
	store.sources = append(store.sources, domain.ContentInventorySource{ID: "30000000-0000-0000-0000-000000000000"})
	if _, err := RunContentIndexNode(ctx, store, files, "coverage", r, checkpoint); err != nil {
		t.Fatal(err)
	}
	if files.reads != 4 {
		t.Fatal("Coverage did not repair late source")
	}
	store.failSeal = true
	if _, err := RunContentIndexNode(ctx, store, files, "finish", r, checkpoint); err == nil {
		t.Fatal("Seal error hidden")
	}
	store.failSeal = false
	if _, err := RunContentIndexNode(ctx, store, files, "finish", r, checkpoint); err != nil || store.seals != 1 {
		t.Fatal("Verified inventory did not seal")
	}
	r.Sample = true
	if _, err := RunContentIndexNode(ctx, store, files, "finish", r, checkpoint); err != nil || store.seals != 1 {
		t.Fatal("Sample changed global seal")
	}
}
