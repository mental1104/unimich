package ports

import (
	"context"
	"errors"
	"time"
)

// ErrWorkerMetadataChecksumConflict 仅表示原两个资产checksum唯一键冲突，其他SQL失败不能进入复查恢复。
var ErrWorkerMetadataChecksumConflict = errors.New("worker metadata checksum conflict")

// WorkerMetadataMotionAsset 是原motion/LivePhoto查询实际需要的身份和路径，不筛除归档、软删或离线行。
type WorkerMetadataMotionAsset struct{ ID, OwnerID, OriginalPath, Visibility string }

// WorkerMetadataMotionCreate 保存新派生VIDEO必须字段；IsExternal沿原默认false，不继承照片的外部状态。
type WorkerMetadataMotionCreate struct {
	ID, OwnerID, OriginalPath, OriginalFileName string
	LibraryID                                   *string
	Checksum                                    []byte
	Dates                                       WorkerMetadataDates
	ModifiedAt                                  time.Time
}

// WorkerMetadataMotionStore 保留原各步独立提交以及checksum冲突恢复；不以数据库事务掩盖文件/用量部分提交。
type WorkerMetadataMotionStore interface {
	FindWorkerMetadataLive(context.Context, WorkerMetadataAsset, string) (*WorkerMetadataMotionAsset, error)
	FindWorkerMetadataMotion(context.Context, string, *string, []byte) (*WorkerMetadataMotionAsset, error)
	WorkerMetadataMotionByID(context.Context, string) (*WorkerMetadataMotionAsset, error)
	CreateWorkerMetadataMotion(context.Context, WorkerMetadataMotionCreate) (WorkerMetadataMotionAsset, error)
	AddWorkerMetadataMotionUsage(context.Context, string, int64, time.Time) error
	HideWorkerMetadataMotion(context.Context, string) error
	LinkWorkerMetadataMotion(context.Context, string, string) error
	RemoveWorkerMetadataMotionAlbums(context.Context, string) error
	QueueWorkerMetadataEncodeTask(context.Context, string, time.Time) error
	FailWorkerMetadataEncodeTask(context.Context, string, error, time.Time) error
}

// WorkerMetadataMotionFiles 在ctx下只读取已选择原片范围，创建路径由原StorageCore派生；不存在检测沿原F_OK降级false。
type WorkerMetadataMotionFiles interface {
	ReadWorkerMetadataMotion(context.Context, string, int64, int64) ([]byte, error)
	WorkerMetadataMotionExists(context.Context, string) bool
	WriteWorkerMetadataMotion(context.Context, string, []byte) error
	EnsureWorkerFolders(context.Context, string) error
}

// WorkerMetadataMotionJobs 只产生原删除与编码任务；传入false也应保留deleteOnDisk字段，不能擅自删除原片。
type WorkerMetadataMotionJobs interface {
	// WorkerMetadataMotionEncodeEnabled读取角色静态停用策略，默认videoConversion停用时必须连阶段记账一起跳过。
	WorkerMetadataMotionEncodeEnabled() bool
	QueueWorkerMotionDelete(context.Context, string, *bool) error
	QueueWorkerMetadataMotionEncode(context.Context, string) error
}

// WorkerMetadataHideEvents 向原owner发布唯一AssetHide监听事件，可直接复用现有Socket.IO实现。
type WorkerMetadataHideEvents interface {
	AssetHidden(context.Context, string, string) error
}

// WorkerMetadataMotionPaths 复用原派生文件命名与旧motion目录前缀判定，不对用户原片任意开启磁盘删除。
type WorkerMetadataMotionPaths interface {
	WorkerAndroidMotionPath(string, string) string
	WorkerIsAndroidMotionPath(string) bool
}
