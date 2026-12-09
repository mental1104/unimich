package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"strings"
	"time"
)

// WorkerSmartSearch 迁移原 CLIP 两个业务主体；不拥有模型配置钩子或完整 worker 生命周期。
type WorkerSmartSearch struct {
	store   ports.WorkerSmartSearchStore
	config  ports.WorkerSmartSearchConfig
	jobs    ports.WorkerSmartSearchJobs
	encoder ports.WorkerSmartSearchEncoder
	clock   func() time.Time
}

// NewWorkerSmartSearch 借用所有依赖；clock 仅给批次阶段账本使用，不启动后台扫描。
func NewWorkerSmartSearch(store ports.WorkerSmartSearchStore, config ports.WorkerSmartSearchConfig, jobs ports.WorkerSmartSearchJobs, encoder ports.WorkerSmartSearchEncoder, clock func() time.Time) *WorkerSmartSearch {
	return &WorkerSmartSearch{store, config, jobs, encoder, clock}
}

// WorkerSmartSearchPolicy 在 ctx 下读取共享缓存并验证必要配置，配置异常不能变成停用。
func (s *ServerInfo) WorkerSmartSearchPolicy(ctx context.Context, cached bool) (ports.WorkerSmartSearchPolicy, error) {
	value, err := s.WorkerConfiguration(ctx, cached)
	if err != nil {
		return ports.WorkerSmartSearchPolicy{}, err
	}
	return WorkerSmartSearchConfiguration(value)
}

// WorkerSmartSearchConfiguration 投影原ConfigInit/ConfigUpdate完整快照；不重读数据库或改变共享缓存。
// value须包含machineLearning及clip的启用标记和模型名，缺失字段返回错误。
func WorkerSmartSearchConfiguration(value map[string]any) (ports.WorkerSmartSearchPolicy, error) {
	ml, a := configValue(value, "machineLearning", "enabled").(bool)
	clip, b := configValue(value, "machineLearning", "clip", "enabled").(bool)
	model, c := configValue(value, "machineLearning", "clip", "modelName").(string)
	if !a || !b || !c {
		return ports.WorkerSmartSearchPolicy{}, errors.New("invalid worker smart search configuration")
	}
	return ports.WorkerSmartSearchPolicy{Enabled: ml && clip, ModelName: model}, nil
}

// WorkerSmartSearchDimension 使用冻结上游模型表，沿原 basename/冒号清洗，未知模型返回原格式错误。
func WorkerSmartSearchDimension(model string) (int, error) {
	parts := strings.Split(model, "/")
	token := parts[len(parts)-1]
	if token == "" {
		return 0, fmt.Errorf("Invalid model name: %s", model)
	}
	size, ok := workerSmartSearchDimensions[strings.ReplaceAll(token, ":", "_")]
	if !ok {
		return 0, fmt.Errorf("Unknown CLIP model: %s", model)
	}
	return size, nil
}

// queueBatch 先提交阶段账本再入队；失败只尽力标记当前批次，不回滚先前批次。
func (s *WorkerSmartSearch) queueBatch(ctx context.Context, ids []string) error {
	if err := s.store.QueueWorkerSmartSearchTasks(ctx, ids, s.clock().Truncate(time.Millisecond)); err != nil {
		return err
	}
	if err := s.jobs.QueueWorkerSmartSearch(ctx, ids); err != nil {
		for _, id := range ids {
			_ = s.store.FailWorkerSmartSearchTask(ctx, id, err)
		}
		return err
	}
	return nil
}

// HandleWorkerJob 在 ctx 下执行原两任务；模型变更后的结果必须跳过而不能写入错误维数向量。
func (s *WorkerSmartSearch) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "smartSearch" || (job.Name != "SmartSearch" && job.Name != "SmartSearchQueueAll") {
		return "", errors.New("unsupported worker smart search job")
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
	all := job.Name == "SmartSearchQueueAll"
	policy, err := s.config.WorkerSmartSearchPolicy(ctx, !all)
	if err != nil {
		return "", err
	}
	if !policy.Enabled {
		return domain.WorkerJobSkipped, nil
	}
	if all {
		force := workerPayloadTruthy(data.Force)
		if force {
			size, err := WorkerSmartSearchDimension(policy.ModelName)
			if err != nil {
				return "", err
			}
			if err = s.store.ResetWorkerSmartSearchDimension(ctx, size); err != nil {
				return "", err
			}
		}
		batch := make([]string, 0, 1000)
		for id, err := range s.store.WorkerSmartSearchAssets(ctx, force) {
			if err != nil {
				return "", err
			}
			if err = ctx.Err(); err != nil {
				return "", err
			}
			batch = append(batch, id)
			if len(batch) == 1000 {
				if err = s.queueBatch(ctx, batch); err != nil {
					return "", err
				}
				batch = make([]string, 0, 1000)
			}
		}
		if len(batch) > 0 {
			if err = s.queueBatch(ctx, batch); err != nil {
				return "", err
			}
		}
		if err = ctx.Err(); err != nil {
			return "", err
		}
		return domain.WorkerJobSuccess, nil
	}
	asset, err := s.store.WorkerSmartSearchAsset(ctx, data.ID)
	if err != nil {
		return "", err
	}
	if asset == nil || len(asset.Files) == 0 {
		return domain.WorkerJobFailed, nil
	}
	preview := asset.Files[0]
	for _, file := range asset.Files {
		if file.IsEdited {
			preview = file
			break
		}
	}
	if asset.Visibility == "hidden" {
		return domain.WorkerJobSkipped, nil
	}
	embedding, err := s.encoder.EncodeWorkerSmartSearch(ctx, preview.Path, policy.ModelName)
	if err != nil {
		return "", err
	}
	if err = s.store.WaitWorkerSmartSearchDimension(ctx); err != nil {
		return "", err
	}
	current, err := s.config.WorkerSmartSearchPolicy(ctx, true)
	if err != nil {
		return "", err
	}
	if policy.ModelName != current.ModelName {
		return domain.WorkerJobSkipped, nil
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = s.store.UpsertWorkerSmartSearch(ctx, asset.ID, embedding); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}
