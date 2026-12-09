package jobqueue

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// WorkerMetadataEventProducer 持有五路事件中RAW/模板/缩略图的生产连接，不开启任何消费者或模板迁移功能。
type WorkerMetadataEventProducer struct {
	raw, template, thumbnail *bullmq.Queue
	client                   *redis.Client
}

// NewWorkerMetadataEventProducer 根据原Redis配置构造生产端；调用方决定原模板队列停用策略，Close不清任务。
func NewWorkerMetadataEventProducer(addr, username, password string, db int) (*WorkerMetadataEventProducer, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	queues := []*bullmq.Queue{}
	for _, name := range []string{"nikonPairing", "storageTemplateMigration", "thumbnailGeneration"} {
		queue, err := bullmq.NewQueue(name, &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
		if err != nil {
			for _, q := range queues {
				_ = q.Close()
			}
			_ = client.Close()
			return nil, err
		}
		queues = append(queues, queue)
	}
	return &WorkerMetadataEventProducer{queues[0], queues[1], queues[2], client}, nil
}

// QueueWorkerMetadataRawPair 在ctx下按id稳定键恢复失败任务；owner只在原payload中，既有在途/完成任务不被覆盖。
func (s *WorkerMetadataEventProducer) QueueWorkerMetadataRawPair(ctx context.Context, id, owner string) error {
	payload := struct {
		AssetID string `json:"assetId"`
		OwnerID string `json:"ownerId"`
	}{id, owner}
	existing, err := s.raw.Job(ctx, id)
	if err != nil {
		return err
	}
	if existing != nil {
		state, err := existing.State(ctx)
		if err != nil {
			return err
		}
		if state == bullmq.StateFailed {
			err = existing.UpdateData(ctx, payload)
			if err == nil {
				err = existing.Retry(ctx, bullmq.StateFailed, nil)
			}
			if err == nil {
				return nil
			}
			state, stateErr := existing.State(ctx)
			if stateErr != nil {
				return stateErr
			}
			switch state {
			case bullmq.StateWaiting, bullmq.StateActive, bullmq.StateDelayed, bullmq.StatePrioritized, bullmq.StateWaitingChildren, bullmq.StateCompleted:
				return nil
			case bullmq.StateUnknown:
			default:
				return err
			}
		}
	}
	_, err = s.raw.Add(ctx, "AssetStackNikonPair", payload, &bullmq.JobOptions{JobID: id})
	return err
}

// metadataEventPayload 把原source投影与id组合；source缺失时省略键，显式null不能被替换为缺失。
func metadataEventPayload(id string, source json.RawMessage) any {
	return struct {
		ID     string          `json:"id"`
		Source json.RawMessage `json:"source,omitempty"`
	}{id, source}
}

// QueueWorkerMetadataThumbnail 在ctx下以原addBulk单条生产普通缩略图，不额外去重或增加重试。
func (s *WorkerMetadataEventProducer) QueueWorkerMetadataThumbnail(ctx context.Context, id string, source json.RawMessage) error {
	_, err := s.thumbnail.AddBulk(ctx, []bullmq.JobSpec{{Name: "AssetGenerateThumbnails", Data: metadataEventPayload(id, source)}})
	return err
}

// QueueWorkerMetadataTemplate 在ctx下按原id键生产模板任务；只有原停用策略允许的调用方才能进入此分支。
func (s *WorkerMetadataEventProducer) QueueWorkerMetadataTemplate(ctx context.Context, id string, source json.RawMessage) error {
	_, err := s.template.Add(ctx, "StorageTemplateMigrationSingle", metadataEventPayload(id, source), &bullmq.JobOptions{JobID: id})
	return err
}

// Close 仅回收自有队列句柄和Redis连接，调用方须先排空事件，不暂停或删除任何持久作业。
func (s *WorkerMetadataEventProducer) Close() error {
	return errors.Join(s.raw.Close(), s.template.Close(), s.thumbnail.Close(), s.client.Close())
}
