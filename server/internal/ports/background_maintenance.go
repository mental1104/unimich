package ports

import (
	"context"
	"time"
)

// BackgroundMaintenanceStore 定义后台通知保留及配额重算的数据库边界；不拥有连接或文件。
type BackgroundMaintenanceStore interface {
	// CleanupWorkerNotifications 在 ctx 下删除符合原三分支条件的通知，返回直接删除行数。
	// deletedBefore/recentReadAfter/oldReadBefore/oldUnreadBefore 均为排他时间界；保留原 NULL 比较行为。
	CleanupWorkerNotifications(ctx context.Context, deletedBefore, recentReadAfter, oldReadBefore, oldUnreadBefore time.Time) (int64, error)
	// SyncWorkerUserUsage 在 ctx 下重算所有有效用户的上传资产用量并写 updatedAt=now。
	// 返回更新用户数；已软删除用户及外部库资产按原规则排除，数据库错误返回调用方。
	SyncWorkerUserUsage(ctx context.Context, now time.Time) (int64, error)
	// CleanupWorkerAuthChallenges 删除 expiresAt <= now 的挑战，返回行数；ctx 取消时停止执行。
	CleanupWorkerAuthChallenges(ctx context.Context, now time.Time) (int64, error)
	// CleanupWorkerTags 删除闭包后代中没有任何资产引用的标签；返回删除行数，保留祖先标签。
	CleanupWorkerTags(ctx context.Context) (int64, error)
	// RemoveNonTimelineMemoryAssets 移除非 timeline 资产的记忆关联，不删除资产；单条语句独立提交。
	RemoveNonTimelineMemoryAssets(ctx context.Context) error
	// CleanupOldWorkerMemories 删除 createdAt < cutoff 的未保存记忆；保留原独立语句提交边界。
	CleanupOldWorkerMemories(ctx context.Context, cutoff time.Time) (int64, error)
}
