package jobqueue

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// WorkerThumbnailsProducer 拥有缩略图/editor两个队列的生产连接，不注册不完整消费者。
type WorkerThumbnailsProducer struct {
	thumbnail, editor *bullmq.Queue
	client            *redis.Client
}

// NewWorkerThumbnailsProducer 使用原默认单次尝试/完成移除；构造不更新队列元数据或清理等待任务。
func NewWorkerThumbnailsProducer(addr, username, password string, db int) (*WorkerThumbnailsProducer, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	queues := []*bullmq.Queue{}
	for _, name := range []string{"thumbnailGeneration", "editor"} {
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
	return &WorkerThumbnailsProducer{queues[0], queues[1], client}, nil
}

// QueueWorkerThumbnails 在ctx下按原首次队列出现顺序分组addBulk；人物priority=1，普通/编辑均沿原单次默认。
// 两组都尝试并收束，失败返回首个错误，不借无界重试或清队列伪造成功。
func (s *WorkerThumbnailsProducer) QueueWorkerThumbnails(ctx context.Context, jobs []ports.WorkerThumbnailDispatch) error {
	type batch struct {
		queue *bullmq.Queue
		specs []bullmq.JobSpec
	}
	batches := []batch{}
	for _, job := range jobs {
		var queue *bullmq.Queue
		var data any
		var options *bullmq.JobOptions
		switch job.Name {
		case ports.WorkerThumbnailAsset:
			queue = s.thumbnail
			data = struct {
				ID string `json:"id"`
			}{job.ID}
		case ports.WorkerThumbnailEdited:
			queue = s.editor
			data = struct {
				ID string `json:"id"`
			}{job.ID}
		case ports.WorkerThumbnailPersonJob:
			queue = s.thumbnail
			data = struct {
				OwnerID       string `json:"ownerId"`
				PersonGroupID string `json:"personGroupId"`
			}{job.OwnerID, job.PersonGroupID}
			options = &bullmq.JobOptions{Priority: bullmq.Int64(1)}
		default:
			return errors.New("unsupported worker thumbnail dispatch")
		}
		index := -1
		for i, b := range batches {
			if b.queue == queue {
				index = i
				break
			}
		}
		if index < 0 {
			batches = append(batches, batch{queue: queue})
			index = len(batches) - 1
		}
		batches[index].specs = append(batches[index].specs, bullmq.JobSpec{Name: string(job.Name), Data: data, Opts: options})
	}
	var first error
	for _, b := range batches {
		if _, err := b.queue.AddBulk(ctx, b.specs); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Close 回收自有生产资源，不暂停、清空或关闭调用方消费者。
func (s *WorkerThumbnailsProducer) Close() error {
	return errors.Join(s.thumbnail.Close(), s.editor.Close(), s.client.Close())
}
