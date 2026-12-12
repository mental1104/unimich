package domain

// WorkerJobOutcome 保留原处理器返回值；空值代表未显式返回，只有 success/skipped 触发后续派发。
type WorkerJobOutcome string

const (
	WorkerJobNoStreams WorkerJobOutcome = "no-media-streams"
	WorkerJobSuccess   WorkerJobOutcome = "success"
	WorkerJobSkipped   WorkerJobOutcome = "skipped"
	WorkerJobFailed    WorkerJobOutcome = "failed"
)

// WorkerTaskRef 指向原 fork_asset_task_status 的精确资产阶段，不包含数据库句柄。
// Metadata 阶段的完成由元数据处理器自己记录，统一执行器只处理开始与失败。
type WorkerTaskRef struct{ AssetID, Stage string }

// UnrecoverableJobError 表示处理器明确失败或不可重试错误；队列适配器转换为原生不可恢复错误。
type UnrecoverableJobError struct{ Message string }

// Error 返回原 JobService 约定的错误文本，供持久化与队列失败记录使用。
func (e *UnrecoverableJobError) Error() string { return e.Message }
