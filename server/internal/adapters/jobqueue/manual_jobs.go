package jobqueue

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// ManualJobs 复用 background 的连接，拥有其他原队列的生产/查询连接；不改原 worker 的 metadata。
type ManualJobs struct {
	client       *redis.Client
	queues       map[string]*bullmq.Queue
	owned        []*bullmq.Queue
	queueClients []*redis.Client
}

// NewManualJobs 使用 addr/username/password/db 创建原队列连接并复用 background；失败时回收本次连接，不启动 worker。
func NewManualJobs(addr, username, password string, db int, background *Background) (*ManualJobs, error) {
	result := &ManualJobs{client: newProducerRedisClient(addr, username, password, db, 2), queues: map[string]*bullmq.Queue{"backgroundTask": background.queue}}
	for _, name := range domain.QueueNames() {
		if name == "backgroundTask" {
			continue
		}
		// 每条队列保留独立连接池；Backend不拥有显式Client，统一由本适配器关闭。
		client := newProducerRedisClient(addr, username, password, db, 2)
		result.queueClients = append(result.queueClients, client)
		q, e := bullmq.NewQueue(name, &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
		if e != nil {
			_ = result.Close()
			return nil, e
		}
		result.queues[name] = q
		result.owned = append(result.owned, q)
	}
	return result, nil
}

// EnqueueManual 在 ctx 下把 job 的线名/负载交官方 Go BullMQ 库；job 由应用层的固定手动映射产生，不产生伪造终态。
func (s *ManualJobs) EnqueueManual(ctx context.Context, job domain.ManualJob) (string, error) {
	q := s.queues[job.Queue]
	if q == nil {
		return "", errors.New("unsupported manual job queue")
	}
	// 原生产者对备份及聚类批量作业启用无 TTL 去重，任务移除/完成后释放；默认重试及完成删除选项仍继承队列。
	var options *bullmq.JobOptions
	if job.Name == "DatabaseBackup" || job.Name == "FacialRecognitionQueueAll" {
		options = &bullmq.JobOptions{Deduplication: &bullmq.DeduplicationOptions{ID: job.Name}}
	}
	if job.Name == "AssetGenerateThumbnails" && job.Data.ID != "" {
		options = &bullmq.JobOptions{Deduplication: &bullmq.DeduplicationOptions{ID: "thumbnail-repair-" + job.Data.ID}}
	}
	row, e := addObserved(ctx, q, job.Name, job.Data, options)
	if e != nil {
		return "", e
	}
	return row.ID, nil
}

// SearchQueueJobs 在 ctx 下读取 name 的实际任务；statuses 保留调用顺序，paused 兼容查询由应用层展开。
func (s *ManualJobs) SearchQueueJobs(ctx context.Context, name string, statuses []string) ([]domain.QueueJob, error) {
	q := s.queues[name]
	if q == nil {
		return nil, errors.New("unsupported queue")
	}
	states := make([]bullmq.JobState, 0, len(statuses))
	for _, status := range statuses {
		states = append(states, bullmq.JobState(status))
	}
	// 与原 getJobs(types, 0, 1000) 一致，端点包含 1000；不能换成全局只截取 1000 项。
	jobs, err := q.Jobs(ctx, 0, 1000, false, states...)
	if err != nil {
		return nil, err
	}
	result := make([]domain.QueueJob, 0, len(jobs))
	for _, job := range jobs {
		result = append(result, domain.QueueJob{ID: job.ID, Name: job.Name, Data: job.Data, Timestamp: job.Timestamp})
	}
	return result, nil
}

// EmptyQueueJobs 在 ctx 的超时/取消范围内清空 name 的等待任务；includeFailed 仅额外删除最多 1000 个失败任务。
// 与原 drain() 默认参数一致，必须保留 delayed；不能使用 obliterate 或无限量清理改变范围。
func (s *ManualJobs) EmptyQueueJobs(ctx context.Context, name string, includeFailed bool) error {
	q := s.queues[name]
	if q == nil {
		return errors.New("unsupported queue")
	}
	if err := q.Drain(ctx, false); err != nil {
		return err
	}
	if includeFailed {
		_, err := q.Clean(ctx, 0, 1000, bullmq.StateFailed)
		return err
	}
	return nil
}

// Close 仅关闭本适配器拥有的连接；background 由其创建者单独关闭。
func (s *ManualJobs) Close() error {
	var failures []error
	if err := s.client.Close(); err != nil {
		failures = append(failures, err)
	}
	for _, q := range s.owned {
		if e := q.Close(); e != nil {
			failures = append(failures, e)
		}
	}
	for _, client := range s.queueClients {
		if err := client.Close(); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// ClearFailedQueue 在 ctx 下仅删除 name 的最多 1000 个失败项；不能复用 drain，否则会误删待执行作业。
func (s *ManualJobs) ClearFailedQueue(ctx context.Context, name string) error {
	q := s.queues[name]
	if q == nil {
		return errors.New("unsupported queue")
	}
	_, err := q.Clean(ctx, 0, 1000, bullmq.StateFailed)
	return err
}

// QueueIsActive 在 ctx 下只读取 name 的 active；其他统计损坏不能把原 start 入队后错误提前到入队前。
func (s *ManualJobs) QueueIsActive(ctx context.Context, name string) (bool, error) {
	q := s.queues[name]
	if q == nil {
		return false, errors.New("unsupported queue")
	}
	counts, err := q.JobCounts(ctx, bullmq.StateActive)
	return counts[bullmq.StateActive] > 0, err
}
