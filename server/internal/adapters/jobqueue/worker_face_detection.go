package jobqueue

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// WorkerFaceDetectionProducer 拥有检测/识别/后台任务三队列生产连接，不消费队列或修改元数据。
type WorkerFaceDetectionProducer struct {
	detection, recognition, background *bullmq.Queue
	client                             *redis.Client
}

// NewWorkerFaceDetectionProducer 按原 Redis 参数构造三队列，部分失败回收本轮创建资源。
func NewWorkerFaceDetectionProducer(addr, username, password string, db int) (*WorkerFaceDetectionProducer, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	queues := []*bullmq.Queue{}
	for _, name := range []string{"faceDetection", "facialRecognition", "backgroundTask"} {
		queue, err := bullmq.NewQueue(name, &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
		if err != nil {
			for _, q := range queues {
				_ = q.Close()
			}
			_ = client.Close()
			return nil, err
		}
		queues = append(queues, queue)
	}
	return &WorkerFaceDetectionProducer{queues[0], queues[1], queues[2], client}, nil
}

// QueueWorkerFaceDetection 在 ctx 下批量生产三次尝试/5000ms指数退避的原检测作业，不额外去重。
func (s *WorkerFaceDetectionProducer) QueueWorkerFaceDetection(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	jobs := make([]bullmq.JobSpec, len(ids))
	for i, id := range ids {
		jobs[i] = bullmq.JobSpec{Name: "AssetDetectFaces", Data: struct {
			ID string `json:"id"`
		}{id}, Opts: &bullmq.JobOptions{Attempts: bullmq.Int64(3), Backoff: &bullmq.Backoff{Type: "exponential", Delay: 5000}}}
	}
	_, err := s.detection.AddBulk(ctx, jobs)
	return err
}

// QueueWorkerFaceRecognition 保留全库识别去重与单脸批次；两类调用均启动并等待，单侧失败不吞掉另一侧结果。
func (s *WorkerFaceDetectionProducer) QueueWorkerFaceRecognition(ctx context.Context, all bool, ids []string) error {
	failures := make(chan error, 1)
	if all {
		go func() {
			_, err := s.recognition.Add(ctx, "FacialRecognitionQueueAll", struct {
				Force bool `json:"force"`
			}{false}, &bullmq.JobOptions{Deduplication: &bullmq.DeduplicationOptions{ID: "FacialRecognitionQueueAll"}})
			failures <- err
		}()
	}
	var singleErr error
	if len(ids) > 0 {
		jobs := make([]bullmq.JobSpec, len(ids))
		for i, id := range ids {
			jobs[i] = bullmq.JobSpec{Name: "FacialRecognition", Data: struct {
				ID string `json:"id"`
			}{id}, Opts: &bullmq.JobOptions{Attempts: bullmq.Int64(3), Backoff: &bullmq.Backoff{Type: "exponential", Delay: 5000}}}
		}
		_, singleErr = s.recognition.AddBulk(ctx, jobs)
	}
	if all {
		allErr := <-failures
		if allErr != nil {
			return allErr
		}
	}
	return singleErr
}

// QueueWorkerFacePersonCleanup 在 ctx 下生产原无 payload 清理任务，不注入额外重试或 jobId。
func (s *WorkerFaceDetectionProducer) QueueWorkerFacePersonCleanup(ctx context.Context) error {
	_, err := s.background.Add(ctx, "PersonCleanup", struct{}{}, nil)
	return err
}

// Close 只关闭本实例持有的资源，不暂停、清空或删除任务。
func (s *WorkerFaceDetectionProducer) Close() error {
	return errors.Join(s.detection.Close(), s.recognition.Close(), s.background.Close(), s.client.Close())
}
