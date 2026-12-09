package application

import (
	"context"
	"errors"
	"log/slog"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// BackgroundWorkerHandlers 组合已迁移的 17 个任务用例，不保存队列连接或动态注册任意任务。
// Maintenance 对应六项数据库维护，Trash 对应两项删除生成；其余字段各对应一个任务。
type BackgroundWorkerHandlers struct {
	Maintenance, PersonCleanup, AuditCleanup, Trash      ports.WorkerJobHandler
	AssetDelete, FileDelete, UserDeleteCheck, UserDelete ports.WorkerJobHandler
	HLSCleanup, MemoryGenerate, VersionCheck             ports.WorkerJobHandler
}

// WorkerBackgroundTasks 在完整静态路由之前保护队列边界，再执行原 JobService 生命周期。
// 只拥有借用的用例/事件引用，不启动消费者、cron 或生产数据库迁移。
type WorkerBackgroundTasks struct{ execution *WorkerExecution }

// NewWorkerBackgroundTasks 验证 handlers 的所有分组已装配，并借用真实 metrics/admins。
// 缺任一分组时拒绝构造，防止部分任务接管混合队列；用例内部依赖由各自构造方保证。
func NewWorkerBackgroundTasks(handlers BackgroundWorkerHandlers, metrics ports.WorkerJobEvents, admins ports.WorkerAdminPresence) (*WorkerBackgroundTasks, error) {
	if handlers.Maintenance == nil || handlers.PersonCleanup == nil || handlers.AuditCleanup == nil || handlers.Trash == nil || handlers.AssetDelete == nil || handlers.FileDelete == nil || handlers.UserDeleteCheck == nil || handlers.UserDelete == nil || handlers.HLSCleanup == nil || handlers.MemoryGenerate == nil || handlers.VersionCheck == nil || metrics == nil || admins == nil {
		return nil, errors.New("complete background worker handlers and lifecycle required")
	}
	lifecycle := &backgroundWorkerLifecycle{metrics: metrics, admins: admins}
	// 原 backgroundTask 任务没有资产阶段账本；照片流水线不允许路由到此执行器。
	return &WorkerBackgroundTasks{execution: NewWorkerExecution(backgroundWorkerHandler{handlers}, lifecycle, nil, lifecycle)}, nil
}

// IsBackgroundWorkerJob 精确列出本批已覆盖的原队列名和任务名；不接受其他队列的同名任务。
func IsBackgroundWorkerJob(job ports.QueuedJob) bool {
	if job.Queue != "backgroundTask" {
		return false
	}
	switch job.Name {
	case "AssetDelete", "AssetDeleteCheck", "AssetEmptyTrash", "AuditTableCleanup", "AuthChallengeCleanup", "FileDelete", "HlsSessionCleanup", "MemoryCleanup", "MemoryGenerate", "NotificationsCleanup", "PersonCleanup", "SessionCleanup", "TagCleanup", "UserDelete", "UserDeleteCheck", "UserSyncUsage", "VersionCheck":
		return true
	}
	return false
}

// Run 先验证 job 再执行生命周期；ctx 提前取消不访问存储或指标。
// 未知任务在普通后台吞错层外返回不可重试错误，保留 failed 记录，不确认或丢弃。
func (s *WorkerBackgroundTasks) Run(ctx context.Context, job ports.QueuedJob) error {
	if !IsBackgroundWorkerJob(job) {
		return &domain.UnrecoverableJobError{Message: "unsupported background worker job: " + job.Name}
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

// backgroundWorkerHandler 是显式分组路由；不拥有用例，不提供未列出任务的默认成功处理器。
type backgroundWorkerHandler struct{ handlers BackgroundWorkerHandlers }

// HandleWorkerJob 将 ctx/job 原样交给对应业务用例；保留 void/success/skipped/failed 和错误，不重写负载。
func (s backgroundWorkerHandler) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if !IsBackgroundWorkerJob(job) {
		return "", errors.New("unsupported background worker routing")
	}
	var handler ports.WorkerJobHandler
	switch job.Name {
	case "SessionCleanup", "NotificationsCleanup", "UserSyncUsage", "AuthChallengeCleanup", "TagCleanup", "MemoryCleanup":
		handler = s.handlers.Maintenance
	case "PersonCleanup":
		handler = s.handlers.PersonCleanup
	case "AuditTableCleanup":
		handler = s.handlers.AuditCleanup
	case "AssetDeleteCheck", "AssetEmptyTrash":
		handler = s.handlers.Trash
	case "AssetDelete":
		handler = s.handlers.AssetDelete
	case "FileDelete":
		handler = s.handlers.FileDelete
	case "UserDeleteCheck":
		handler = s.handlers.UserDeleteCheck
	case "UserDelete":
		handler = s.handlers.UserDelete
	case "HlsSessionCleanup":
		handler = s.handlers.HLSCleanup
	case "MemoryGenerate":
		handler = s.handlers.MemoryGenerate
	case "VersionCheck":
		handler = s.handlers.VersionCheck
	}
	return handler.HandleWorkerJob(ctx, job)
}

// backgroundWorkerLifecycle 只组合此混合队列实际可达的原监听器；不声称照片/备份监听器已迁移。
type backgroundWorkerLifecycle struct {
	metrics ports.WorkerJobEvents
	admins  ports.WorkerAdminPresence
}

// JobStarted 在 ctx 下委托原活动量指标，不读管理员或产生任务。
func (s *backgroundWorkerLifecycle) JobStarted(ctx context.Context, job ports.QueuedJob) error {
	return s.metrics.JobStarted(ctx, job)
}

// JobSucceeded 保留 void 及三个显式状态的指标语义；原 iPhone hook 对这 17 项均无副作用。
func (s *backgroundWorkerLifecycle) JobSucceeded(ctx context.Context, job ports.QueuedJob, outcome domain.WorkerJobOutcome) error {
	return s.metrics.JobSucceeded(ctx, job, outcome)
}

// JobErrored 先执行原完整管理员查询，有管理员时记录错误，再执行失败指标；查询失败则不继续计数。
// ctx 控制存储等待；这些任务不包含 DatabaseBackup，因此没有备份失败通知创建/广播。
func (s *backgroundWorkerLifecycle) JobErrored(ctx context.Context, job ports.QueuedJob, cause error) error {
	exists, err := s.admins.HasAdmin(ctx)
	if err != nil {
		return err
	}
	if exists {
		slog.Error("Unable to run job handler", "job", job.Name, "error", cause, "data", string(job.Data))
	}
	return s.metrics.JobErrored(ctx, job, cause)
}

// JobCompleted 在 finally 下回收活动量；即使处理器/失败监听器错误也必须执行。
func (s *backgroundWorkerLifecycle) JobCompleted(ctx context.Context, job ports.QueuedJob) error {
	return s.metrics.JobCompleted(ctx, job)
}

// AfterWorkerJob 保留原 onDone 对后台 17 项的无下游分支；保护条件防止照片任务误用此实现。
func (s *backgroundWorkerLifecycle) AfterWorkerJob(_ context.Context, job ports.QueuedJob, _ domain.WorkerJobOutcome) error {
	if !IsBackgroundWorkerJob(job) {
		return errors.New("unsupported background worker follow-up")
	}
	return nil
}
