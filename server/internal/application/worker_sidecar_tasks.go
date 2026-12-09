package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// SidecarWorkerHandlers 静态组合三个 sidecar 业务主体；不允许仅实现 Check 就消费整个混合队列。
type SidecarWorkerHandlers struct{ Selection, Write ports.WorkerJobHandler }

// WorkerSidecarTasks 借用业务、事件和后续派发，沿原流水线策略保留错误/重试及 finally；不启动消费者。
type WorkerSidecarTasks struct{ execution *WorkerExecution }

// NewWorkerSidecarTasks 要求全部主体、follow、metrics 和 admins 已装配；构造不连接数据库或生产队列。
func NewWorkerSidecarTasks(handlers SidecarWorkerHandlers, follow ports.WorkerJobFollowUp, metrics ports.WorkerJobEvents, admins ports.WorkerAdminPresence) (*WorkerSidecarTasks, error) {
	if handlers.Selection == nil || handlers.Write == nil || follow == nil || metrics == nil || admins == nil {
		return nil, errors.New("complete sidecar worker handlers and lifecycle required")
	}
	// sidecar 与既有后台任务具有相同的管理员错误日志/指标边界；原 iPhone/备份通知监听器对此三个名字无副作用。
	lifecycle := &backgroundWorkerLifecycle{metrics: metrics, admins: admins}
	return &WorkerSidecarTasks{execution: NewWorkerExecution(sidecarWorkerHandler{handlers}, lifecycle, nil, follow)}, nil
}

// IsSidecarWorkerJob 精确保护原队列及三个任务线名；不将其他队列中的同名任务视作可消费。
func IsSidecarWorkerJob(job ports.QueuedJob) bool {
	return job.Queue == "sidecar" && (job.Name == "SidecarQueueAll" || job.Name == "SidecarCheck" || job.Name == "SidecarWrite")
}

// Run 在 ctx 下执行原流水线；未知任务在执行器外返回不可重试错误，避免被确认或污染指标。
func (s *WorkerSidecarTasks) Run(ctx context.Context, job ports.QueuedJob) error {
	if !IsSidecarWorkerJob(job) {
		return &domain.UnrecoverableJobError{Message: "unsupported sidecar worker job: " + job.Name}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err := s.execution.Run(ctx, job)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// sidecarWorkerHandler 只保存静态借用的主体，不提供默认成功或运行时注册入口。
type sidecarWorkerHandler struct{ handlers SidecarWorkerHandlers }

// HandleWorkerJob 在 ctx 下原样路由 job，状态和错误不改写；真正的后续派发由 WorkerExecution 控制。
func (s sidecarWorkerHandler) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if !IsSidecarWorkerJob(job) {
		return "", errors.New("unsupported sidecar worker routing")
	}
	if job.Name == "SidecarWrite" {
		return s.handlers.Write.HandleWorkerJob(ctx, job)
	}
	return s.handlers.Selection.HandleWorkerJob(ctx, job)
}
