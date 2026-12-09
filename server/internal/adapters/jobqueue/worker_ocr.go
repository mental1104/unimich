package jobqueue

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// WorkerOCRProducer 生产原 ocr 队列作业；自有连接不接管消费或修改队列元数据。
type WorkerOCRProducer struct {
	queue    *bullmq.Queue
	workflow *bullmq.Queue
	client   *redis.Client
}

// NewWorkerOCRProducer 按原 addr/username/password/db 连接，保留单次尝试、完成移除和失败保留默认。
func NewWorkerOCRProducer(addr, username, password string, db int) (*WorkerOCRProducer, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	queue, err := bullmq.NewQueue("ocr", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	workflow, err := bullmq.NewQueue("workflow", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
	if err != nil {
		_ = queue.Close()
		_ = client.Close()
		return nil, err
	}
	return &WorkerOCRProducer{queue: queue, workflow: workflow, client: client}, nil
}

// QueueWorkerOCR 在 ctx 下按 ids 顺序 addBulk，原 Ocr 使用三次有界尝试与指数退避，不添加资产 jobId。
func (s *WorkerOCRProducer) QueueWorkerOCR(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	specs := make([]bullmq.JobSpec, len(ids))
	for i, id := range ids {
		specs[i] = bullmq.JobSpec{Name: "Ocr", Data: struct {
			ID string `json:"id"`
		}{id}, Opts: &bullmq.JobOptions{Attempts: bullmq.Int64(3), Backoff: &bullmq.Backoff{Type: "exponential", Delay: 5000}}}
	}
	_, err := s.queue.AddBulk(ctx, specs)
	return err
}

// Close 仅关闭自有连接；不暂停、清空或删除队列任务。
func (s *WorkerOCRProducer) Close() error {
	return errors.Join(s.queue.Close(), s.workflow.Close(), s.client.Close())
}

// QueueWorkerOCRWorkflows 在 ctx 下为 ids 一次 addBulk，保留原事件的候选顺序、assetID 和 trigger。
func (s *WorkerOCRProducer) QueueWorkerOCRWorkflows(ctx context.Context, ids []string, assetID, trigger string) error {
	if len(ids) == 0 {
		return nil
	}
	specs := make([]bullmq.JobSpec, len(ids))
	for i, id := range ids {
		specs[i] = bullmq.JobSpec{Name: "WorkflowAssetTrigger", Data: struct {
			WorkflowID string `json:"workflowId"`
			AssetID    string `json:"assetId"`
			Trigger    string `json:"trigger"`
		}{id, assetID, trigger}}
	}
	_, err := s.workflow.AddBulk(ctx, specs)
	return err
}
