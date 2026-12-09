package application

import (
	"context"
	"errors"
	"log/slog"
	"math"

	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerVersionBootstrap 迁移原 microservices 版本启动钩子；不创建 API 的夜间清理定时器。
// 每个进程只调用一次 Bootstrap；调度器与长期锁由外层在实际停机后关闭。
type WorkerVersionBootstrap struct {
	current  string
	store    ports.WorkerVersionBootstrapStore
	check    ports.WorkerJobHandler
	rules    ports.WorkerVersionHistoryRules
	jobs     ports.WorkerVersionBootstrapJobs
	schedule ports.WorkerVersionSchedule
	random   func() float64
}

// NewWorkerVersionBootstrap 借用固定产品版本 current 及全部角色依赖；random 需返回 [0,1)。
// 构造不读数据库、不排任务；current 由产品基线提供，不接受请求中的版本字符串。
func NewWorkerVersionBootstrap(current string, store ports.WorkerVersionBootstrapStore, check ports.WorkerJobHandler, rules ports.WorkerVersionHistoryRules, jobs ports.WorkerVersionBootstrapJobs, schedule ports.WorkerVersionSchedule, random func() float64) *WorkerVersionBootstrap {
	return &WorkerVersionBootstrap{current, store, check, rules, jobs, schedule, random}
}

// Bootstrap 在 ctx 下先尝试长期锁，获锁才首次检查及注册随机分钟 cron，然后串行更新版本历史。
// 检查返回 failed 仍继续（原方法内部 catch），抛错则停止；历史先严格解析，再写新版本，最后排记忆任务。
func (s *WorkerVersionBootstrap) Bootstrap(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	leader, err := s.store.TryWorkerVersionLeadership(ctx)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if leader {
		if _, err := s.check.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "VersionCheck"}); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		value := s.random()
		if math.IsNaN(value) || value < 0 || value >= 1 {
			return errors.New("invalid worker version schedule random value")
		}
		if err := s.schedule.ScheduleWorkerVersionCheck(ctx, int(math.Floor(value*60)), s.jobs.QueueWorkerVersionCheck); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err = s.store.WithWorkerVersionHistoryLock(ctx, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		previous, err := s.store.LatestWorkerVersion(ctx)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if previous == nil {
			return s.store.AppendWorkerVersion(ctx, s.current)
		}
		if *previous == s.current {
			return nil
		}
		// 比较是固定纯规则，没有外部副作用；与原 new SemVer 一样，在写历史前拒绝非法输入。
		memories, err := s.rules.WorkerVersionNeedsMemories(ctx, *previous)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		slog.Info("Adding current version to upgrade history", "version", s.current)
		if err := s.store.AppendWorkerVersion(ctx, s.current); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if memories {
			return s.jobs.QueueWorkerMemoryGeneration(ctx)
		}
		return nil
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
