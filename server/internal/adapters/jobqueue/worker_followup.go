package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// WorkerFollowUpProducer 拥有原onDone六种下游的生产端；不修改队列元数据或启动消费者。
type WorkerFollowUpProducer struct {
	queues map[string]*bullmq.Queue
	client *redis.Client
}

// NewWorkerFollowUpProducer 用addr/username/password/db建立原immich_bull生产端，部分失败回收自有连接。
// 完成删除、失败保留、默认一次尝试保持；单资产推理/判重在提交时覆盖为三次有界指数退避。
func NewWorkerFollowUpProducer(addr, username, password string, db int) (*WorkerFollowUpProducer, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	s := &WorkerFollowUpProducer{queues: map[string]*bullmq.Queue{}, client: client}
	for _, name := range []string{"thumbnailGeneration", "smartSearch", "faceDetection", "ocr", "videoConversion", "duplicateDetection"} {
		q, err := bullmq.NewQueue(name, &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
		if err != nil {
			return nil, errors.Join(err, s.Close())
		}
		s.queues[name] = q
	}
	return s, nil
}

// QueueWorkerFollowUps 在ctx下按首次队列顺序分组并启动所有addBulk，原Data逐字段保留；JSON错误在投递前返回。
// 本入口只接受固定六个任务，不替调用方处理开关或SQL账本；失败等待其它已开始生产收束后返回首个错误。
func (s *WorkerFollowUpProducer) QueueWorkerFollowUps(ctx context.Context, jobs []ports.QueuedJob) error {
	type batch struct {
		queue *bullmq.Queue
		specs []bullmq.JobSpec
	}
	batches := []batch{}
	for _, job := range jobs {
		queue := ""
		retry := true
		switch job.Name {
		case "AssetGenerateThumbnails":
			queue = "thumbnailGeneration"
			retry = false
		case "SmartSearch":
			queue = "smartSearch"
		case "AssetDetectFaces":
			queue = "faceDetection"
		case "Ocr":
			queue = "ocr"
		case "AssetEncodeVideo":
			queue = "videoConversion"
			retry = false
		case "AssetDetectDuplicates":
			queue = "duplicateDetection"
		default:
			return errors.New("unsupported worker follow-up dispatch")
		}
		var data any
		if len(job.Data) > 0 {
			if err := json.Unmarshal(job.Data, &data); err != nil {
				return err
			}
		}
		// 原queueAll把null/false/空串/0负载换成{}，对象和数组原样传递。
		if data == nil || data == false || data == "" || data == float64(0) {
			data = map[string]any{}
		}
		var options *bullmq.JobOptions
		if retry {
			options = &bullmq.JobOptions{Attempts: bullmq.Int64(3), Backoff: &bullmq.Backoff{Type: "exponential", Delay: 5000}}
		}
		index := -1
		for i, b := range batches {
			if b.queue == s.queues[queue] {
				index = i
				break
			}
		}
		if index < 0 {
			batches = append(batches, batch{queue: s.queues[queue]})
			index = len(batches) - 1
		}
		batches[index].specs = append(batches[index].specs, bullmq.JobSpec{Name: job.Name, Data: data, Opts: options})
	}
	var mu sync.Mutex
	var first error
	var pending sync.WaitGroup
	for _, b := range batches {
		pending.Add(1)
		go func() {
			defer pending.Done()
			if _, err := b.queue.AddBulk(ctx, b.specs); err != nil {
				// 保留原ioredis关闭错误文案，避免驱动差异写入持久阶段账本并改变客户端诊断。
				if errors.Is(err, redis.ErrClosed) {
					err = errors.New("Connection is closed.")
				}
				mu.Lock()
				if first == nil {
					first = err
				}
				mu.Unlock()
			}
		}()
	}
	pending.Wait()
	return first
}

// Close 在全部生产调用结束后关闭自有资源；不暂停、删除或清空任何队列。
func (s *WorkerFollowUpProducer) Close() error {
	var result error
	for _, q := range s.queues {
		result = errors.Join(result, q.Close())
	}
	return errors.Join(result, s.client.Close())
}

var _ ports.WorkerFollowUpJobs = (*WorkerFollowUpProducer)(nil)
