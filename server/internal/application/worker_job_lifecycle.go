package application

import (
	"context"
	"errors"
	"log/slog"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerJobLifecycle 组合完整角色的四类任务事件，保留当前注册表的iPhone→telemetry及notification→telemetry顺序。
// 只借用实际监听者，不持有队列、启动定时器或代替WorkerExecution的账本与后续派发。
type WorkerJobLifecycle struct {
	metrics    ports.WorkerJobEvents
	references ports.WorkerJobReferenceEvents
	failures   ports.WorkerJobErrorEvents
}

// NewWorkerJobLifecycle 要求三个真实监听者齐备；未装配职责直接失败，禁止将缺失事件视为成功。
func NewWorkerJobLifecycle(metrics ports.WorkerJobEvents, references ports.WorkerJobReferenceEvents, failures ports.WorkerJobErrorEvents) (*WorkerJobLifecycle, error) {
	if metrics == nil || references == nil || failures == nil {
		return nil, errors.New("complete worker job listeners required")
	}
	return &WorkerJobLifecycle{metrics, references, failures}, nil
}

// JobStarted 在ctx下执行原唯一JobStart监听者；不提前查询管理员或引用候选。
func (s *WorkerJobLifecycle) JobStarted(ctx context.Context, job ports.QueuedJob) error {
	return s.metrics.JobStarted(ctx, job)
}

// JobSucceeded 先执行iPhone监听者，再执行成功指标；response包括原空值，不改写为success。
func (s *WorkerJobLifecycle) JobSucceeded(ctx context.Context, job ports.QueuedJob, outcome domain.WorkerJobOutcome) error {
	if err := s.references.WorkerJobSucceeded(ctx, job, outcome); err != nil {
		return err
	}
	return s.metrics.JobSucceeded(ctx, job, outcome)
}

// JobErrored 在ctx下先完成管理员诊断/备份通知，再计失败；监听者错误覆盖原业务错误，交执行器处理。
func (s *WorkerJobLifecycle) JobErrored(ctx context.Context, job ports.QueuedJob, cause error) error {
	if err := s.failures.WorkerNotifyJobError(ctx, job, cause); err != nil {
		return err
	}
	return s.metrics.JobErrored(ctx, job, cause)
}

// JobCompleted 委托原finally活动量回收；ctx沿执行器传入，不将失败任务漏计为仍然活动。
func (s *WorkerJobLifecycle) JobCompleted(ctx context.Context, job ports.QueuedJob) error {
	return s.metrics.JobCompleted(ctx, job)
}

// WorkerJobErrorNotifications 迁移原错误通知监听者；每次重新读取管理员，持久化与广播分别执行。
type WorkerJobErrorNotifications struct {
	admins ports.WorkerJobAdministrator
	store  ports.WorkerNotificationStore
	events ports.WorkerNotificationEvents
}

// NewWorkerJobErrorNotifications 借用管理员、通知SQL和Socket.IO发布端；构造不访问数据库或创建消息。
func NewWorkerJobErrorNotifications(admins ports.WorkerJobAdministrator, store ports.WorkerNotificationStore, events ports.WorkerNotificationEvents) (*WorkerJobErrorNotifications, error) {
	if admins == nil || store == nil || events == nil {
		return nil, errors.New("worker error notification dependencies required")
	}
	return &WorkerJobErrorNotifications{admins, store, events}, nil
}

// WorkerNotifyJobError 沿ctx执行完整管理员查询；无管理员直接结束，只有DatabaseBackup失败才创建JobFailed通知。
// cause是实际执行错误；SQL失败原样传播，已提交的通知不会因后续发布错误回滚。
func (s *WorkerJobErrorNotifications) WorkerNotifyJobError(ctx context.Context, job ports.QueuedJob, cause error) error {
	admin, err := s.admins.WorkerJobAdminID(ctx)
	if err != nil || admin == nil {
		return err
	}
	slog.Error("Unable to run job handler", "job", job.Name, "error", cause, "data", string(job.Data))
	if job.Name != "DatabaseBackup" {
		return nil
	}
	message := "Job DatabaseBackup failed with error: "
	if cause != nil {
		message += cause.Error()
	}
	item, err := s.store.WorkerCreateNotification(ctx, domain.NotificationCreate{UserID: *admin, Type: "JobFailed", Level: "error", Title: "Job Failed", Description: &message})
	if err != nil {
		return err
	}
	return s.events.NotifyWorkerNotification(ctx, *admin, item)
}

var _ ports.WorkerJobEvents = (*WorkerJobLifecycle)(nil)
var _ ports.WorkerJobErrorEvents = (*WorkerJobErrorNotifications)(nil)
