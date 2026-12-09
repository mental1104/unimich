package ports

import (
	"context"
	"iter"
	"time"
)

// WorkerSmartSearchPolicy 是共享完整配置的 ML/CLIP 投影；ModelName 保留原请求中的完整名称。
type WorkerSmartSearchPolicy struct {
	Enabled   bool
	ModelName string
}

// WorkerSmartSearchConfig 保留 withCache 语义；false 必须刷新配置。
type WorkerSmartSearchConfig interface {
	WorkerSmartSearchPolicy(context.Context, bool) (WorkerSmartSearchPolicy, error)
}

// WorkerSmartSearchFile 按原数据库 files 顺序携带候选；编辑预览优先，不自行排序。
type WorkerSmartSearchFile struct {
	Path     string
	IsEdited bool
}

// WorkerSmartSearchAsset 是原单资产快照，不额外排除软删除和 locked。
type WorkerSmartSearchAsset struct {
	ID, Visibility string
	Files          []WorkerSmartSearchFile
}

// WorkerSmartSearchStore 保留原流式候选、维数重置及模型锁等待边界。
type WorkerSmartSearchStore interface {
	WorkerSmartSearchAssets(context.Context, bool) iter.Seq2[string, error]
	WorkerSmartSearchAsset(context.Context, string) (*WorkerSmartSearchAsset, error)
	ResetWorkerSmartSearchDimension(context.Context, int) error
	WaitWorkerSmartSearchDimension(context.Context) error
	UpsertWorkerSmartSearch(context.Context, string, string) error
	QueueWorkerSmartSearchTasks(context.Context, []string, time.Time) error
	FailWorkerSmartSearchTask(context.Context, string, error) error
}

// WorkerSmartSearchJobs 生产原 SmartSearch，使用三次有界重试，不按资产额外去重。
type WorkerSmartSearchJobs interface {
	QueueWorkerSmartSearch(context.Context, []string) error
}

// WorkerSmartSearchEncoder 在 ctx 下从真实预览文件调用原视觉 CLIP 协议，返回数据库向量文本。
type WorkerSmartSearchEncoder interface {
	EncodeWorkerSmartSearch(ctx context.Context, path, modelName string) (string, error)
}
