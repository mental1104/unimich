package jobqueue_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/ports"
	bullmq "github.com/taskforcesh/bullmq-go"
)

// TestConsumerAbort 验证维护/失联的立即取消路径；Run 必须等待处理器清理完成，任务留在 active 且不消耗尝试。
// t 使用隔离协议夹具；不通过伪造 Redis 状态或固定等待代替处理器的确切开始/结束信号。
func TestConsumerAbort(t *testing.T) {
	queue := shutdownQueue(t, "workerAbort")
	ctx, timeout := context.WithTimeout(context.Background(), 10*time.Second)
	defer timeout()
	if _, err := queue.Add(ctx, "AbortProbe", struct{}{}, &bullmq.JobOptions{JobID: "abort"}); err != nil {
		t.Fatal(err)
	}
	started, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	// 断言失败也释放测试处理器；真正业务处理器应在取消后完成有界清理。
	defer close(release)
	consumer, err := jobqueue.NewConsumer(jobqueue.ConsumerOptions{Address: "127.0.0.1:6379", Queue: "workerAbort", ShutdownGrace: time.Second}, func(jobCtx context.Context, _ ports.QueuedJob) error {
		close(started)
		<-jobCtx.Done()
		close(cancelled)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return jobCtx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- consumer.Run(ctx) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	consumer.Abort()
	consumer.Abort() // 重复维护通知不能重复关闭 channel。
	select {
	case <-cancelled:
	case <-ctx.Done():
		t.Fatal("Abort failed to cancel active handler")
	}
	select {
	case err := <-done:
		t.Fatalf("Abort returned before handler cleanup: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	release <- struct{}{}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Abort lost cancellation: %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	state, err := queue.JobState(ctx, "abort")
	if err != nil || state != bullmq.StateActive {
		t.Fatalf("Abort incorrectly acknowledged job: %v %v", state, err)
	}
	job, err := queue.Job(ctx, "abort")
	if err != nil || job == nil || job.AttemptsMade != 0 {
		t.Fatalf("Abort removed job or consumed attempt: %v %v", job, err)
	}
}
