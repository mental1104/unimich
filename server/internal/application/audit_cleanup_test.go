package application

import (
	"context"
	"errors"
	"testing"

	"github.com/mental1104/immich/server/internal/ports"
)

// auditCancellationStore 在第一次已提交操作后通知取消，验证下一个审计表不会继续执行。
type auditCancellationStore struct {
	calls   int
	cancel  context.CancelFunc
	failure error
}

// CleanupWorkerAudit 记录调用，必要时触发 cancel，返回注入错误保留上层 errors.Is 关系。
func (s *auditCancellationStore) CleanupWorkerAudit(context.Context, ports.WorkerAuditTable) (int64, error) {
	s.calls++
	if s.cancel != nil {
		s.cancel()
	}
	return 0, s.failure
}

// TestAuditCleanupCancellation 检查任务守卫、取消到达时的跨表停止及存储错误身份，不重复模拟 SQL。
// t 的真实数据库边界/顺序由独立原版差分覆盖，这里只检查取消没有被吞掉。
func TestAuditCleanupCancellation(t *testing.T) {
	store := &auditCancellationStore{}
	service := NewAuditCleanup(store)
	for _, job := range []ports.QueuedJob{{Queue: "nikonPairing", Name: "AuditTableCleanup"}, {Queue: "backgroundTask", Name: "AssetDelete"}} {
		if _, err := service.HandleWorkerJob(context.Background(), job); err == nil {
			t.Fatal("Unknown audit job acknowledged")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "AuditTableCleanup"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Cancellation lost: %v", err)
	}
	if store.calls != 0 {
		t.Fatal("Rejected job accessed store")
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	store.cancel = cancel
	outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "AuditTableCleanup"})
	if !errors.Is(err, context.Canceled) || outcome != "" || store.calls != 1 {
		t.Fatalf("Cleanup continued after cancellation: %q %v calls=%d", outcome, err, store.calls)
	}
	store.cancel = nil
	store.failure = errors.New("audit store unavailable")
	store.calls = 0
	if _, err := service.HandleWorkerJob(context.Background(), ports.QueuedJob{Queue: "backgroundTask", Name: "AuditTableCleanup"}); !errors.Is(err, store.failure) || store.calls != 1 {
		t.Fatalf("Cleanup swallowed store error: %v calls=%d", err, store.calls)
	}
}
