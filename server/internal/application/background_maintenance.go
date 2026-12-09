package application

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// BackgroundMaintenance 执行已迁移的数据库维护任务，不代表完整 backgroundTask 队列。
// 必须由包含其余全部任务的调度器装配后才能消费该队列，当前独立 worker 不接管它。
type BackgroundMaintenance struct {
	store    ports.BackgroundMaintenanceStore
	sessions *SessionCleanup
	clock    func() time.Time
}

// NewBackgroundMaintenance 借用 store/sessionStore 与本地时钟 clock；资源生命周期由进程管理。
// clock 每次任务读取一次，保留调用进程的日历时区，便于确定性差分验证。
func NewBackgroundMaintenance(store ports.BackgroundMaintenanceStore, sessionStore ports.SessionCleanupStore, clock func() time.Time) *BackgroundMaintenance {
	return &BackgroundMaintenance{store: store, sessions: NewSessionCleanup(sessionStore), clock: clock}
}

// now 将 clock 的精度截断为原 JavaScript Date 的毫秒；保留本地时区供日历日运算。
func (s *BackgroundMaintenance) now() time.Time { return s.clock().Truncate(time.Millisecond) }

// HandleWorkerJob 在 ctx 下执行指定维护任务，数据库异常交由统一 JobService 语义层处理。
// job 必须是 backgroundTask 下已列出的原任务名；未知任务失败，绝不静默确认。
// SessionCleanup/NotificationsCleanup 原方法无返回值，只有 UserSyncUsage 返回 success。
func (s *BackgroundMaintenance) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "backgroundTask" {
		return "", errors.New("unsupported background maintenance queue")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	switch job.Name {
	case "SessionCleanup":
		_, err := s.sessions.Run(ctx, s.now())
		return "", err
	case "NotificationsCleanup":
		now := s.now()
		var cutoffs [4]time.Time
		for index, days := range []int{3, 2, 15, 30} {
			cutoff, err := domain.WorkerCalendarBefore(now, days)
			if err != nil {
				return "", err
			}
			cutoffs[index] = cutoff
		}
		_, err := s.store.CleanupWorkerNotifications(ctx, cutoffs[0], cutoffs[1], cutoffs[2], cutoffs[3])
		return "", err
	case "UserSyncUsage":
		_, err := s.store.SyncWorkerUserUsage(ctx, s.now())
		if err != nil {
			return "", err
		}
		return domain.WorkerJobSuccess, nil
	case "AuthChallengeCleanup":
		count, err := s.store.CleanupWorkerAuthChallenges(ctx, s.now())
		if err != nil {
			return "", err
		}
		if count > 0 {
			slog.Info("Deleted expired auth challenges", "count", count)
		}
		return domain.WorkerJobSuccess, nil
	case "TagCleanup":
		count, err := s.store.CleanupWorkerTags(ctx)
		if err != nil {
			return "", err
		}
		if count > 0 {
			slog.Info("Deleted empty tags", "count", count)
		}
		return domain.WorkerJobSuccess, nil
	case "MemoryCleanup":
		// 原实现两次自动提交；第一步的关联删除不能因第二步失败而被整体回滚。
		if err := s.store.RemoveNonTimelineMemoryAssets(ctx); err != nil {
			return "", err
		}
		cutoff, err := domain.WorkerCalendarBefore(s.now(), 30)
		if err != nil {
			return "", err
		}
		_, err = s.store.CleanupOldWorkerMemories(ctx, cutoff)
		return "", err
	default:
		return "", errors.New("unsupported background maintenance job")
	}
}
