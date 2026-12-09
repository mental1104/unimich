package jobqueue

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// WorkerDatabaseBackupProducer 只生产原backupDatabase队列，不接管消费者或改队列元数据。
type WorkerDatabaseBackupProducer struct {
	queue  *bullmq.Queue
	client *redis.Client
}

// NewWorkerDatabaseBackupProducer 按原addr/username/password/db创建连接；任务默认单次且完成移除。
func NewWorkerDatabaseBackupProducer(addr, username, password string, db int) (*WorkerDatabaseBackupProducer, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	queue, err := bullmq.NewQueue("backupDatabase", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	return &WorkerDatabaseBackupProducer{queue, client}, nil
}

// QueueWorkerDatabaseBackup 在ctx下使用原无TTL DatabaseBackup去重键，不以新jobId替代去重。
func (s *WorkerDatabaseBackupProducer) QueueWorkerDatabaseBackup(ctx context.Context) error {
	_, err := s.queue.Add(ctx, "DatabaseBackup", struct{}{}, &bullmq.JobOptions{Deduplication: &bullmq.DeduplicationOptions{ID: "DatabaseBackup"}})
	return err
}

// Close 回收自有生产者连接，不删除或清空现有任务。
func (s *WorkerDatabaseBackupProducer) Close() error {
	return errors.Join(s.queue.Close(), s.client.Close())
}
