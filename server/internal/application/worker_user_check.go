package application

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerUserDeleteCheck 只发现到期用户并生成原清理任务，文件和数据库永久删除由 UserDelete 承担。
type WorkerUserDeleteCheck struct {
	policy ports.WorkerUserDeletePolicy
	store  ports.WorkerUserDeleteSelection
	jobs   ports.WorkerUserDeleteJobs
	clock  func() time.Time
}

// NewWorkerUserDeleteCheck 借用 policy/store/jobs 及保留本地时区的 clock，不启动消费者或 cron。
func NewWorkerUserDeleteCheck(policy ports.WorkerUserDeletePolicy, store ports.WorkerUserDeleteSelection, jobs ports.WorkerUserDeleteJobs, clock func() time.Time) *WorkerUserDeleteCheck {
	return &WorkerUserDeleteCheck{policy: policy, store: store, jobs: jobs, clock: clock}
}

// WorkerUserDeleteDays 在 ctx 下读取现有完整配置并返回原等待日数；沿用 DTO 的正整数约束。
func (s *ServerInfo) WorkerUserDeleteDays(ctx context.Context) (int, error) {
	config, err := s.WorkerConfiguration(ctx, false)
	if err != nil {
		return 0, err
	}
	days, ok := configValue(config, "user", "deleteDelay").(float64)
	if !ok || math.IsNaN(days) || math.IsInf(days, 0) || days < 1 || days != math.Trunc(days) || days > 9007199254740991 {
		return 0, errors.New("invalid worker user deletion configuration")
	}
	return int(days), nil
}

// HandleWorkerJob 在 ctx 下保留原当前配置、JS 毫秒/日历日、严格小于筛选及一次 queueAll 的顺序。
// job 必须为 backgroundTask/UserDeleteCheck；成功返回 success，失败保留已成功入队的既有任务。
func (s *WorkerUserDeleteCheck) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "backgroundTask" || job.Name != "UserDeleteCheck" {
		return "", errors.New("unsupported worker user deletion check job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	days, err := s.policy.WorkerUserDeleteDays(ctx)
	if err != nil {
		return "", err
	}
	cutoff, err := domain.WorkerCalendarBefore(s.clock(), days)
	if err != nil {
		return "", err
	}
	ids, err := s.store.WorkerUsersBefore(ctx, cutoff)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// 原服务先收集整个用户集合再一次 queueAll；不套用资产生成器的 1000 分批或 force=true。
	if err := s.jobs.QueueWorkerUserDeletes(ctx, ids); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}
