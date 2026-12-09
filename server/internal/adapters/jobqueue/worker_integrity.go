package jobqueue

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// WorkerIntegrityProducer 仅持有原integrityCheck生产资源，不创建消费者、去重键、额外重试或队列清理。
type WorkerIntegrityProducer struct {
	queue  *bullmq.Queue
	client *redis.Client
}

// NewWorkerIntegrityProducer 根据原Redis配置创建单次尝试/完成移除的生产端；返回对象由调用方Close。
func NewWorkerIntegrityProducer(addr, username, password string, db int) (*WorkerIntegrityProducer, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	queue, err := bullmq.NewQueue("integrityCheck", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	return &WorkerIntegrityProducer{queue, client}, nil
}

// QueueWorkerIntegrity 在ctx下按原queueAll单条addBulk投递name/payload，接受原调度入口和六个下游名字。
func (s *WorkerIntegrityProducer) QueueWorkerIntegrity(ctx context.Context, name string, payload json.RawMessage) error {
	switch name {
	case "IntegrityUntrackedFilesQueueAll", "IntegrityMissingFilesQueueAll", "IntegrityChecksumFiles", "IntegrityUntrackedFiles", "IntegrityUntrackedRefresh", "IntegrityMissingFiles", "IntegrityMissingFilesRefresh", "IntegrityChecksumFilesRefresh", "IntegrityDeleteReports":
	default:
		return errors.New("unsupported integrity dispatch")
	}
	_, err := s.queue.AddBulk(ctx, []bullmq.JobSpec{{Name: name, Data: payload}})
	return err
}

// Close 回收本对象的资源，不暂停或删除既有完整性任务，必须在在途生产结束后调用。
func (s *WorkerIntegrityProducer) Close() error {
	return errors.Join(s.queue.Close(), s.client.Close())
}
