package ports

import (
	"context"
	"iter"
	"time"
)

// WorkerTrashPolicy 是每次任务重新读取的回收站策略，不缓存配置或接受任务负载覆盖。
type WorkerTrashPolicy struct {
	Enabled bool
	Days    int
}

// WorkerTrashConfig 从原完整配置投影策略；ctx 控制配置文件/数据库读取，错误向调用方返回。
type WorkerTrashConfig interface {
	WorkerTrashPolicy(ctx context.Context) (WorkerTrashPolicy, error)
}

// WorkerTrashMode 区分时间筛选与显式永久删除状态，避免将两种任务错误合并为同一过滤条件。
type WorkerTrashMode uint8

const (
	WorkerTrashExpired WorkerTrashMode = iota + 1
	WorkerTrashDeleted
)

// WorkerTrashSelection 只允许原两种筛选；Expired 使用 Cutoff（包含边界），Deleted 忽略 Cutoff。
type WorkerTrashSelection struct {
	Mode   WorkerTrashMode
	Cutoff time.Time
}

// WorkerTrashStore 流式读取候选 ID；迭代停止必须关闭 rows/释放连接，不把整个图库加载到内存。
type WorkerTrashStore interface {
	// WorkerTrashAssets 在 ctx 下使用 selection 的原条件、单语句快照及未指定排序；错误只产出一次后结束。
	WorkerTrashAssets(ctx context.Context, selection WorkerTrashSelection) iter.Seq2[string, error]
}

// WorkerAssetDeleteJobs 只投递原 AssetDelete，不在当前任务内删除任何文件、业务记录或清空队列。
type WorkerAssetDeleteJobs interface {
	// QueueWorkerAssetDeletes 按 ids 顺序 addBulk，data 为 id/deleteOnDisk:true，无自定义 jobId 或去重键。
	QueueWorkerAssetDeletes(ctx context.Context, ids []string) error
}
