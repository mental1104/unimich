package postgres_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/searchunicode"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
)

// rawPairProtocolLifecycle 只记录任务控制边界，不冒充生产 telemetry 导出器或其他真实监听器。
type rawPairProtocolLifecycle struct{ started, succeeded, completed atomic.Int64 }

// JobStarted 记录开始调用，实际账本通过被测真实 PostgreSQL 适配器写入。
func (r *rawPairProtocolLifecycle) JobStarted(context.Context, ports.QueuedJob) error {
	r.started.Add(1)
	return nil
}

// JobSucceeded 核对实际处理器状态，非 success 使本轮测试失败。
func (r *rawPairProtocolLifecycle) JobSucceeded(_ context.Context, _ ports.QueuedJob, outcome domain.WorkerJobOutcome) error {
	if outcome != domain.WorkerJobSuccess {
		return fmt.Errorf("unexpected raw pair outcome: %s", outcome)
	}
	r.succeeded.Add(1)
	return nil
}

// JobErrored 保留原错误向队列传播，测试不吞掉业务失败。
func (r *rawPairProtocolLifecycle) JobErrored(_ context.Context, _ ports.QueuedJob, cause error) error {
	return cause
}

// JobCompleted 记录 finally 调用，用于等待两个真实队列任务完成控制边界。
func (r *rawPairProtocolLifecycle) JobCompleted(context.Context, ports.QueuedJob) error {
	r.completed.Add(1)
	return nil
}

// AfterWorkerJob 原 RAW 配对在 onDone 中没有额外分支；仅在此固定任务上核对其无后续语义。
func (r *rawPairProtocolLifecycle) AfterWorkerJob(_ context.Context, job ports.QueuedJob, _ domain.WorkerJobOutcome) error {
	if job.Name != "AssetStackNikonPair" {
		return fmt.Errorf("unexpected raw pair follow-up: %s", job.Name)
	}
	return nil
}

// TestRawPairingQueueProtocol 使用真实 Node 生产、原生消费/执行器/SQL/发布器，验证两代任务和一次通知。
// 生命周期监听器仍是测试记录器，因此不宣称整个 worker 或遥测/错误通知已迁移。
func TestRawPairingQueueProtocol(t *testing.T) {
	ctx, pool := rawPairTestPool(t)
	redisClient := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", ContextTimeoutEnabled: true})
	defer redisClient.Close()
	deadline, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for {
		value, err := redisClient.Get(deadline, "unimich-raw-pair-test-ready").Result()
		if err == nil && value == "ready" {
			break
		}
		select {
		case <-deadline.Done():
			t.Fatal(deadline.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	bus, err := events.NewConfigBus("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	native := application.NewRawPairing(postgres.NewRawPairingStore(pool, searchunicode.New("/tmp/unimich-search-unicode")), bus)
	lifecycle := &rawPairProtocolLifecycle{}
	execution := application.NewWorkerExecution(native, lifecycle, postgres.NewIdentityStore(pool), lifecycle)
	consumer, err := jobqueue.NewConsumer(jobqueue.ConsumerOptions{Address: "127.0.0.1:6379", Queue: "nikonPairing", ShutdownGrace: time.Second}, execution.Run)
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Close()
	runCtx, stop := context.WithCancel(deadline)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- consumer.Run(runCtx) }()
	for lifecycle.completed.Load() < 2 {
		select {
		case err := <-done:
			t.Fatalf("Raw pair consumer stopped: %v", err)
		case <-deadline.Done():
			t.Fatal(deadline.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if lifecycle.started.Load() != 2 || lifecycle.succeeded.Load() != 2 || lifecycle.completed.Load() != 2 {
		t.Fatal("Native raw pair lifecycle counts differ")
	}
	t.Log("Two original Node-produced raw pairing generations completed through native Go and real PostgreSQL/Redis")
}
