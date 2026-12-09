package jobqueue

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// WorkerVideoProducer 保留原videoConversion默认停用策略，装配传入enabled才允许生产，不注册消费者。
type WorkerVideoProducer struct {
	queue   *bullmq.Queue
	client  *redis.Client
	enabled bool
}

// NewWorkerVideoProducer 创建自有生产连接，构造不启用、恢复或清空原队列，失败回收已建连接。
func NewWorkerVideoProducer(addr, username, password string, db int, enabled bool) (*WorkerVideoProducer, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	queue, err := bullmq.NewQueue("videoConversion", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	return &WorkerVideoProducer{queue, client, enabled}, nil
}

// WorkerVideoQueueEnabled 供应用在排队账本之前检查原停用边界，避免停用队列产生虚假queued记录。
func (s *WorkerVideoProducer) WorkerVideoQueueEnabled() bool { return s.enabled }

// QueueWorkerVideos 在ctx下保持原批次和默认尝试/移除选项，无按资产稳定ID去重；停用时不执行Redis写入。
func (s *WorkerVideoProducer) QueueWorkerVideos(ctx context.Context, ids []string) error {
	if !s.enabled || len(ids) == 0 {
		return nil
	}
	specs := make([]bullmq.JobSpec, len(ids))
	for i, id := range ids {
		specs[i] = bullmq.JobSpec{Name: "AssetEncodeVideo", Data: struct {
			ID string `json:"id"`
		}{id}}
	}
	_, err := s.queue.AddBulk(ctx, specs)
	return err
}

// Close 回收本生产者所有资源，不更改队列状态或关闭借用消费者。
func (s *WorkerVideoProducer) Close() error { return errors.Join(s.queue.Close(), s.client.Close()) }

var _ ports.WorkerVideoJobs = (*WorkerVideoProducer)(nil)
