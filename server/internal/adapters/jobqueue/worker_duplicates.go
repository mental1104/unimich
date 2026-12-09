package jobqueue

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// DuplicateDetection 仅生产原 duplicateDetection 任务；拥有自己的连接，不注册消费者或维护队列元数据。
type DuplicateDetection struct {
	queue  *bullmq.Queue
	client *redis.Client
}

// NewDuplicateDetection 使用原 Redis 参数构造生产者，默认单次/完成移除；单资产任务另按原配置覆盖重试。
func NewDuplicateDetection(addr, username, password string, db int) (*DuplicateDetection, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	queue, err := bullmq.NewQueue("duplicateDetection", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	return &DuplicateDetection{queue, client}, nil
}

// QueueWorkerDuplicateDetections 在 ctx 下按 ids 顺序 addBulk，保留重复触发；三次尝试、5000ms 指数退避，无额外 jobId。
func (s *DuplicateDetection) QueueWorkerDuplicateDetections(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	specs := make([]bullmq.JobSpec, len(ids))
	for i, id := range ids {
		specs[i] = bullmq.JobSpec{Name: "AssetDetectDuplicates", Data: struct {
			ID string `json:"id"`
		}{id}, Opts: &bullmq.JobOptions{Attempts: bullmq.Int64(3), Backoff: &bullmq.Backoff{Type: "exponential", Delay: 5000}}}
	}
	_, err := s.queue.AddBulk(ctx, specs)
	return err
}

// Close 回收本生产者持有的队列/连接，不暂停、清空或删除任何任务。
func (s *DuplicateDetection) Close() error { return errors.Join(s.queue.Close(), s.client.Close()) }
