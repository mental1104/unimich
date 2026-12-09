package ports

import (
	"context"
	"iter"
)

// WorkerSidecarFile 保留原侧车快照的路径和编辑标记；编辑版不能代替原始 sidecar。
type WorkerSidecarFile struct {
	Path     string
	IsEdited bool
}

// WorkerSidecarAsset 是只读资产快照，Files 保留原无排序查询的全部侧车条目。
type WorkerSidecarAsset struct {
	ID, OriginalPath string
	Files            []WorkerSidecarFile
}

// WorkerSidecarStore 在 ctx 下流式选择或更新已有侧车引用；不修改原片与编辑锁。
type WorkerSidecarStore interface {
	// WorkerSidecarAssets 的 force 仅控制“存在任意侧车”排除条件，迭代停止必须释放连接。
	WorkerSidecarAssets(ctx context.Context, force bool) iter.Seq2[string, error]
	// WorkerSidecarAsset 返回 id 的快照；缺失返回 nil，软删除和隐藏资产仍可读取。
	WorkerSidecarAsset(ctx context.Context, id string) (*WorkerSidecarAsset, error)
	// SaveWorkerSidecar 只 upsert id 的原始侧车 path，保留其他文件标记。
	SaveWorkerSidecar(ctx context.Context, id, path string) error
	// DeleteWorkerSidecars 删除 id 的全部 sidecar 引用，包括编辑版，保持原 deleteFile 未指定 edited 的语义。
	DeleteWorkerSidecars(ctx context.Context, id string) error
}

// WorkerSidecarReadability 只探测数据库候选路径的 R_OK；不存在/权限等文件错误为 false，ctx 取消返回错误。
type WorkerSidecarReadability interface {
	WorkerSidecarReadable(ctx context.Context, path string) (bool, error)
}

// WorkerSidecarCheckJobs 按 ids 顺序批量产生 SidecarCheck，无额外去重或资产过滤。
type WorkerSidecarCheckJobs interface {
	QueueWorkerSidecarChecks(ctx context.Context, ids []string) error
}
