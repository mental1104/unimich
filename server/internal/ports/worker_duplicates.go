package ports

import (
	"context"
	"iter"
	"time"
)

// WorkerDuplicatePolicy 是当前原完整配置的只读投影；Enabled 同时包含 ML/CLIP/重复检测三个开关。
type WorkerDuplicatePolicy struct {
	Enabled     bool
	MaxDistance float64
}

// WorkerDuplicateConfig 由共享缓存读取完整配置，cached=false 强制刷新，错误不能伪装成停用。
type WorkerDuplicateConfig interface {
	WorkerDuplicatePolicy(ctx context.Context, cached bool) (WorkerDuplicatePolicy, error)
}

// WorkerDuplicateAsset 是原单资产查询快照；Embedding 保留原向量文本，nil 表示缺少 smart_search 行。
type WorkerDuplicateAsset struct {
	ID, Type, OwnerID, Visibility   string
	DuplicateID, StackID, Embedding *string
}

// WorkerDuplicateCandidate 保留数据库距离排序后的邻近资产与已有分组，不在 Go 中重算向量距离。
type WorkerDuplicateCandidate struct {
	AssetID     string
	DuplicateID *string
}

// WorkerDuplicateStore 保留流式生成、原 1000 锁、向量搜索事务与独立合并/状态提交；不修改媒体文件。
type WorkerDuplicateStore interface {
	// WithWorkerDuplicateLock 取得进程门和 1000 会话锁后执行 callback；退出前清理锁，ctx 取消停止等待。
	WithWorkerDuplicateLock(ctx context.Context, callback func() error) error
	// WorkerDuplicateAssets 的 force 仅控制是否依赖未检测状态；调用方停止迭代必须释放查询连接。
	WorkerDuplicateAssets(ctx context.Context, force bool) iter.Seq2[string, error]
	// WorkerDuplicateAsset 读取 id 的资产/向量；缺失为 nil，不能额外排除软删除资产。
	WorkerDuplicateAsset(ctx context.Context, id string) (*WorkerDuplicateAsset, error)
	// SearchWorkerDuplicates 接收已有非空 Embedding 的 asset 和余弦 maxDistance，按原距离次序返回最多 64 项。
	SearchWorkerDuplicates(ctx context.Context, asset WorkerDuplicateAsset, maxDistance float64) ([]WorkerDuplicateCandidate, error)
	// MergeWorkerDuplicates 把 ids 及 sourceGroups 的全部成员设为 target，不添加 owner/visibility 限制。
	MergeWorkerDuplicates(ctx context.Context, target string, ids, sourceGroups []string) error
	// ClearWorkerDuplicate 仅清除 id 的 duplicateId，不清理同组其他成员。
	ClearWorkerDuplicate(ctx context.Context, id string) error
	// MarkWorkerDuplicatesDetected 对 ids 独立提交毫秒 now，其他阶段时间列必须保留。
	MarkWorkerDuplicatesDetected(ctx context.Context, ids []string, now time.Time) error
	// QueueWorkerDuplicateTasks 为 ids 提交排队时间 now，递增旧代次但保留尝试次数。
	QueueWorkerDuplicateTasks(ctx context.Context, ids []string, now time.Time) error
	// FailWorkerDuplicateTask 只尽力标记单个 id 的 cause；错误传播供调用方忽略，不回滚其他行。
	FailWorkerDuplicateTask(ctx context.Context, id string, cause error) error
}

// WorkerDuplicateJobs 只批量投递原 AssetDetectDuplicates，每项使用原三次尝试/指数退避，不按资产 id 去重。
type WorkerDuplicateJobs interface {
	QueueWorkerDuplicateDetections(ctx context.Context, ids []string) error
}
