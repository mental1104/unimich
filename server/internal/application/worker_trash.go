package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"log/slog"
	"math"
	"time"
)

// WorkerTrash 是过期检查/清空回收站的任务生成用例；永久删除的副作用由 AssetDelete 处理。
type WorkerTrash struct {
	store  ports.WorkerTrashStore
	config ports.WorkerTrashConfig
	jobs   ports.WorkerAssetDeleteJobs
	clock  func() time.Time
}

// NewWorkerTrash 借用 store/config/jobs 和保持本地时区的 clock，不启动调度器或消费者。
func NewWorkerTrash(store ports.WorkerTrashStore, config ports.WorkerTrashConfig, jobs ports.WorkerAssetDeleteJobs, clock func() time.Time) *WorkerTrash {
	return &WorkerTrash{store: store, config: config, jobs: jobs, clock: clock}
}

// WorkerTrashPolicy 从原 ServerInfo 当前完整配置提取回收站策略，不另维护一套默认值或配置缓存。
// ctx 取消配置读取时返回错误；days 保留原非负安全整数契约，不凭任务负载放宽删除窗口。
func (s *ServerInfo) WorkerTrashPolicy(ctx context.Context) (ports.WorkerTrashPolicy, error) {
	config, err := s.WorkerConfiguration(ctx, false)
	if err != nil {
		return ports.WorkerTrashPolicy{}, err
	}
	enabled, ok := configValue(config, "trash", "enabled").(bool)
	days, number := configValue(config, "trash", "days").(float64)
	if !ok || !number || math.IsNaN(days) || math.IsInf(days, 0) || days < 0 || days != math.Trunc(days) || days > 9007199254740991 {
		return ports.WorkerTrashPolicy{}, errors.New("invalid worker trash configuration")
	}
	return ports.WorkerTrashPolicy{Enabled: enabled, Days: int(days)}, nil
}

// HandleWorkerJob 在 ctx 下按原 1000 个一批生成删除任务；只对 AssetDeleteCheck 读取配置和当前时钟。
// 任一读取/入队错误停止当前迭代并丢弃未满批，已成功入队批次保持；成功返回原 success。
func (s *WorkerTrash) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "backgroundTask" || (job.Name != "AssetDeleteCheck" && job.Name != "AssetEmptyTrash") {
		return "", errors.New("unsupported worker trash job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	selection := ports.WorkerTrashSelection{Mode: ports.WorkerTrashDeleted}
	if job.Name == "AssetDeleteCheck" {
		policy, err := s.config.WorkerTrashPolicy(ctx)
		if err != nil {
			return "", err
		}
		days := 0
		if policy.Enabled {
			days = policy.Days
		}
		cutoff, err := domain.WorkerCalendarBefore(s.clock(), days)
		if err != nil {
			return "", err
		}
		selection = ports.WorkerTrashSelection{Mode: ports.WorkerTrashExpired, Cutoff: cutoff}
	}
	batch := make([]string, 0, 1000)
	count := 0
	for id, err := range s.store.WorkerTrashAssets(ctx, selection) {
		if err != nil {
			return "", err
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		batch = append(batch, id)
		if len(batch) == 1000 {
			if err := s.jobs.QueueWorkerAssetDeletes(ctx, batch); err != nil {
				return "", err
			}
			count += len(batch)
			batch = make([]string, 0, 1000)
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(batch) > 0 {
		if err := s.jobs.QueueWorkerAssetDeletes(ctx, batch); err != nil {
			return "", err
		}
		count += len(batch)
	}
	if job.Name == "AssetEmptyTrash" {
		slog.Info("Queued assets for deletion from trash", "count", count)
	} else if count > 0 {
		slog.Info("Automatically queued expired trash assets for deletion", "count", count)
	}
	return domain.WorkerJobSuccess, nil
}
