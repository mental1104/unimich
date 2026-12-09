package ports

import (
	"context"
	"encoding/json"
	"iter"
	"time"
)

// WorkerIntegrityItem 保留原完整性作业的报告/路径/归属投影；nil UUID与checksum表示原null或未加载。
// ID用于删除报告，ReportID用于refresh候选；两者不能擅自合并成同一个JSON键。
type WorkerIntegrityItem struct {
	ID          string  `json:"id,omitempty"`
	ReportID    *string `json:"reportId,omitempty"`
	Path        string  `json:"path"`
	AssetID     *string `json:"assetId"`
	FileAssetID *string `json:"fileAssetId"`
	Checksum    *string `json:"checksum,omitempty"`
}

// WorkerIntegrityReportWrite 只插入原报告公开引用，冲突时由存储仅更新两个引用而保留id/createdAt。
type WorkerIntegrityReportWrite struct {
	Type, Path           string
	AssetID, FileAssetID *string
}

// WorkerIntegrityChecksumAsset 是原按createdAt升序的内部未删资产，不按校验算法或可见性改变筛选。
type WorkerIntegrityChecksumAsset struct {
	AssetID, Path string
	Checksum      []byte
	CreatedAt     time.Time
	ReportID      *string
}

// WorkerIntegrityPolicy 投影原checksum限时毫秒数与资产比例；主体仍按严格>条件在处理完一项后检查。
type WorkerIntegrityPolicy struct{ TimeLimitMS, PercentageLimit float64 }

// WorkerIntegrityConfig 读取角色共享完整配置缓存，不另持默认值；ctx取消与配置错误向调用方传播。
type WorkerIntegrityConfig interface {
	WorkerIntegrityPolicy(context.Context) (WorkerIntegrityPolicy, error)
}

// WorkerIntegrityStore 保留原报告/资产/候选流的独立提交，不在应用层把整个作业包装为事务。
// 所有ctx控制数据库取消；流提前停止必须回收行和连接。
type WorkerIntegrityStore interface {
	WorkerIntegrityReports(context.Context, string, bool) iter.Seq2[WorkerIntegrityItem, error]
	WorkerIntegrityMissingPaths(context.Context) iter.Seq2[WorkerIntegrityItem, error]
	WorkerIntegrityChecksumAssets(context.Context, *time.Time) iter.Seq2[WorkerIntegrityChecksumAsset, error]
	WorkerIntegrityDeleteCandidates(context.Context, string, *string, bool) iter.Seq2[WorkerIntegrityItem, error]
	WorkerIntegrityAssetPaths(context.Context, []string) ([]string, error)
	WorkerIntegrityFilePaths(context.Context, []string) ([]string, error)
	WorkerIntegrityPersonPaths(context.Context, []string) ([]string, error)
	WorkerIntegrityTrackedPaths(context.Context, []string) ([]string, error)
	CreateWorkerIntegrityReports(context.Context, []WorkerIntegrityReportWrite) error
	DeleteWorkerIntegrityReports(context.Context, []string) error
	WorkerIntegrityAssetCount(context.Context) (int64, error)
	WorkerIntegrityCheckpoint(context.Context) (json.RawMessage, error)
	SaveWorkerIntegrityCheckpoint(context.Context, *time.Time) error
	TrashWorkerIntegrityAssets(context.Context, []string, time.Time) error
	DeleteWorkerIntegrityAssetFiles(context.Context, []string) error
}

// WorkerIntegrityFiles 执行原stat/只读sha1/walk/unlink；仅DeleteReports的无引用路径分支允许unlink，不递归删除。
type WorkerIntegrityFiles interface {
	StatWorkerIntegrity(context.Context, string) error
	HashWorkerIntegrity(context.Context, string) ([]byte, error)
	WalkWorkerIntegrity(context.Context, []string, int) iter.Seq2[[]string, error]
	UnlinkWorkerIntegrity(context.Context, string) error
}

// WorkerIntegrityJobs 只生产原integrityCheck信封；无额外去重和重试，payload保留空/null字段区别。
type WorkerIntegrityJobs interface {
	QueueWorkerIntegrity(context.Context, string, json.RawMessage) error
}

// WorkerIntegrityEvents 执行原AssetTrashAll监听者；固定空userId也必须发送原事件，不能省略为无副作用。
type WorkerIntegrityEvents interface {
	WorkerIntegrityAssetsTrashed(context.Context, []string) error
}
