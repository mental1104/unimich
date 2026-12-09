package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// maintenanceFailureStore 在存储边界返回真实可辨认错误；用于检查路由拒绝/取消及上层异常传播。
type maintenanceFailureStore struct {
	calls     int
	failure   error
	updatedAt time.Time
}

// CleanupWorkerNotifications 记录调用并返回注入错误，不修改时间参数或伪造成功。
func (s *maintenanceFailureStore) CleanupWorkerNotifications(context.Context, time.Time, time.Time, time.Time, time.Time) (int64, error) {
	s.calls++
	return 0, s.failure
}

// SyncWorkerUserUsage 记录用量重算调用；返回与通知路径相同的注入错误。
func (s *maintenanceFailureStore) SyncWorkerUserUsage(_ context.Context, now time.Time) (int64, error) {
	s.calls++
	s.updatedAt = now
	return 0, s.failure
}

// CleanupExpiredSessions 让已有会话用例使用同一错误边界，验证 void 结果没有变成 success。
func (s *maintenanceFailureStore) CleanupExpiredSessions(context.Context, time.Time, time.Time) (int64, error) {
	s.calls++
	return 0, s.failure
}

// CleanupWorkerAuthChallenges 记录挑战清理并返回统一错误，时间含义由差分夹具验证。
func (s *maintenanceFailureStore) CleanupWorkerAuthChallenges(context.Context, time.Time) (int64, error) {
	s.calls++
	return 0, s.failure
}

// CleanupWorkerTags 记录空标签清理并返回统一错误。
func (s *maintenanceFailureStore) CleanupWorkerTags(context.Context) (int64, error) {
	s.calls++
	return 0, s.failure
}

// RemoveNonTimelineMemoryAssets 记录记忆关联清理，错误必须阻止第二条语句。
func (s *maintenanceFailureStore) RemoveNonTimelineMemoryAssets(context.Context) error {
	s.calls++
	return s.failure
}

// CleanupOldWorkerMemories 记录记忆主体清理，保留 void 业务结果。
func (s *maintenanceFailureStore) CleanupOldWorkerMemories(context.Context, time.Time) (int64, error) {
	s.calls++
	return 0, s.failure
}

// TestBackgroundMaintenanceBoundaries 验证未知/取消任务绝不访问数据库，以及原 void/success 结果和错误链保留。
// t 接收每个任务的明确断言；数据库 SQL 的真实行为由独立 PostgreSQL 差分验证。
func TestBackgroundMaintenanceBoundaries(t *testing.T) {
	store := &maintenanceFailureStore{failure: errors.New("maintenance store unavailable")}
	// 原 Date 只保留毫秒，注入更精细的 Go 时钟以验证写入时间不会引入亚毫秒差异。
	instant := time.Date(2026, 12, 8, 12, 0, 0, 123456789, time.UTC)
	service := NewBackgroundMaintenance(store, store, func() time.Time { return instant })
	for _, job := range []ports.QueuedJob{{Name: "UserSyncUsage", Queue: "nikonPairing"}, {Name: "AssetDelete", Queue: "backgroundTask"}} {
		if _, err := service.HandleWorkerJob(context.Background(), job); err == nil {
			t.Fatal("Unimplemented task was acknowledged")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Name: "UserSyncUsage", Queue: "backgroundTask"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Cancellation lost: %v", err)
	}
	if store.calls != 0 {
		t.Fatal("Rejected task accessed database")
	}
	for _, name := range []string{"SessionCleanup", "NotificationsCleanup", "UserSyncUsage", "AuthChallengeCleanup", "TagCleanup", "MemoryCleanup"} {
		outcome, err := service.HandleWorkerJob(context.Background(), ports.QueuedJob{Name: name, Queue: "backgroundTask"})
		if !errors.Is(err, store.failure) || outcome != "" {
			t.Fatalf("%s swallowed failure: %q %v", name, outcome, err)
		}
	}
	store.failure = nil
	for _, name := range []string{"SessionCleanup", "NotificationsCleanup", "UserSyncUsage", "AuthChallengeCleanup", "TagCleanup", "MemoryCleanup"} {
		outcome, err := service.HandleWorkerJob(context.Background(), ports.QueuedJob{Name: name, Queue: "backgroundTask"})
		want := domain.WorkerJobOutcome("")
		if name == "UserSyncUsage" || name == "AuthChallengeCleanup" || name == "TagCleanup" {
			want = domain.WorkerJobSuccess
		}
		if err != nil || outcome != want {
			t.Fatalf("%s changed original result: %q %v", name, outcome, err)
		}
	}
	if !store.updatedAt.Equal(time.Date(2026, 12, 8, 12, 0, 0, 123000000, time.UTC)) {
		t.Fatalf("Worker timestamp changed JavaScript Date precision: %v", store.updatedAt)
	}
}
