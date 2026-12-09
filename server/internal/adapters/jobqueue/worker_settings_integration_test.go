package jobqueue_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/ports"
	bullmq "github.com/taskforcesh/bullmq-go"
)

// TestConsumerDynamicConcurrency 的 t 使用专用 Valkey，验证 1→3→1 的实际取任务边界和无丢失完成。
func TestConsumerDynamicConcurrency(t *testing.T) {
	queue := shutdownQueue(t, "workerConcurrency")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for i := 0; i < 6; i++ {
		if _, err := queue.Add(ctx, "ConcurrencyProbe", struct{}{}, &bullmq.JobOptions{JobID: fmt.Sprintf("concurrency-%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	started, finished := make(chan string, 6), make(chan string, 6)
	release := make(chan struct{}, 6)
	consumer, err := jobqueue.NewConsumer(jobqueue.ConsumerOptions{Address: "127.0.0.1:6379", Queue: "workerConcurrency", Concurrency: 1}, func(ctx context.Context, job ports.QueuedJob) error {
		started <- job.ID
		select {
		case <-release:
			finished <- job.ID
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- consumer.Run(runCtx) }()
	// 先释放测试自身的阻塞任务再等待关闭；任意断言失败也不能挂住清理。
	defer func() { close(release); stop(); <-done; consumer.Close() }()
	settings := jobqueue.NewWorkerConcurrency(map[string]*jobqueue.Consumer{"workerConcurrency": consumer})
	seen := map[string]bool{}
	// next 接收一次实际启动，重复执行同一 ID 或超时均为失败。
	next := func() {
		t.Helper()
		select {
		case id := <-started:
			if seen[id] {
				t.Fatalf("Duplicate execution: %s", id)
			}
			seen[id] = true
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	// quiet 观察有积压任务时没有额外启动，覆盖缩容后尚有多任务运行的窗口。
	quiet := func() {
		t.Helper()
		select {
		case id := <-started:
			t.Fatalf("Unexpected admission: %s", id)
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	next()
	quiet()
	if err := settings.SetWorkerQueueConcurrency(ctx, "workerConcurrency", 3); err != nil {
		t.Fatal(err)
	}
	next()
	next()
	quiet()
	if err := settings.SetWorkerQueueConcurrency(ctx, "workerConcurrency", 1); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		release <- struct{}{}
		select {
		case <-finished:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		quiet()
	}
	for i := 0; i < 3; i++ {
		release <- struct{}{}
		next()
		quiet()
	}
	release <- struct{}{}
	// 必须等待 Redis 已提交 completed，不能以处理器返回或日志输出替代持久化成功。
	for {
		complete := 0
		for i := 0; i < 6; i++ {
			state, err := queue.JobState(ctx, fmt.Sprintf("concurrency-%d", i))
			if err != nil {
				t.Fatal(err)
			}
			if state == bullmq.StateCompleted {
				complete++
			}
		}
		if complete == 6 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if len(seen) != 6 {
		t.Fatalf("Missing tasks: %v", seen)
	}
	if err := settings.SetWorkerQueueConcurrency(ctx, "workerConcurrency", 0); err == nil {
		t.Fatal("Invalid concurrency accepted")
	}
	if err := settings.SetWorkerQueueConcurrency(ctx, "migration", 0); err != nil {
		t.Fatal("Disabled queue was configured", err)
	}
}
