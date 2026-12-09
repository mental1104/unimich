package postgres

import (
	"context"
	"time"

	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/ports"
)

var _ ports.BackgroundMaintenanceStore = (*IdentityStore)(nil)

// CleanupWorkerNotifications 执行原单条原子删除；四个时间参数均为排他界，不拥有或关闭连接。
// ctx 控制取消，返回删除行数及与 Node pg.message 一致的数据库错误。
func (s *IdentityStore) CleanupWorkerNotifications(ctx context.Context, deletedBefore, recentReadAfter, oldReadBefore, oldUnreadBefore time.Time) (int64, error) {
	n, err := s.queries.CleanupWorkerNotifications(ctx, sqlcgen.CleanupWorkerNotificationsParams{DeletedBefore: deletedBefore, RecentReadAfter: recentReadAfter, OldReadBefore: oldReadBefore, OldUnreadBefore: oldUnreadBefore})
	return n, workerStoreFailure(err)
}

// SyncWorkerUserUsage 在 ctx 下原子重算所有有效用户，now 作为原应用生成的 updatedAt。
// 返回更新行数及原 PG 错误消息；不额外更改资产、文件或配额上限。
func (s *IdentityStore) SyncWorkerUserUsage(ctx context.Context, now time.Time) (int64, error) {
	n, err := s.queries.SyncWorkerUserUsage(ctx, now)
	return n, workerStoreFailure(err)
}

// CleanupWorkerAuthChallenges 以 now 为包含边界删除挑战，返回行数或可辨认的原 PG 错误。
func (s *IdentityStore) CleanupWorkerAuthChallenges(ctx context.Context, now time.Time) (int64, error) {
	n, err := s.queries.CleanupWorkerAuthChallenges(ctx, now)
	return n, workerStoreFailure(err)
}

// CleanupWorkerTags 在 ctx 下单语句清理无资产后代的标签；数据库负责原外键级联。
func (s *IdentityStore) CleanupWorkerTags(ctx context.Context) (int64, error) {
	n, err := s.queries.CleanupWorkerTags(ctx)
	return n, workerStoreFailure(err)
}

// RemoveNonTimelineMemoryAssets 在 ctx 下独立提交关联清理，不启动跨整个 MemoryCleanup 的事务。
func (s *IdentityStore) RemoveNonTimelineMemoryAssets(ctx context.Context) error {
	return workerStoreFailure(s.queries.RemoveNonTimelineWorkerMemoryAssets(ctx))
}

// CleanupOldWorkerMemories 只删除严格早于 cutoff 且未保存的记忆，返回删除行数或数据库错误。
func (s *IdentityStore) CleanupOldWorkerMemories(ctx context.Context, cutoff time.Time) (int64, error) {
	n, err := s.queries.CleanupOldWorkerMemories(ctx, cutoff)
	return n, workerStoreFailure(err)
}
