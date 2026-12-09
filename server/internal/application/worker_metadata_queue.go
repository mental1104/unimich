package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"sync"
	"time"
)

// WorkerMetadataQueue 实现原QueueAll主体；只生成元数据任务，单资产完整提取由相邻用例负责。
type WorkerMetadataQueue struct {
	store ports.WorkerMetadataQueueStore
	jobs  ports.WorkerMetadataQueueJobs
	clock func() time.Time
}

// NewWorkerMetadataQueue 借用store/jobs/clock，不启动扫描或消费；clock只控制账本原毫秒时间。
func NewWorkerMetadataQueue(store ports.WorkerMetadataQueueStore, jobs ports.WorkerMetadataQueueJobs, clock func() time.Time) *WorkerMetadataQueue {
	if clock == nil {
		clock = time.Now
	}
	return &WorkerMetadataQueue{store, jobs, clock}
}

// queueBatch 在ctx下先按force过滤并写入真实账本，再并发调用每个稳定id生产者。
// 第一个生产失败后仍等待该批全部独立生产结果，沿原Promise.all提交语义，最后逐资产尽力标记失败。
func (s *WorkerMetadataQueue) queueBatch(ctx context.Context, assets []ports.WorkerMetadataQueueAsset, force any) error {
	ids := make([]string, len(assets))
	for i, asset := range assets {
		ids[i] = asset.ID
	}
	accepted, err := s.store.QueueWorkerMetadataTasks(ctx, ids, workerPayloadTruthy(force), s.clock().Truncate(time.Millisecond))
	if err != nil {
		return err
	}
	selected := make(map[string]bool, len(accepted))
	for _, id := range accepted {
		selected[id] = true
	}
	type prepared struct {
		id, kind string
		payload  json.RawMessage
	}
	batch := []prepared{}
	for _, asset := range assets {
		if !selected[asset.ID] {
			continue
		}
		var originalForce any
		if workerPayloadTruthy(force) {
			originalForce = force
		}
		payload, err := json.Marshal(struct {
			ID        string `json:"id"`
			AssetType string `json:"assetType"`
			Force     any    `json:"force,omitempty"`
		}{asset.ID, asset.Type, originalForce})
		if err != nil {
			return err
		}
		batch = append(batch, prepared{asset.ID, asset.Type, payload})
	}
	var first error
	var mu sync.Mutex
	var pending sync.WaitGroup
	// 原Promise.all先启动整批独立投递；故障不取消其它已启动投递，等待完成后再尽力记录失败。
	for _, item := range batch {
		pending.Add(1)
		go func() {
			defer pending.Done()
			if err := s.jobs.QueueWorkerMetadataExtraction(ctx, item.id, item.payload, item.kind); err != nil {
				mu.Lock()
				if first == nil {
					first = err
				}
				mu.Unlock()
			}
		}()
	}
	pending.Wait()
	if first != nil {
		for _, item := range batch {
			_ = s.store.FailWorkerMetadataTask(ctx, item.id, first)
		}
	}
	return first
}

// HandleWorkerJob 在ctx下执行原AssetExtractMetadataQueueAll；force沿JS truthy，候选分批1000，不隐式配置角色接管。
func (s *WorkerMetadataQueue) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "metadataExtraction" || job.Name != "AssetExtractMetadataQueueAll" {
		return "", errors.New("unsupported worker metadata queue job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var data struct {
		Force any `json:"force"`
	}
	if len(job.Data) > 0 {
		if err := json.Unmarshal(job.Data, &data); err != nil {
			return "", err
		}
	}
	batch := make([]ports.WorkerMetadataQueueAsset, 0, 1000)
	for asset, err := range s.store.WorkerMetadataQueueAssets(ctx, workerPayloadTruthy(data.Force)) {
		if err != nil {
			return "", err
		}
		batch = append(batch, asset)
		if len(batch) == 1000 {
			if err := s.queueBatch(ctx, batch, data.Force); err != nil {
				return "", err
			}
			batch = make([]ports.WorkerMetadataQueueAsset, 0, 1000)
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(batch) > 0 {
		if err := s.queueBatch(ctx, batch, data.Force); err != nil {
			return "", err
		}
	}
	return domain.WorkerJobSuccess, nil
}
