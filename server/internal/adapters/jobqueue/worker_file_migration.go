package jobqueue

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// WorkerFileMigrationProducer 只生产原migration队列；不消费默认停用队列，不修改其元数据。
type WorkerFileMigrationProducer struct {
	queue   *bullmq.Queue
	client  *redis.Client
	enabled bool
}

// NewWorkerFileMigrationProducer 使用原连接信息与默认单次/完成移除，enabled必须来自角色停用策略；生产默认false，构造失败释放本轮连接。
func NewWorkerFileMigrationProducer(addr, username, password string, db int, enabled bool) (*WorkerFileMigrationProducer, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	queue, err := bullmq.NewQueue("migration", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	return &WorkerFileMigrationProducer{queue, client, enabled}, nil
}

// WorkerMigrationJobCounts 在ctx下读取原active/waiting，不把当前QueueAll视作不存在或添加暂停控制。
func (s *WorkerFileMigrationProducer) WorkerMigrationJobCounts(ctx context.Context) (int64, int64, error) {
	counts, err := s.queue.JobCounts(ctx, bullmq.StateActive, bullmq.StateWaiting)
	return counts[bullmq.StateActive], counts[bullmq.StateWaiting], err
}

// QueueWorkerMigrationAssets 按ids顺序一次addBulk，每项沿原默认单次尝试，无稳定ID去重；停用时不实际投递。
func (s *WorkerFileMigrationProducer) QueueWorkerMigrationAssets(ctx context.Context, ids []string) error {
	specs := make([]bullmq.JobSpec, len(ids))
	for i, id := range ids {
		specs[i] = bullmq.JobSpec{Name: "AssetFileMigration", Data: struct {
			ID string `json:"id"`
		}{id}}
	}
	if !s.enabled || len(specs) == 0 {
		return nil
	}
	_, err := s.queue.AddBulk(ctx, specs)
	return err
}

// QueueWorkerMigrationPeople 按原每个owner/group投递人物迁移，原未指定额外重试/去重。
func (s *WorkerFileMigrationProducer) QueueWorkerMigrationPeople(ctx context.Context, people []ports.WorkerMigrationPerson) error {
	specs := make([]bullmq.JobSpec, len(people))
	for i, p := range people {
		specs[i] = bullmq.JobSpec{Name: "PersonFileMigration", Data: struct {
			OwnerID       string `json:"ownerId"`
			PersonGroupID string `json:"personGroupId"`
		}{p.OwnerID, p.PersonGroupID}}
	}
	if !s.enabled || len(specs) == 0 {
		return nil
	}
	_, err := s.queue.AddBulk(ctx, specs)
	return err
}

// Close 回收自有队列/连接，不暂停、清空或删除已有任务。
func (s *WorkerFileMigrationProducer) Close() error {
	return errors.Join(s.queue.Close(), s.client.Close())
}
