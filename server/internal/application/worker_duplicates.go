package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"time"
)

// WorkerDuplicates 迁移两个原重复检测主体；向量排序由数据库执行，媒体和分组解决 API 不在此实现。
type WorkerDuplicates struct {
	store  ports.WorkerDuplicateStore
	config ports.WorkerDuplicateConfig
	jobs   ports.WorkerDuplicateJobs
	clock  func() time.Time
	uuid   func() (string, error)
}

// NewWorkerDuplicates 借用 store/config/jobs/clock/uuid，不启动扫描或连接；uuid 仅在没有可沿用分组时调用。
func NewWorkerDuplicates(store ports.WorkerDuplicateStore, config ports.WorkerDuplicateConfig, jobs ports.WorkerDuplicateJobs, clock func() time.Time, uuid func() (string, error)) *WorkerDuplicates {
	return &WorkerDuplicates{store, config, jobs, clock, uuid}
}

// WorkerDuplicatePolicy 在 ctx 下沿 cached 读取共享配置，投影三个开关和原数值阈值；不另维护默认值。
func (s *ServerInfo) WorkerDuplicatePolicy(ctx context.Context, cached bool) (ports.WorkerDuplicatePolicy, error) {
	value, err := s.WorkerConfiguration(ctx, cached)
	if err != nil {
		return ports.WorkerDuplicatePolicy{}, err
	}
	ml, a := configValue(value, "machineLearning", "enabled").(bool)
	clip, b := configValue(value, "machineLearning", "clip", "enabled").(bool)
	enabled, c := configValue(value, "machineLearning", "duplicateDetection", "enabled").(bool)
	distance, d := configValue(value, "machineLearning", "duplicateDetection", "maxDistance").(float64)
	if !a || !b || !c || !d || math.IsNaN(distance) || math.IsInf(distance, 0) {
		return ports.WorkerDuplicatePolicy{}, errors.New("invalid worker duplicate configuration")
	}
	return ports.WorkerDuplicatePolicy{Enabled: ml && clip && enabled, MaxDistance: distance}, nil
}

// queueBatch 在 ctx 下先提交当前 ids 阶段账本，再生产实际作业；失败尽力逐资产标记，保留其他已提交批次。
func (s *WorkerDuplicates) queueBatch(ctx context.Context, ids []string) error {
	if err := s.store.QueueWorkerDuplicateTasks(ctx, ids, s.clock().Truncate(time.Millisecond)); err != nil {
		return err
	}
	if err := s.jobs.QueueWorkerDuplicateDetections(ctx, ids); err != nil {
		for _, id := range ids {
			_ = s.store.FailWorkerDuplicateTask(ctx, id, err)
		}
		return err
	}
	return nil
}

// HandleWorkerJob 在 ctx 下路由原两个任务；单资产即使停用也先进入原锁，配置缓存语义不能前移。
func (s *WorkerDuplicates) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "duplicateDetection" || (job.Name != "AssetDetectDuplicates" && job.Name != "AssetDetectDuplicatesQueueAll") {
		return "", errors.New("unsupported worker duplicate job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var data struct {
		ID    string `json:"id"`
		Force any    `json:"force"`
	}
	if err := json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	if job.Name == "AssetDetectDuplicatesQueueAll" {
		policy, err := s.config.WorkerDuplicatePolicy(ctx, false)
		if err != nil {
			return "", err
		}
		if !policy.Enabled {
			return domain.WorkerJobSkipped, nil
		}
		batch := make([]string, 0, 1000)
		for id, err := range s.store.WorkerDuplicateAssets(ctx, workerPayloadTruthy(data.Force)) {
			if err != nil {
				return "", err
			}
			if err := ctx.Err(); err != nil {
				return "", err
			}
			batch = append(batch, id)
			if len(batch) == 1000 {
				if err := s.queueBatch(ctx, batch); err != nil {
					return "", err
				}
				batch = make([]string, 0, 1000)
			}
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if len(batch) > 0 {
			if err := s.queueBatch(ctx, batch); err != nil {
				return "", err
			}
		}
		return domain.WorkerJobSuccess, ctx.Err()
	}
	var outcome domain.WorkerJobOutcome
	err := s.store.WithWorkerDuplicateLock(ctx, func() error { var err error; outcome, err = s.single(ctx, data.ID); return err })
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return outcome, nil
}

// single 在已经持有的锁内按原顺序执行；合并和检测时间分别提交，后者失败不能回滚先前分组变化。
func (s *WorkerDuplicates) single(ctx context.Context, id string) (domain.WorkerJobOutcome, error) {
	policy, err := s.config.WorkerDuplicatePolicy(ctx, true)
	if err != nil {
		return "", err
	}
	if !policy.Enabled {
		return domain.WorkerJobSkipped, nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	asset, err := s.store.WorkerDuplicateAsset(ctx, id)
	if err != nil {
		return "", err
	}
	if asset == nil {
		return domain.WorkerJobFailed, nil
	}
	if asset.StackID != nil && *asset.StackID != "" || asset.Visibility == "hidden" || asset.Visibility == "locked" {
		return domain.WorkerJobSkipped, nil
	}
	if asset.Embedding == nil || *asset.Embedding == "" {
		return domain.WorkerJobFailed, nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	candidates, err := s.store.SearchWorkerDuplicates(ctx, *asset, policy.MaxDistance)
	if err != nil {
		return "", err
	}
	ids := []string{asset.ID}
	if len(candidates) > 0 {
		groups := []string{}
		seen := map[string]bool{}
		for _, candidate := range candidates {
			if candidate.DuplicateID != nil && *candidate.DuplicateID != "" && !seen[*candidate.DuplicateID] {
				groups = append(groups, *candidate.DuplicateID)
				seen[*candidate.DuplicateID] = true
			}
		}
		target := ""
		if asset.DuplicateID != nil {
			target = *asset.DuplicateID
		} else if len(groups) > 0 {
			target = groups[0]
			groups = groups[1:]
		} else {
			target, err = s.uuid()
			if err != nil {
				return "", err
			}
		}
		ids = []string{}
		for _, candidate := range candidates {
			if candidate.DuplicateID == nil || *candidate.DuplicateID != target {
				ids = append(ids, candidate.AssetID)
			}
		}
		ids = append(ids, asset.ID)
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := s.store.MergeWorkerDuplicates(ctx, target, ids, groups); err != nil {
			return "", err
		}
	} else if asset.DuplicateID != nil && *asset.DuplicateID != "" {
		if err := s.store.ClearWorkerDuplicate(ctx, asset.ID); err != nil {
			return "", err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := s.store.MarkWorkerDuplicatesDetected(ctx, ids, s.clock().Truncate(time.Millisecond)); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}
