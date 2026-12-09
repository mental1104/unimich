package jobqueue_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// shutdownQueue 只在隔离协议环境建立 name 队列；测试结束后回收 producer 的连接。
func shutdownQueue(t *testing.T, name string) *bullmq.Queue {
	t.Helper()
	if os.Getenv("UNIMICH_WORKER_PROTOCOL_TEST") != "isolated" {
		t.Skip("Run isolated worker protocol harness")
	}
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", ContextTimeoutEnabled: true})
	queue, err := bullmq.NewQueue(name, &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true})
	if err != nil {
		client.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { queue.Close(); client.Close() })
	return queue
}

// TestConsumerGracefulShutdown 在任务确实运行后取消进程，确认宽限内锁与任务上下文持续有效且任务完成。
func TestConsumerGracefulShutdown(t *testing.T) {
	queue := shutdownQueue(t, "workerGraceful")
	ctx, timeout := context.WithTimeout(context.Background(), 10*time.Second)
	defer timeout()
	if _, err := queue.Add(ctx, "ShutdownProbe", struct{}{}, &bullmq.JobOptions{JobID: "graceful"}); err != nil {
		t.Fatal(err)
	}
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	released := false
	// 即使中间断言失败也释放处理器，避免清理等待测试自身的永久阻塞。
	defer func() {
		if !released {
			close(release)
		}
	}()
	consumer, err := jobqueue.NewConsumer(jobqueue.ConsumerOptions{Address: "127.0.0.1:6379", Queue: "workerGraceful", ShutdownGrace: 2 * time.Second}, func(ctx context.Context, _ ports.QueuedJob) error {
		started <- ctx
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- consumer.Run(runCtx) }()
	var jobCtx context.Context
	select {
	case jobCtx = <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	stop()
	select {
	case <-jobCtx.Done():
		t.Fatal("Graceful stop cancelled active job")
	case err := <-done:
		t.Fatalf("Graceful stop returned before active job: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	released = true
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	state, err := queue.JobState(ctx, "graceful")
	if err != nil || state != bullmq.StateCompleted {
		t.Fatalf("Graceful job did not complete: %v %v", state, err)
	}
	if err := consumer.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestConsumerForcedShutdown 超出宽限后取消在途处理器，任务应保留 active 供真实 stalled 恢复。
// 本检查不等待默认 30 秒失锁恢复，因此不把保留 active 当作恢复已验收。
func TestConsumerForcedShutdown(t *testing.T) {
	queue := shutdownQueue(t, "workerForced")
	ctx, timeout := context.WithTimeout(context.Background(), 10*time.Second)
	defer timeout()
	if _, err := queue.Add(ctx, "ShutdownProbe", struct{}{}, &bullmq.JobOptions{JobID: "forced"}); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	cancelled := make(chan struct{})
	consumer, err := jobqueue.NewConsumer(jobqueue.ConsumerOptions{Address: "127.0.0.1:6379", Queue: "workerForced", ShutdownGrace: 50 * time.Millisecond}, func(ctx context.Context, _ ports.QueuedJob) error {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- consumer.Run(runCtx) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Missing shutdown deadline error: %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-cancelled:
	default:
		t.Fatal("Active job context was not cancelled")
	}
	state, err := queue.JobState(ctx, "forced")
	if err != nil || state != bullmq.StateActive {
		t.Fatalf("Forced job was incorrectly acknowledged: %v %v", state, err)
	}
	job, err := queue.Job(ctx, "forced")
	if err != nil || job == nil {
		t.Fatalf("Forced job disappeared: %v", err)
	}
	if job.AttemptsMade != 0 {
		t.Fatalf("Cancellation consumed an attempt: %d", job.AttemptsMade)
	}
}

// TestConsumerPermanentFailure 验证领域不可恢复错误跨适配层后只执行一次，错误中的格式字符保持原字节。
func TestConsumerPermanentFailure(t *testing.T) {
	queue := shutdownQueue(t, "workerPermanent")
	ctx, timeout := context.WithTimeout(context.Background(), 10*time.Second)
	defer timeout()
	if _, err := queue.Add(ctx, "PermanentProbe", struct{}{}, &bullmq.JobOptions{JobID: "permanent", Attempts: bullmq.Int64(3)}); err != nil {
		t.Fatal(err)
	}
	consumer, err := jobqueue.NewConsumer(jobqueue.ConsumerOptions{Address: "127.0.0.1:6379", Queue: "workerPermanent", ShutdownGrace: time.Second}, func(context.Context, ports.QueuedJob) error {
		return &domain.UnrecoverableJobError{Message: "job failed at 100% with %s"}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Close()
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- consumer.Run(runCtx) }()
	for {
		state, err := queue.JobState(ctx, "permanent")
		if err != nil {
			t.Fatal(err)
		}
		if state == bullmq.StateFailed {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("Consumer stopped early: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	job, err := queue.Job(ctx, "permanent")
	if err != nil || job == nil {
		t.Fatalf("Failed job missing: %v", err)
	}
	if job.AttemptsMade != 1 || job.FailedReason != "job failed at 100% with %s" {
		t.Fatalf("Permanent failure changed: attempts=%d reason=%q", job.AttemptsMade, job.FailedReason)
	}
}
