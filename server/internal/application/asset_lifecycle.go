package application

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"time"
)

// AssetLifecycle 实现删除/恢复状态迁移；媒体、引用原貌和磁盘清理继续交给原 worker。
type AssetLifecycle struct {
	store  ports.AssetLifecycleStore
	jobs   ports.AssetDeletionJobs
	events ports.AssetLifecycleEvents
}

// NewAssetLifecycle 为 store/jobs/events 构造用例；events 负责本人通知，不创建定时任务或清空队列。
func NewAssetLifecycle(store ports.AssetLifecycleStore, jobs ports.AssetDeletionJobs, events ports.AssetLifecycleEvents) *AssetLifecycle {
	return &AssetLifecycle{store: store, jobs: jobs, events: events}
}

// requireOwner 在 ctx 下确认 actor 对 ids 全部具有 asset.delete 权限，任何失败都发生在状态写入之前。
func (s *AssetLifecycle) requireOwner(ctx context.Context, actor domain.Actor, ids []string) error {
	elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
	allowed, e := s.store.MutableAssetIDs(ctx, actor.User.ID, ids, elevated)
	if e != nil {
		return e
	}
	canModify := stringSet(allowed)
	for _, id := range ids {
		if !canModify[id] {
			return fault(domain.Invalid, "Not found or no asset.delete access")
		}
	}
	return nil
}

// Delete 在 ctx 下为 actor 的 ids 标记删除，force 为真时投递原 AssetEmptyTrash，不能用 HTTP 204 代替后台终态。
func (s *AssetLifecycle) Delete(ctx context.Context, actor domain.Actor, ids []string, force bool) error {
	if e := s.requireOwner(ctx, actor, ids); e != nil {
		return e
	}
	if e := s.store.TrashAssets(ctx, actor.User.ID, ids, force); e != nil {
		return e
	}
	if force {
		_, e := s.jobs.EmptyAssetTrash(ctx)
		return e
	}
	return s.events.AssetsTrashed(ctx, actor.User.ID, ids)
}

// Restore 在 ctx 下恢复 actor 的指定 ids，返回原 API 的输入长度计数，重复/已 active 的 ID 仍按输入计算。
func (s *AssetLifecycle) Restore(ctx context.Context, actor domain.Actor, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	if e := s.requireOwner(ctx, actor, ids); e != nil {
		return 0, e
	}
	if _, e := s.store.RestoreAssets(ctx, actor.User.ID, ids); e != nil {
		return 0, e
	}
	// 与原 AssetRestoreAll 一样在写入后通知输入列表；恢复整个回收站的入口不发此事件。
	if e := s.events.AssetsRestored(ctx, actor.User.ID, ids); e != nil {
		return 0, e
	}
	return int64(len(ids)), nil
}

// RestoreAll 在 ctx 下恢复 actor 自己的回收站记录，包括历史 active+deletedAt；返回实际更新数量。
// 只同步删除状态，不修改 isOffline，不将缺失文件误报为在线，也不恢复待永久删除的记录。
func (s *AssetLifecycle) RestoreAll(ctx context.Context, actor domain.Actor) (int64, error) {
	return s.store.RestoreTrash(ctx, actor.User.ID)
}

// Empty 在 ctx 下只标记 actor 的回收站（含历史 deletedAt 标记）；不改离线字段或其他用户状态。
// 有状态变化时仍由原 worker 扫描已 deleted 的任务，不直接在接口中移除原片。
func (s *AssetLifecycle) Empty(ctx context.Context, actor domain.Actor) (int64, error) {
	count, e := s.store.EmptyTrash(ctx, actor.User.ID)
	if e != nil {
		return 0, e
	}
	if count > 0 {
		if _, e = s.jobs.EmptyAssetTrash(ctx); e != nil {
			return 0, e
		}
	}
	return count, nil
}

func (s *AssetLifecycle) BackupDeletions(ctx context.Context, actor domain.Actor) ([]string, error) {
	return s.store.BackupDeletions(ctx, actor.User.ID)
}
