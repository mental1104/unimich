package application

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// personCleanupBoundaryStore 记录阶段和分批；gate 仅用于证明超阈值分批确实并行启动。
type personCleanupBoundaryStore struct {
	mutex   sync.Mutex
	groups  []string
	calls   []string
	failAt  string
	failure error
	started chan int
	gate    chan struct{}
}

// record 记录 name 阶段，按 failAt 返回保留身份的错误；互斥保护并发分批记录。
func (s *personCleanupBoundaryStore) record(name string) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.calls = append(s.calls, name)
	if s.failAt == name {
		return s.failure
	}
	return nil
}

// WorkerPeopleWithoutFaces 返回合成组列表，供阶段顺序/批次边界测试，不构造 SQL 结果。
func (s *personCleanupBoundaryStore) WorkerPeopleWithoutFaces(context.Context) ([]string, error) {
	return s.groups, s.record("select")
}

// DeleteWorkerPersonVersions 记录批次长度；有 gate 时报告已启动并等待，ctx 取消必须解除等待。
func (s *personCleanupBoundaryStore) DeleteWorkerPersonVersions(ctx context.Context, groups []string) ([]ports.WorkerPersonThumbnail, error) {
	err := s.record("versions")
	if s.started != nil {
		s.started <- len(groups)
		select {
		case <-s.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, err
}

// DeleteWorkerEmptyPersonGroups 记录清理空组阶段，返回注入错误阻止聚类阶段。
func (s *personCleanupBoundaryStore) DeleteWorkerEmptyPersonGroups(context.Context) (int64, error) {
	return 0, s.record("empty")
}

// DeleteWorkerOrphanedClusterGroups 记录最终聚类阶段，供结果与错误传播断言。
func (s *personCleanupBoundaryStore) DeleteWorkerOrphanedClusterGroups(context.Context) (int64, error) {
	return 0, s.record("clusters")
}

// personCleanupNoFiles 拒绝未由数据库删除结果返回的任何文件操作。
type personCleanupNoFiles struct{}

// RemovePersonThumbnail 在本组无返回文件夹具中不应被调用，返回明确错误防止错误路径被静默忽略。
func (personCleanupNoFiles) RemovePersonThumbnail(context.Context, string, string, string) error {
	return errors.New("Unexpected person file deletion")
}

// TestPersonCleanupBoundaries 验证取消/错误/未知任务不会越过阶段边界，空列表仍清理空组和聚类。
// t 接收明确调用序列；SQL 和真实文件效果由 PostgreSQL/Node 差分负责。
func TestPersonCleanupBoundaries(t *testing.T) {
	for _, fixture := range []struct {
		failure string
		groups  []string
		want    []string
	}{
		{"select", []string{"group"}, []string{"select"}},
		{"versions", []string{"group"}, []string{"select", "versions"}},
		{"empty", []string{"group"}, []string{"select", "versions", "empty"}},
		{"clusters", []string{"group"}, []string{"select", "versions", "empty", "clusters"}},
		{"", nil, []string{"select", "empty", "clusters"}},
	} {
		t.Run(fixture.failure+"-stage", func(t *testing.T) {
			failure := errors.New("person cleanup store failure")
			store := &personCleanupBoundaryStore{groups: fixture.groups, failAt: fixture.failure, failure: failure}
			service := NewPersonCleanup(store, personCleanupNoFiles{})
			outcome, err := service.HandleWorkerJob(context.Background(), ports.QueuedJob{Queue: "backgroundTask", Name: "PersonCleanup"})
			if fixture.failure != "" {
				if !errors.Is(err, failure) || outcome != "" {
					t.Fatalf("Lost stage error: %q %v", outcome, err)
				}
			} else if err != nil || outcome != domain.WorkerJobSuccess {
				t.Fatalf("Empty cleanup failed: %q %v", outcome, err)
			}
			if !reflect.DeepEqual(store.calls, fixture.want) {
				t.Fatalf("Stage boundary changed: %v, want %v", store.calls, fixture.want)
			}
		})
	}
	store := &personCleanupBoundaryStore{}
	service := NewPersonCleanup(store, personCleanupNoFiles{})
	for _, job := range []ports.QueuedJob{{Name: "AssetDelete", Queue: "backgroundTask"}, {Name: "PersonCleanup", Queue: "nikonPairing"}} {
		if _, err := service.HandleWorkerJob(context.Background(), job); err == nil {
			t.Fatal("Unknown task acknowledged")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "PersonCleanup"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Lost cancellation: %v", err)
	}
	if len(store.calls) != 0 {
		t.Fatal("Rejected task accessed store")
	}
}

// TestPersonCleanupChunkConcurrency 在 65500 原分批阈值两侧检查并行启动，防止改成串行或丢失尾批。
// t 只验证编排边界；不将此端口夹具当成 65501 组真实 SQL 的容量验收。
func TestPersonCleanupChunkConcurrency(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	store := &personCleanupBoundaryStore{groups: make([]string, 65501), started: make(chan int, 2), gate: make(chan struct{})}
	defer close(store.gate)
	service := NewPersonCleanup(store, personCleanupNoFiles{})
	done := make(chan error, 1)
	go func() {
		_, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "PersonCleanup"})
		done <- err
	}()
	lengths := []int{}
	for index := 0; index < 2; index++ {
		select {
		case length := <-store.started:
			lengths = append(lengths, length)
		case <-ctx.Done():
			t.Fatal("Chunk concurrency did not start both batches")
		}
	}
	if !(lengths[0] == 65500 && lengths[1] == 1 || lengths[0] == 1 && lengths[1] == 65500) {
		t.Fatalf("Chunk boundary changed: %v", lengths)
	}
	// 两次发送分别释放已开始的批次；defer close 也能在中途断言失败时解除等待。
	for index := 0; index < 2; index++ {
		select {
		case store.gate <- struct{}{}:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
