package jobqueue

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// WorkerNotificationProducer 只拥有 notifications 队列生产连接，不接管原消费者。
type WorkerNotificationProducer struct {
	queue  *bullmq.Queue
	client *redis.Client
}

// NewWorkerNotificationProducer 按 addr/username/password/db 构造原单次/完成移除生产者，失败清理自有连接。
func NewWorkerNotificationProducer(addr, username, password string, db int) (*WorkerNotificationProducer, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	queue, err := bullmq.NewQueue("notifications", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	return &WorkerNotificationProducer{queue, client}, nil
}

// QueueWorkerNotificationMail 在 ctx 下发送原 SendMail/mail，无额外资产去重或重试覆盖。
func (s *WorkerNotificationProducer) QueueWorkerNotificationMail(ctx context.Context, mail ports.WorkerNotificationMail) error {
	_, err := s.queue.AddBulk(ctx, []bullmq.JobSpec{{Name: "SendMail", Data: mail}})
	return err
}

// Close 回收自有队列/连接，不清空、暂停或删除任务。
func (s *WorkerNotificationProducer) Close() error {
	return errors.Join(s.queue.Close(), s.client.Close())
}
