package jobqueue_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
)

// TestConsumerSessionCleanupProtocol 消费 Node BullMQ 6.4 预先创建的任务，核验 Go 消费、重试和实际 SQL。
// 仅接受显式专属测试库及容器内 loopback；Node 在测试后独立读取完成/失败记录，验证协议结果。
func TestConsumerSessionCleanupProtocol(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_PROTOCOL_TEST") != "isolated" {
		t.Skip("Run isolated worker protocol harness")
	}
	dsn := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL")
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback test database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	// 专属空数据库，建表发生在迁移夹具内部；成功与失败都不触及生产连接或文件。
	_, err = pool.Exec(ctx, `CREATE TABLE public.session(id integer PRIMARY KEY,"updatedAt" timestamptz NOT NULL,"expiresAt" timestamptz);
 INSERT INTO public.session VALUES(1,'1970-01-01',NULL),(2,now()+interval '1 day',NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", ContextTimeoutEnabled: true})
	defer client.Close()
	queue, err := bullmq.NewQueue("backgroundTask", &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	before, err := client.HGetAll(ctx, "immich_bull:backgroundTask:meta").Result()
	if err != nil {
		t.Fatal(err)
	}
	if before["version"] == "" {
		t.Fatal("Node queue metadata version missing")
	}
	var mu sync.Mutex
	attempts := map[string]int64{}
	sequence := []string{}
	deleted := int64(0)
	cleanup := application.NewSessionCleanup(postgres.NewIdentityStore(pool))
	consumer, err := jobqueue.NewConsumer(jobqueue.ConsumerOptions{Address: "127.0.0.1:6379", Queue: "backgroundTask", ShutdownGrace: 2 * time.Second}, func(ctx context.Context, job ports.QueuedJob) error {
		if job.Name != "SessionCleanup" {
			return errors.New("unexpected fixture job")
		}
		mu.Lock()
		attempts[job.ID]++
		sequence = append(sequence, job.ID)
		mu.Unlock()
		if job.ID == "protocol-retry" && job.Attempt == 1 {
			return errors.New("injected transient storage failure")
		}
		if job.ID == "protocol-failed" {
			return errors.New("injected persistent storage failure")
		}
		count, err := cleanup.Run(ctx, time.Now())
		mu.Lock()
		deleted += count
		mu.Unlock()
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Close()
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- consumer.Run(runCtx) }()
	// 队列由独立 Node 生产者全局暂停；暂停期间处理器必须保持零执行。
	select {
	case err := <-done:
		t.Fatalf("Consumer stopped unexpectedly: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	mu.Lock()
	started := len(attempts)
	mu.Unlock()
	if started != 0 {
		t.Fatal("Paused queue was consumed")
	}
	if err := queue.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	// 仅轮询本轮专属队列的终态；硬超时保护真实失败，不能把未完成当成功。
	for {
		counts, err := queue.JobCounts(ctx, bullmq.StateCompleted, bullmq.StateFailed)
		if err != nil {
			t.Fatal(err)
		}
		if counts[bullmq.StateCompleted] == 5 && counts[bullmq.StateFailed] == 1 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("Consumer stopped early: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if attempts["protocol-once"] != 1 || attempts["protocol-retry"] != 2 || attempts["protocol-failed"] != 2 {
		t.Fatalf("Invalid attempt counts: %v", attempts)
	}
	if len(sequence) < 2 || sequence[0] != "protocol-high" || sequence[1] != "protocol-low" {
		t.Fatalf("Priority changed: %v", sequence)
	}
	if deleted != 1 {
		t.Fatalf("Invalid cleanup side effect: deleted=%d", deleted)
	}
	var remaining int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM public.session WHERE id=2`).Scan(&remaining); err != nil || remaining != 1 {
		t.Fatalf("Live session changed: %v", err)
	}
	after, err := client.HGetAll(ctx, "immich_bull:backgroundTask:meta").Result()
	if err != nil {
		t.Fatal(err)
	}
	if before["version"] != after["version"] {
		t.Fatalf("Queue metadata version overwritten: %q -> %q", before["version"], after["version"])
	}
	t.Logf("Node-to-Go tasks verified; attempts=%v deleted=%d", attempts, deleted)
}
