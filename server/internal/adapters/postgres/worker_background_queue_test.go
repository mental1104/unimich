package postgres

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/observability"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
)

// backgroundQueueBoundary 是真实传输测试的业务边界，只返回四个明确结果，不执行照片/用户数据操作。
type backgroundQueueBoundary struct{}

// HandleWorkerJob 在 ctx 下返回明确 fixture 结果；任意额外任务调用失败，不以通用成功掩盖错误路由。
func (backgroundQueueBoundary) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	switch job.Name {
	case "TagCleanup":
		return domain.WorkerJobSuccess, nil
	case "VersionCheck":
		return domain.WorkerJobFailed, nil
	case "MemoryGenerate":
		return "", nil
	case "SessionCleanup":
		return "", errors.New("background fixture handler failure")
	}
	return "", errors.New("unexpected background transport fixture job")
}

// TestWorkerBackgroundQueueBoundary 的 t 验证冻结 Node 入队→真实 Go 消费/执行器→Redis 终态。
// 业务端口是明确 fixture；本测试只证明生命周期/未知任务防丢边界，不能宣称真实 17 项完整队列通过。
func TestWorkerBackgroundQueueBoundary(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_BACKGROUND_QUEUE_TEST") != "isolated" {
		t.Skip("Run isolated background queue harness")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	boundary := backgroundQueueBoundary{}
	handlers := application.BackgroundWorkerHandlers{Maintenance: boundary, PersonCleanup: boundary, AuditCleanup: boundary, Trash: boundary, AssetDelete: boundary, FileDelete: boundary, UserDeleteCheck: boundary, UserDelete: boundary, HLSCleanup: boundary, MemoryGenerate: boundary, VersionCheck: boundary}
	runner, err := application.NewWorkerBackgroundTasks(handlers, observability.NewWorkerMetrics(true), NewWorkerJobAdmins(pool))
	if err != nil {
		t.Fatal(err)
	}
	consumer, err := jobqueue.NewConsumer(jobqueue.ConsumerOptions{Address: "127.0.0.1:6379", Queue: "backgroundTask", ShutdownGrace: time.Second}, runner.Run)
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Close()
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer client.Close()
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- consumer.Run(runCtx) }()
	// 观察真实完成/失败集合后才停止消费者，避免把处理回调结束误当作 Redis 状态提交。
	for {
		completed, err := client.ZCard(ctx, "immich_bull:backgroundTask:completed").Result()
		if err != nil {
			t.Fatal(err)
		}
		failed, err := client.ZCard(ctx, "immich_bull:backgroundTask:failed").Result()
		if err != nil {
			t.Fatal(err)
		}
		if completed == 4 && failed == 2 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("Consumer stopped early: %v", err)
		case <-ctx.Done():
			t.Fatal("Background queue did not reach expected terminal states")
		case <-time.After(20 * time.Millisecond):
		}
	}
	stop()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Consumer did not drain")
	}
}
