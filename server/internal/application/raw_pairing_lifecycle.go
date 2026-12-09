package application

import (
	"context"
	"errors"
	"log/slog"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// RawPairingLifecycle 装配原 RAW 任务实际涉及的 telemetry 与错误日志，不伪装其他任务监听器已迁移。
// 原 iPhone JobSuccess 只处理 SmartSearch/Thumbnail，RAW 无对应副作用；onDone 也没有 RAW 分支。
type RawPairingLifecycle struct {
	metrics ports.WorkerJobEvents
	admins  ports.WorkerAdminPresence
}

// NewRawPairingLifecycle 借用实际 metrics 与 admins；只能给已明确选择的 RAW 队列使用。
func NewRawPairingLifecycle(metrics ports.WorkerJobEvents, admins ports.WorkerAdminPresence) *RawPairingLifecycle {
	return &RawPairingLifecycle{metrics: metrics, admins: admins}
}

// JobStarted 记录原 jobs 组活动量；不对其他队列静默使用 RAW 生命周期。
func (s *RawPairingLifecycle) JobStarted(ctx context.Context, job ports.QueuedJob) error {
	if job.Queue != "nikonPairing" {
		return errors.New("unsupported RAW worker lifecycle queue")
	}
	return s.metrics.JobStarted(ctx, job)
}

// JobSucceeded 保留原 telemetry 成功结果；RAW 不满足原 iPhone 协调器的入队条件。
func (s *RawPairingLifecycle) JobSucceeded(ctx context.Context, job ports.QueuedJob, outcome domain.WorkerJobOutcome) error {
	return s.metrics.JobSucceeded(ctx, job, outcome)
}

// JobErrored 先按原顺序查询管理员并记诊断，再调用 telemetry；RAW 不创建 DatabaseBackup 失败通知。
func (s *RawPairingLifecycle) JobErrored(ctx context.Context, job ports.QueuedJob, cause error) error {
	exists, err := s.admins.HasAdmin(ctx)
	if err != nil {
		return err
	}
	if exists {
		slog.Error("Unable to run job handler", "job", job.Name, "error", cause)
	}
	return s.metrics.JobErrored(ctx, job, cause)
}

// JobCompleted 保留 finally 的活动量回收，即使处理器或失败通知出错也执行。
func (s *RawPairingLifecycle) JobCompleted(ctx context.Context, job ports.QueuedJob) error {
	return s.metrics.JobCompleted(ctx, job)
}

// AfterWorkerJob 验证此阶段仅处理原 onDone 中没有下游派发的 RAW 任务，不能复用为其他任务空处理器。
func (s *RawPairingLifecycle) AfterWorkerJob(_ context.Context, job ports.QueuedJob, _ domain.WorkerJobOutcome) error {
	if job.Name != "AssetStackNikonPair" {
		return errors.New("unsupported RAW worker follow-up")
	}
	return nil
}
