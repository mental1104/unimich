package ports

import (
	"context"
	"github.com/mental1104/immich/server/internal/domain"
)

// WorkerJobHandler 执行具体任务；ctx 控制业务查询与文件操作，返回原状态或执行错误。
type WorkerJobHandler interface {
	HandleWorkerJob(ctx context.Context, job QueuedJob) (domain.WorkerJobOutcome, error)
}

// WorkerJobEvents 按原同步事件顺序执行真实监听器；任何方法错误都交还执行器处理。
// 调用方不能把这些方法实现为空来声称完整事件迁移；具体监听器仍需独立验收。
type WorkerJobEvents interface {
	JobStarted(ctx context.Context, job QueuedJob) error
	JobSucceeded(ctx context.Context, job QueuedJob, outcome domain.WorkerJobOutcome) error
	JobErrored(ctx context.Context, job QueuedJob, cause error) error
	JobCompleted(ctx context.Context, job QueuedJob) error
}

// WorkerTaskLedger 在 ctx 下更新真实任务阶段；失败记录错误不得掩盖原业务错误。
type WorkerTaskLedger interface {
	StartWorkerTask(ctx context.Context, task domain.WorkerTaskRef) error
	FinishWorkerTask(ctx context.Context, task domain.WorkerTaskRef, outcome domain.WorkerJobOutcome) error
	FailWorkerTask(ctx context.Context, task domain.WorkerTaskRef, cause error, retrying bool) error
}

// WorkerJobFollowUp 仅在原成功/跳过分支执行后续任务和客户端通知；错误属于当前尝试失败。
type WorkerJobFollowUp interface {
	AfterWorkerJob(ctx context.Context, job QueuedJob, outcome domain.WorkerJobOutcome) error
}

// WorkerAdminPresence 只提供原 JobError 所需的管理员存在性查询，不授予配置写入能力。
type WorkerAdminPresence interface {
	HasAdmin(ctx context.Context) (bool, error)
}
