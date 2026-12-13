package jobqueue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// ConsumerOptions 明确单个队列的连接、并发和退出宽限；秘密仅用于 Redis 连接。
// Queue 必须由装配层确认已完整实现，不能用部分处理器抢占生产混合队列。
// Concurrency 为零时沿用原启动默认 1；ShutdownGrace 为零时使用 30 秒。
type ConsumerOptions struct {
	Address, Username, Password, Queue string
	Database, Concurrency              int
	ShutdownGrace                      time.Duration
	// WaitForJobs保留完整worker正常停机时等待在途的原行为；租约故障仍可Abort立即取消。
	WaitForJobs bool
}

// Consumer 持有一个 BullMQ worker 及本进程连接；不启动 cron、数据库迁移或全局队列暂停。
// 每个实例只 Run 一次；Close 可并发重入，等待在途任务结束后回收连接。
type Consumer struct {
	abort       chan struct{}
	abortOnce   sync.Once
	started     atomic.Bool
	worker      *bullmq.Worker
	client      *redis.Client
	grace       time.Duration
	waitForJobs bool
	closeOnce   sync.Once
	closeErr    error
}

// NewConsumer 建立 options 指定队列的消费者，不在构造时连接服务或取任务。
// process 必须覆盖该队列的全部任务及业务事件；其错误交给原生 BullMQ 脚本处理，不自行拼 Redis 状态。
func NewConsumer(options ConsumerOptions, process ports.JobProcessor) (*Consumer, error) {
	if process == nil || options.Queue == "" || options.Concurrency < 0 || options.ShutdownGrace < 0 {
		return nil, errors.New("invalid worker consumer options")
	}
	if options.Concurrency == 0 {
		options.Concurrency = 1
	}
	if options.ShutdownGrace == 0 {
		options.ShutdownGrace = 30 * time.Second
	}
	client := newProducerRedisClient(options.Address, options.Username, options.Password, options.Database, options.Concurrency+2)
	var lastQueueError time.Time
	var errorMutex sync.Mutex
	worker, err := bullmq.NewWorker(options.Queue, func(ctx context.Context, job *bullmq.Job) (any, error) {
		attempts := int64(1)
		if job.Opts != nil && job.Opts.Attempts != nil {
			attempts = *job.Opts.Attempts
		}
		envelope := ports.QueuedJob{ID: job.ID, Name: job.Name, Queue: job.QueueName, Data: append([]byte(nil), job.Data...), Attempt: job.AttemptsMade + 1, MaxAttempts: attempts}
		slog.Info("Worker job started", "queue", envelope.Queue, "job", envelope.Name, "job_id", envelope.ID, "attempt", envelope.Attempt)
		err := process(ctx, envelope)
		if errors.Is(err, errAwaitIntakeDate) {
			// 释放元数据槽位，保留原 jobId、优先级、来源与重试预算。
			if err = job.MoveToDelayed(ctx, 3*time.Second); err != nil {
				return nil, err
			}
			return nil, bullmq.ErrDelayed
		}
		if err != nil {
			slog.Error("Worker job attempt failed", "queue", envelope.Queue, "job", envelope.Name, "job_id", envelope.ID, "error", err)
		} else {
			slog.Info("Worker job completed", "queue", envelope.Queue, "job", envelope.Name, "job_id", envelope.ID)
		}
		// 原 JobRun 监听器无返回值；不把应用业务结果对象写成不同的 BullMQ returnvalue。
		var permanent *domain.UnrecoverableJobError
		if errors.As(err, &permanent) {
			return nil, bullmq.NewUnrecoverableError("%s", err.Error())
		}
		return nil, err
	}, &bullmq.WorkerOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), Name: "microservices", Concurrency: options.Concurrency, OnError: func(err error) {
		errorMutex.Lock()
		if time.Since(lastQueueError) < 5*time.Second {
			errorMutex.Unlock()
			return
		}
		lastQueueError = time.Now()
		errorMutex.Unlock()
		slog.Error("Worker queue connection error", "queue", options.Queue, "error", err)
	}})
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	return &Consumer{worker: worker, client: client, grace: options.ShutdownGrace, waitForJobs: options.WaitForJobs, abort: make(chan struct{})}, nil
}

// Run 开始消费；ctx 取消后先停止取新任务，保留在途任务上下文和锁续约直到宽限结束。
// 超过宽限时取消处理器，未完成任务留待 stalled 恢复，返回 DeadlineExceeded；不伪造完成或清空队列。
// 调用方应在退出路径等待 Run 返回；处理器必须遵守 ctx 取消约定。
func (c *Consumer) Run(ctx context.Context) error {
	if !c.started.CompareAndSwap(false, true) {
		return errors.New("worker consumer already started")
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(err, c.Close())
	}
	select {
	case <-c.abort:
		return errors.Join(context.Canceled, c.Close())
	default:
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
		closed := make(chan error, 1)
		go func() { closed <- c.Close() }()
		if c.waitForJobs {
			select {
			case err := <-closed:
				<-done
				return err
			case <-c.abort:
				cancel()
				err := <-closed
				<-done
				return errors.Join(context.Canceled, err)
			}
		}
		timer := time.NewTimer(c.grace)
		defer timer.Stop()
		select {
		case err := <-closed:
			<-done
			return err
		case <-c.abort:
			cancel()
			err := <-closed
			<-done
			return errors.Join(context.Canceled, err)
		case <-timer.C:
			cancel()
			err := <-closed
			<-done
			return errors.Join(fmt.Errorf("worker shutdown grace exceeded: %w", context.DeadlineExceeded), err)
		}
	}
}

// Abort 在数据库或维护租约状态未知时立即取消在途上下文；队列保留未确认任务供 stalled 恢复。
// 调用方仍需等待 Run 返回后释放后台租约，不能把发送停止信号当作实际退出。
func (c *Consumer) Abort() { c.abortOnce.Do(func() { close(c.abort) }) }

// Close 停止提取任务并等待在途任务结束，随后释放本实例拥有的连接；重复调用返回同一结果。
// 不在处理器内部同步调用，否则会等待自己；正常信号退出应取消 Run 的 ctx。
func (c *Consumer) Close() error {
	c.closeOnce.Do(func() { c.closeErr = errors.Join(c.worker.Close(), c.client.Close()) })
	return c.closeErr
}
