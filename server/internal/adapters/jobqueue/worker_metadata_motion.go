package jobqueue

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// WorkerMetadataMotionProducer 拥有原backgroundTask/videoConversion队列连接，不启用消费者或更新原队列元数据。
type WorkerMetadataMotionProducer struct {
	background, video *bullmq.Queue
	client            *redis.Client
	encodeEnabled     bool
}

// NewWorkerMetadataMotionProducer 使用原默认单次尝试和完成移除，encodeEnabled来自角色策略且默认应为false，构造不清队列、不提交资产账本。
func NewWorkerMetadataMotionProducer(addr, username, password string, db int, encodeEnabled bool) (*WorkerMetadataMotionProducer, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	out := &WorkerMetadataMotionProducer{client: client, encodeEnabled: encodeEnabled}
	for i, name := range []string{"backgroundTask", "videoConversion"} {
		queue, e := bullmq.NewQueue(name, &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
		if e != nil {
			_ = out.Close()
			return nil, e
		}
		if i == 0 {
			out.background = queue
		} else {
			out.video = queue
		}
	}
	return out, nil
}

// QueueWorkerMotionDelete 在ctx下保留显式deleteOnDisk真假并原单项addBulk，不在生产者删除任何文件。
func (s *WorkerMetadataMotionProducer) QueueWorkerMotionDelete(ctx context.Context, id string, deleteOnDisk *bool) error {
	_, e := s.background.AddBulk(ctx, []bullmq.JobSpec{{Name: "AssetDelete", Data: struct {
		ID           string `json:"id"`
		DeleteOnDisk *bool  `json:"deleteOnDisk,omitempty"`
	}{id, deleteOnDisk}}})
	return e
}

// QueueWorkerMetadataMotionEncode 在ctx下只生产原AssetEncodeVideo，阶段账本由应用先行提交。
func (s *WorkerMetadataMotionProducer) QueueWorkerMetadataMotionEncode(ctx context.Context, id string) error {
	if !s.encodeEnabled {
		return nil
	}
	_, e := s.video.AddBulk(ctx, []bullmq.JobSpec{{Name: "AssetEncodeVideo", Data: struct {
		ID string `json:"id"`
	}{id}}})
	return e
}

// Close 回收本生产者的全部连接，可用于构造中途失败，不暂停已有worker。
func (s *WorkerMetadataMotionProducer) Close() error {
	var all []error
	if s.background != nil {
		all = append(all, s.background.Close())
	}
	if s.video != nil {
		all = append(all, s.video.Close())
	}
	if s.client != nil {
		all = append(all, s.client.Close())
	}
	return errors.Join(all...)
}

// WorkerMetadataMotionEncodeEnabled 返回角色策略；默认装配应为false，与原DISABLED_JOB_QUEUES一致。
func (s *WorkerMetadataMotionProducer) WorkerMetadataMotionEncodeEnabled() bool {
	return s.encodeEnabled
}
