package jobqueue

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// WorkerSmartSearchProducer 只拥有 smartSearch 队列生产连接，不接管原队列或更新元数据。
type WorkerSmartSearchProducer struct {
	queue  *bullmq.Queue
	client *redis.Client
}

// NewWorkerSmartSearchProducer 使用原 Redis 参数及 immich_bull 前缀，构造不消费作业。
func NewWorkerSmartSearchProducer(addr, username, password string, db int) (*WorkerSmartSearchProducer, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	queue, err := bullmq.NewQueue("smartSearch", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	return &WorkerSmartSearchProducer{queue, client}, nil
}

// QueueWorkerSmartSearch 在 ctx 下按 ids 顺序 addBulk，三次尝试/5000ms 指数退避，不新增去重键。
func (s *WorkerSmartSearchProducer) QueueWorkerSmartSearch(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	specs := make([]bullmq.JobSpec, len(ids))
	for i, id := range ids {
		specs[i] = bullmq.JobSpec{Name: "SmartSearch", Data: struct {
			ID string `json:"id"`
		}{id}, Opts: &bullmq.JobOptions{Attempts: bullmq.Int64(3), Backoff: &bullmq.Backoff{Type: "exponential", Delay: 5000}}}
	}
	_, err := s.queue.AddBulk(ctx, specs)
	return err
}

// Close 仅释放本生产者拥有的队列与连接，不暂停或清空任何作业。
func (s *WorkerSmartSearchProducer) Close() error {
	return errors.Join(s.queue.Close(), s.client.Close())
}
