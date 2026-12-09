package jobqueue

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
	"time"
)

// WorkerFacialRecognitionProducer 拥有原识别/缩略图/检测队列生产连接，后两者亦用于等待上游active。
type WorkerFacialRecognitionProducer struct {
	recognition, thumbnail, detection *bullmq.Queue
	client                            *redis.Client
}

// NewWorkerFacialRecognitionProducer 按原Redis配置构造，不改变队列元数据或接管消费者。
func NewWorkerFacialRecognitionProducer(addr, username, password string, db int) (*WorkerFacialRecognitionProducer, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	queues := []*bullmq.Queue{}
	for _, name := range []string{"facialRecognition", "thumbnailGeneration", "faceDetection"} {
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
	return &WorkerFacialRecognitionProducer{queues[0], queues[1], queues[2], client}, nil
}

// WaitWorkerRecognitionUpstream 保留原一秒轮询，仅等待两个上游active，不因waiting/delayed阻塞；ctx取消立即退出。
func (s *WorkerFacialRecognitionProducer) WaitWorkerRecognitionUpstream(ctx context.Context) error {
	for {
		pending := int64(0)
		for _, queue := range []*bullmq.Queue{s.thumbnail, s.detection} {
			counts, err := queue.JobCounts(ctx, bullmq.StateActive)
			if err != nil {
				return err
			}
			pending += counts[bullmq.StateActive]
		}
		if pending == 0 {
			return ctx.Err()
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// WaitingWorkerRecognitionJobs 读取原waiting计数，不把active/paused/prioritized加进waiting条件。
func (s *WorkerFacialRecognitionProducer) WaitingWorkerRecognitionJobs(ctx context.Context) (int64, error) {
	counts, err := s.recognition.JobCounts(ctx, bullmq.StateWaiting)
	return counts[bullmq.StateWaiting], err
}

// QueueWorkerRecognitionBatch 在ctx下批量生产原 deferred:false 单脸任务，保留三次/5000ms指数退避。
func (s *WorkerFacialRecognitionProducer) QueueWorkerRecognitionBatch(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	jobs := make([]bullmq.JobSpec, len(ids))
	for i, id := range ids {
		jobs[i] = bullmq.JobSpec{Name: "FacialRecognition", Data: struct {
			ID       string `json:"id"`
			Deferred bool   `json:"deferred"`
		}{id, false}, Opts: &bullmq.JobOptions{Attempts: bullmq.Int64(3), Backoff: &bullmq.Backoff{Type: "exponential", Delay: 5000}}}
	}
	_, err := s.recognition.AddBulk(ctx, jobs)
	return err
}

// DeferWorkerRecognitionFace 在ctx下只生成一次deferred:true任务；不设置去重id或无界重试。
func (s *WorkerFacialRecognitionProducer) DeferWorkerRecognitionFace(ctx context.Context, id string) error {
	_, err := s.recognition.Add(ctx, "FacialRecognition", struct {
		ID       string `json:"id"`
		Deferred bool   `json:"deferred"`
	}{id, true}, &bullmq.JobOptions{Attempts: bullmq.Int64(3), Backoff: &bullmq.Backoff{Type: "exponential", Delay: 5000}})
	return err
}

// QueueWorkerRecognitionThumbnail 在ctx下以原priority=1生产owner/group任务，不添加资产id。
func (s *WorkerFacialRecognitionProducer) QueueWorkerRecognitionThumbnail(ctx context.Context, owner, group string) error {
	_, err := s.thumbnail.Add(ctx, "PersonGenerateThumbnail", struct {
		OwnerID       string `json:"ownerId"`
		PersonGroupID string `json:"personGroupId"`
	}{owner, group}, &bullmq.JobOptions{Priority: bullmq.Int64(1)})
	return err
}

// Close 回收本实例持有资源；不暂停、清空或关闭调用者消费者。
func (s *WorkerFacialRecognitionProducer) Close() error {
	return errors.Join(s.recognition.Close(), s.thumbnail.Close(), s.detection.Close(), s.client.Close())
}
