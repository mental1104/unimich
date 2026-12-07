package jobqueue

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	bullmq "github.com/taskforcesh/bullmq-go"
)

// EnqueueAssetTasks 为 name 选择固定原队列；payloads 保留重复请求，metadata 按原 jobId/priority 和失败恢复生产。
func (s *ManualJobs) EnqueueAssetTasks(ctx context.Context, name string, payloads []domain.AssetTaskPayload) error {
	queue, jobName := "thumbnailGeneration", "AssetGenerateThumbnails"
	if name == "refresh-faces" {
		queue, jobName = "faceDetection", "AssetDetectFaces"
	}
	if name == "refresh-metadata" {
		queue, jobName = "metadataExtraction", "AssetExtractMetadata"
	}
	q := s.queues[queue]
	if q == nil {
		return errors.New("asset task queue is unavailable")
	}
	if name == "refresh-metadata" {
		for _, payload := range payloads {
			priority := int64(1)
			if payload.AssetType == "VIDEO" {
				priority = 2
			}
			if e := recoverMetadataTask(ctx, q, payload, &bullmq.JobOptions{JobID: payload.ID, Priority: bullmq.Int64(priority)}); e != nil {
				return e
			}
		}
		return nil
	}
	specs := make([]bullmq.JobSpec, 0, len(payloads))
	for _, payload := range payloads {
		var options *bullmq.JobOptions
		if name == "refresh-faces" {
			options = &bullmq.JobOptions{Attempts: bullmq.Int64(3), Backoff: &bullmq.Backoff{Type: "exponential", Delay: 5000}}
		}
		specs = append(specs, bullmq.JobSpec{Name: jobName, Data: payload, Opts: options})
	}
	_, e := q.AddBulk(ctx, specs)
	return e
}

// ShowAsset 在 ctx 下将解除关联的 id 交给原缩略图队列，notify 保留原 AssetShow 负载。
// 原 worker 生成实际缩略图后决定是否通知客户端；API 不发提前的上传完成事件。
func (s *ManualJobs) ShowAsset(ctx context.Context, id string) error {
	queue := s.queues["thumbnailGeneration"]
	if queue == nil {
		return errors.New("thumbnail generation queue is unavailable")
	}
	_, e := addObserved(ctx, queue, "AssetGenerateThumbnails", struct {
		ID     string `json:"id"`
		Notify bool   `json:"notify"`
	}{ID: id, Notify: true}, nil)
	return e
}

// recoverMetadataTask 保留原失败同 ID 作业的 updateData/retry 语义；并发恢复后按原状态判断，不移除活跃任务。
func recoverMetadataTask(ctx context.Context, q *bullmq.Queue, payload domain.AssetTaskPayload, options *bullmq.JobOptions) error {
	existing, e := q.Job(ctx, payload.ID)
	if e != nil {
		return e
	}
	if existing != nil {
		state, e := existing.State(ctx)
		if e != nil {
			return e
		}
		if state == bullmq.StateFailed {
			e = existing.UpdateData(ctx, payload)
			if e == nil {
				e = existing.Retry(ctx, bullmq.StateFailed, nil)
			}
			if e == nil {
				return nil
			}
			state, stateError := existing.State(ctx)
			if stateError != nil {
				return e
			}
			switch state {
			case bullmq.StateWaiting, bullmq.StateActive, bullmq.StateDelayed, bullmq.StatePrioritized, bullmq.StateWaitingChildren, bullmq.StateCompleted:
				return nil
			case bullmq.StateUnknown:
			default:
				return e
			}
		}
	}
	_, e = addObserved(ctx, q, "AssetExtractMetadata", payload, options)
	return e
}
