package jobqueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	bullmq "github.com/taskforcesh/bullmq-go"
)

// TestContentIndexOrderedOwnedRedis 在独占 Redis 验证有序 scan/coverage/finish 依赖、三次重试与旧任务保留。
// t 仅使用合成范围，不连接生产或删除旧队列；内部文件并发由应用层测试覆盖。
func TestContentIndexOrderedOwnedRedis(t *testing.T) {
	addr := os.Getenv("UNIMICH_CONTENT_QUEUE_TEST_ADDR")
	if addr == "" {
		t.Skip("Owned Redis harness required")
	}
	if addr != "127.0.0.1:6379" {
		t.Fatal("Owned loopback Redis required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	old, err := NewContentIndexQueue(addr, "", "", 15)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	const run = "00000000000000000000000000f01234"
	if err = old.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = old.Add(ctx, run, []ContentIndexBatch{{After: "a", Through: "b"}}, true); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IMMICH_FORK_CONTENT_INVENTORY_ORDERED", "true")
	q, err := NewContentIndexQueue(addr, "", "", 15)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	if _, err = q.Add(ctx, run, nil, false); err != nil {
		t.Fatal(err)
	}
	events := make(chan string, 16)
	var attempts atomic.Int32
	workerCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	// 网络失败仍是有界的原 scan 重试；coverage 不能提前越过扫描依赖。
	process := func(ctx context.Context, phase string, batch ContentIndexBatch, _ func(any) error) (any, error) {
		if batch.Sample || batch.Seal != (phase == "coverage" || phase == "finish") {
			return nil, errors.New("unexpected sealing policy")
		}
		events <- phase
		if phase == "scan" && attempts.Add(1) < 3 {
			return nil, errors.New("Synthetic transfer failure")
		}
		return true, nil
	}
	go func() { done <- q.RunWithConcurrency(workerCtx, 1, process) }()
	for _, want := range []string{"scan", "scan", "scan", "coverage", "finish"} {
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("Unexpected stage %s instead of %s", got, want)
			}
		case <-ctx.Done():
			t.Fatal("Ordered DAG stalled")
		}
	}
	if job, err := old.q.Job(ctx, run+"-0"); err != nil || job == nil {
		t.Fatal("Original range job disappeared")
	}
	if paused, err := old.q.IsPaused(ctx); err != nil || !paused {
		t.Fatal("Legacy queue was resumed")
	}
	stop()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("Worker did not stop")
	}
}

// TestContentIndexConcurrencyBounds 验证无效并发在连接Redis前拒绝；t核对边界，不产生队列副作用。
func TestContentIndexConcurrencyBounds(t *testing.T) {
	queue := &ContentIndexQueue{}
	for _, concurrency := range []int{-1, 0, 17} {
		if err := queue.RunWithConcurrency(context.Background(), concurrency, nil); err == nil {
			t.Fatal("Invalid inventory concurrency accepted")
		}
	}
}

// TestContentIndexParallelOwnedRedis 用独占Redis验证两个副本合计不超过2、4、8或16批，额外批次等待。
// t 接收超时和并发上限断言；所有任务均为合成数据，不访问生产队列或照片。
func TestContentIndexParallelOwnedRedis(t *testing.T) {
	addr := os.Getenv("UNIMICH_CONTENT_QUEUE_TEST_ADDR")
	if addr == "" {
		t.Skip("Owned Redis harness required")
	}
	if addr != "127.0.0.1:6379" {
		t.Fatal("Owned loopback Redis required")
	}
	for _, concurrency := range []int{2, 4, 8, 16} {
		t.Run(fmt.Sprint(concurrency), func(t *testing.T) { checkContentIndexParallel(t, addr, concurrency) })
	}
}

// checkContentIndexParallel 在独占addr按concurrency创建上限+1个合成批次；t检查全局等待与恢复。
// 每个配置使用不同Redis数据库，完成后停止两个消费者，不访问生产。
func checkContentIndexParallel(t *testing.T, addr string, concurrency int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	q, err := NewContentIndexQueue(addr, "", "", 16-concurrency)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	other, err := NewContentIndexQueue(addr, "", "", 16-concurrency)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	entered := make(chan struct{}, concurrency+1)
	release := make(chan struct{})
	finished := make(chan error, 2)
	workerCtx, stop := context.WithCancel(ctx)
	defer stop()
	// 两个消费者共享全局上限；扫描节点等待统一屏障，不允许额外批次提前进入。
	process := func(ctx context.Context, phase string, batch ContentIndexBatch, _ func(any) error) (any, error) {
		if batch.Seal || !batch.Sample {
			return nil, errors.New("sample must not seal")
		}
		if phase == "scan" {
			entered <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return true, nil
	}
	go func() { finished <- q.RunWithConcurrency(workerCtx, concurrency, process) }()
	go func() { finished <- other.RunWithConcurrency(workerCtx, concurrency, process) }()
	var batches []ContentIndexBatch
	for i := 0; i <= concurrency; i++ {
		batches = append(batches, ContentIndexBatch{After: fmt.Sprintf("%04d", i), Through: fmt.Sprintf("%04d", i+1)})
	}
	if _, err = q.Add(ctx, fmt.Sprintf("%032x", concurrency), batches, true); err != nil {
		t.Fatal(err)
	}
	for range concurrency {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("Concurrent batches did not start")
		}
	}
	select {
	case <-entered:
		t.Fatal("Global concurrency exceeded configured limit")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("Waiting batch did not resume")
	}
	stop()
	for range 2 {
		select {
		case <-finished:
		case <-ctx.Done():
			t.Fatal("Parallel workers did not stop")
		}
	}
}

// TestContentIndexOwnedRedis 用 network=none 的独占 Redis 核验真实 DAG、暂停、有界失败和指定重试。
// 地址仅接受 loopback，由外部 harness 注入；没有配置则跳过，不连接开发或生产 Redis。
func TestContentIndexOwnedRedis(t *testing.T) {
	addr := os.Getenv("UNIMICH_CONTENT_QUEUE_TEST_ADDR")
	if addr == "" {
		t.Skip("Owned Redis harness required")
	}
	if addr != "127.0.0.1:6379" {
		t.Fatal("Owned loopback Redis required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	q, err := NewContentIndexQueue(addr, "", "", 15)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	waitState := func(id string, state bullmq.JobState) {
		t.Helper()
		for {
			j, e := q.q.Job(ctx, id)
			if e != nil {
				t.Fatal(e)
			}
			if j != nil {
				s, e := j.State(ctx)
				if e != nil {
					t.Fatal(e)
				}
				if s == state {
					return
				}
			}
			select {
			case <-ctx.Done():
				t.Fatal("Queue state timeout")
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	const pausedID = "11111111111111111111111111111111"
	const failedID = "22222222222222222222222222222222"
	var scans, parents, failures atomic.Int64
	var repaired atomic.Bool
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	workerCtx, stopWorker := context.WithCancel(ctx)
	defer stopWorker()
	finished := make(chan error, 1)
	go func() {
		finished <- q.Run(workerCtx, func(ctx context.Context, phase string, b ContentIndexBatch, checkpoint func(any) error) (any, error) {
			if phase != "scan" {
				parents.Add(1)
				return true, nil
			}
			if b.After == "fail" {
				failures.Add(1)
				if !repaired.Load() {
					return nil, errors.New("Synthetic inventory failure")
				}
				return true, nil
			}
			scans.Add(1)
			entered <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if err := checkpoint(struct{ Scanned int }{1}); err != nil {
				return nil, err
			}
			return true, nil
		})
	}()
	if _, err = q.Add(ctx, pausedID, []ContentIndexBatch{{After: "a", Through: "b"}}, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("Worker did not enter sample")
	}
	if err = q.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	close(release)
	time.Sleep(100 * time.Millisecond)
	if parents.Load() != 0 {
		t.Fatal("Paused batch allowed dependencies to run")
	}
	if err = q.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	waitState(pausedID, bullmq.StateCompleted)
	if scans.Load() != 1 || parents.Load() != 2 {
		t.Fatal("Sample dependency order differs")
	}
	if _, err = q.Add(ctx, failedID, []ContentIndexBatch{{After: "fail", Through: "z"}}, false); err != nil {
		t.Fatal(err)
	}
	waitState(failedID+"-0", bullmq.StateFailed)
	if failures.Load() != 3 || parents.Load() != 2 {
		t.Fatal("Failure retries or parent blocking differs")
	}
	j, err := q.q.Job(ctx, failedID)
	if err != nil {
		t.Fatal(err)
	}
	state, err := j.State(ctx)
	if err != nil || state != bullmq.StateWaitingChildren {
		t.Fatal("Failed child did not retain blocked parent")
	}
	repaired.Store(true)
	if err = q.Retry(ctx, failedID+"-0"); err != nil {
		t.Fatal(err)
	}
	waitState(failedID, bullmq.StateCompleted)
	if failures.Load() != 4 || parents.Load() != 4 {
		t.Fatal("Manual retry lost original dependency")
	}
	if err = q.Retry(ctx, failedID); err == nil {
		t.Fatal("Completed root was incorrectly retried")
	}
	stopWorker()
	select {
	case <-finished:
	case <-ctx.Done():
		t.Fatal("Worker shutdown timeout")
	}
}

// TestExplicitInventoryRetryOwnedRedis 验证人工重试能恢复耗尽预算的原节点，自动重试仍有上限。
func TestExplicitInventoryRetryOwnedRedis(t *testing.T) {
	addr := os.Getenv("UNIMICH_CONTENT_QUEUE_TEST_ADDR")
	if addr == "" {
		t.Skip("Owned Redis harness required")
	}
	if addr != "127.0.0.1:6379" {
		t.Fatal("Owned loopback Redis required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	t.Setenv("IMMICH_FORK_CONTENT_INVENTORY_ORDERED", "true")
	q, err := NewContentIndexQueue(addr, "", "", 14)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	job, err := q.q.Add(ctx, "scan", ContentIndexBatch{}, &bullmq.JobOptions{JobID: "explicit-retry-owned", Attempts: bullmq.Int64(1)})
	if err != nil {
		t.Fatal(err)
	}
	workerCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- q.RunWithConcurrency(workerCtx, 1, func(context.Context, string, ContentIndexBatch, func(any) error) (any, error) {
			return nil, errors.New("Synthetic stopped run")
		})
	}()
	for {
		state, err := job.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if state == bullmq.StateFailed {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("Owned failure not reached")
		case <-time.After(10 * time.Millisecond):
		}
	}
	stop()
	<-done
	// 本测试Redis完全独占；把原节点置为已耗尽启动预算，模拟多次中断后的现场。
	if err = q.control.HSet(ctx, "immich_bull:fork-content-inventory-v2:"+job.ID, "ats", 10, "atm", 3).Err(); err != nil {
		t.Fatal(err)
	}
	if err = q.Retry(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	current, err := q.q.Job(ctx, job.ID)
	if err != nil || current == nil || current.AttemptsStarted != 0 || current.AttemptsMade != 0 {
		t.Fatal("Explicit retry did not reset bounded budget", err)
	}
	workerCtx, stop = context.WithCancel(ctx)
	defer stop()
	var runs atomic.Int32
	go func() {
		done <- q.RunWithConcurrency(workerCtx, 1, func(context.Context, string, ContentIndexBatch, func(any) error) (any, error) {
			runs.Add(1)
			return true, nil
		})
	}()
	for {
		state, err := job.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if state == bullmq.StateCompleted {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("Owned retry could not complete")
		case <-time.After(10 * time.Millisecond):
		}
	}
	stop()
	<-done
	if runs.Load() != 1 {
		t.Fatal("Explicit retry duplicated work")
	}
}
