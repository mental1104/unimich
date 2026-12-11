package ports

import (
	"context"
	"time"
)

// WorkerDeletionFile 是删除快照中的已登记派生文件；顺序保留原 getAssetFiles.find 的首条匹配规则。
type WorkerDeletionFile struct {
	Type   string `json:"type"`
	Path   string `json:"path"`
	Edited bool   `json:"isEdited"`
}

// WorkerDeletionStack 保留原查询定义的非封面、timeline 且 status!=deleted 的成员。
type WorkerDeletionStack struct {
	ID        string   `json:"id"`
	PrimaryID string   `json:"primaryAssetId"`
	Members   []string `json:"members"`
}

// WorkerDeletionAsset 是删除前单语句快照；Size 按原 to_json→JS Number 转换，Backup 包含空 bytea 的存在性。
type WorkerDeletionAsset struct {
	ID                   string               `json:"id"`
	OwnerID              string               `json:"ownerId"`
	OriginalPath         string               `json:"originalPath"`
	RetainedOriginalPath string               `json:"retainedOriginalPath,omitempty"`
	LibraryID            *string              `json:"libraryId"`
	MotionID             *string              `json:"livePhotoVideoId"`
	Offline              bool                 `json:"isOffline"`
	Backup               bool                 `json:"backup"`
	Size                 float64              `json:"size"`
	Stack                *WorkerDeletionStack `json:"stack"`
	Files                []WorkerDeletionFile `json:"files"`
}

// WorkerAssetDeletionStore 保留删除路径每个独立提交及原筛选；不得跨整个任务开启新事务。
type WorkerAssetDeletionStore interface {
	// WorkerAssetForDeletion 在 ctx 下读取精确 id，缺失返回 nil,nil；不自动按 owner/status 过滤。
	WorkerAssetForDeletion(ctx context.Context, id string) (*WorkerDeletionAsset, error)
	// DeleteWorkerStack 删除快照所指叠放，数据库按既有 FK 清理成员引用。
	DeleteWorkerStack(ctx context.Context, id string) error
	// PromoteWorkerStack 更新 id 自身及 primaryAssetId；并发缺失时返回原 no result 错误。
	PromoteWorkerStack(ctx context.Context, id, primary string) error
	// RemoveWorkerAsset 删除精确 id，保留原 FK/触发器；读取后并发缺失不额外失败。
	RemoveWorkerAsset(ctx context.Context, id string) error
	// DecrementWorkerAssetUsage 仅调整有效 owner 用量，size 为原 JS Number，now 保留毫秒精度。
	DecrementWorkerAssetUsage(ctx context.Context, owner string, size float64, now time.Time) error
	// WorkerMotionReferences 返回仍引用 motion 的全部资产数，不增加状态/owner 过滤。
	WorkerMotionReferences(ctx context.Context, motion string) (int64, error)
	// ClearWorkerOriginalMoves 删除 asset 的 original 移动历史，不清理其他路径种类。
	ClearWorkerOriginalMoves(ctx context.Context, asset string) error
}

// WorkerAssetDeletionJobs 产生原后续任务；motion 的 nil deleteOnDisk 保留原 undefined 省略语义。
type WorkerAssetDeletionJobs interface {
	QueueWorkerMotionDelete(ctx context.Context, id string, deleteOnDisk *bool) error
	DeleteAssetFiles(ctx context.Context, paths []string) error
}

// WorkerAssetDeletionNotifications 发送原用户房间通知；同步错误返回，异步传输失败沿用原尽力通知语义。
type WorkerAssetDeletionNotifications interface {
	NotifyWorkerAssetDeleted(ctx context.Context, owner, id string) error
}
