package ports

import "context"

// AssetLifecycleEvents 将已持久化的回收站状态通知本人连接，不承担永久删除的 worker 终态通知。
type AssetLifecycleEvents interface {
	// AssetsTrashed 在 ctx 下向 userID 房间发送 ids 数组；错误向调用方返回。
	AssetsTrashed(ctx context.Context, userID string, ids []string) error
	// AssetsRestored 在 ctx 下向 userID 房间发送指定恢复请求的原 ids 数组。
	AssetsRestored(ctx context.Context, userID string, ids []string) error
}

// AssetLifecycleStore 定义回收站状态写入，不在 API 进程中直接删除数据库资产或媒体文件。
type AssetLifecycleStore interface {
	BackupDeletions(ctx context.Context, userID string) ([]string, error)
	// MutableAssetIDs 在 ctx 下返回 userID 拥有的 ids，elevated 只放开本人的 locked 资产。
	MutableAssetIDs(ctx context.Context, userID string, ids []string, elevated bool) ([]string, error)
	// TrashAssets 在 ctx 下更新 userID 的精确 ids，force 决定 status=deleted 或 trashed，始终设置 deletedAt。
	TrashAssets(ctx context.Context, userID string, ids []string, force bool) error
	// RestoreAssets 在 ctx 下恢复 userID 的 ids 中实际 trashed 的记录，返回真实更新数量。
	RestoreAssets(ctx context.Context, userID string, ids []string) (int64, error)
	// RestoreTrash 在 ctx 下仅恢复 userID 的 trashed 记录，不恢复已安排永久删除的 deleted 记录。
	RestoreTrash(ctx context.Context, userID string) (int64, error)
	// EmptyTrash 在 ctx 下只把 userID 的 trashed 记录标成 deleted，返回本账号更新数量。
	EmptyTrash(ctx context.Context, userID string) (int64, error)
}

// AssetDeletionJobs 将数据库已标记的 deleted 资源交给原 worker，不手写原片/副本删除规则。
type AssetDeletionJobs interface {
	// EmptyAssetTrash 在 ctx 下投递原 AssetEmptyTrash，返回任务 ID；实际 AssetDelete/FileDelete 由 worker 安排。
	EmptyAssetTrash(ctx context.Context) (string, error)
}
