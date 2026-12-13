package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
	"log/slog"
)

// WorkerTimelineConsumer 借用已注册的独立队列，使用统一并发上限及maxStalledCount=1，不更改普通队列。
type WorkerTimelineConsumer struct{ *Consumer }

// NewWorkerTimelineConsumer 对已启用timeline注册原全局上限并创建真实消费者；保留原未设置worker.name的行为。
// disabled 不碰旧队列；process接收原freeze-date负载，业务失败交给BullMQ有界重试，不自行改Redis状态。
func NewWorkerTimelineConsumer(ctx context.Context, queue *TimelineDates, options ConsumerOptions, process ports.JobProcessor) (*WorkerTimelineConsumer, error) {
	if queue == nil || !queue.Enabled() {
		return nil, nil
	}
	if process == nil {
		return nil, errors.New("timeline processor required")
	}
	if err := queue.queue.SetGlobalConcurrency(ctx, domain.TimelineDateMaxConcurrency); err != nil {
		return nil, err
	}
	client := newProducerRedisClient(options.Address, options.Username, options.Password, options.Database, domain.TimelineDateMaxConcurrency+2)
	stalled := 1
	worker, err := bullmq.NewWorker(timelineDateQueueName, func(ctx context.Context, job *bullmq.Job) (any, error) {
		attempts := int64(1)
		if job.Opts != nil && job.Opts.Attempts != nil {
			attempts = *job.Opts.Attempts
		}
		envelope := ports.QueuedJob{ID: job.ID, Name: job.Name, Queue: timelineDateQueueName, Data: append(json.RawMessage{}, job.Data...), Attempt: job.AttemptsMade + 1, MaxAttempts: attempts}
		err := process(ctx, envelope)
		var permanent *domain.UnrecoverableJobError
		if errors.As(err, &permanent) {
			return nil, bullmq.NewUnrecoverableError("%s", permanent.Message)
		}
		return nil, err
	}, &bullmq.WorkerOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), Concurrency: domain.TimelineDateMaxConcurrency, MaxStalledCount: &stalled, OnError: func(err error) { slog.Error("Timeline worker connection failed", "error", err) }})
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	return &WorkerTimelineConsumer{&Consumer{worker: worker, client: client, abort: make(chan struct{})}}, nil
}

// Run 沿原自定义Worker.close正常退出时无限等待在途原子发布；Abort才取消处理器并保留未确认作业供stalled恢复。
// 调用者需在Run返回后才关闭借用的queue/数据库/文件适配，不能把ctx取消当作原片写入已结束。
func (c *WorkerTimelineConsumer) Run(ctx context.Context) error {
	if !c.started.CompareAndSwap(false, true) {
		return errors.New("timeline consumer already started")
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(err, c.Close())
	}
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.worker.Run(runCtx) }()
	select {
	case err := <-done:
		return errors.Join(err, c.Close())
	case <-c.abort:
		cancel()
		err := <-done
		return errors.Join(err, c.Close())
	case <-ctx.Done():
		// 正常关闭可以无限等待原子发布，但维护租约随后失效时仍必须能取消真实处理器。
		closed := make(chan error, 1)
		go func() { closed <- c.Close() }()
		var err error
		select {
		case err = <-closed:
		case <-c.abort:
			cancel()
			err = <-closed
		}
		<-done
		return err
	}
}
