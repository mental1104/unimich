package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/machinelearning"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/observability"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestWorkerOCRRealComposition 在 t 的专属数据库中执行真实重复检测、阶段账本、重试和公共事件。
// Node 预置任务并在本测试退出后独立核验实际队列/数据库，不使用业务替身。
func TestWorkerOCRRealComposition(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_OCR_COMPOSITION_TEST") != "isolated" {
		t.Skip("Run isolated ocr composition harness")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	cfg.MaxConns = 4
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	metrics := observability.NewWorkerMetrics(true)
	info, err := application.NewServerInfo(postgres.NewIdentityStore(pool), nil, nil, application.ServerEnvironment{MachineLearningEnabled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	model := machinelearning.NewTextEncoder(ctx, nil)
	defer model.Close()
	if err := model.Configure(domain.MachineLearningEndpoints{Enabled: true, URLs: []string{os.Getenv("UNIMICH_WORKER_OCR_MODEL_URL")}}); err != nil {
		t.Fatal(err)
	}
	worker, err := newOCRWorker(config.Config{RedisAddress: "127.0.0.1:6379"}, pool, info, model, metrics, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer client.Close()
	var mutex sync.Mutex
	seen := map[string]int{}
	total := 0
	consumer, err := jobqueue.NewConsumer(jobqueue.ConsumerOptions{Address: "127.0.0.1:6379", Queue: "ocr", Concurrency: 1, ShutdownGrace: time.Second}, func(ctx context.Context, job ports.QueuedJob) error {
		err := worker.tasks.Run(ctx, job)
		mutex.Lock()
		seen[job.Name]++
		total++
		mutex.Unlock()
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	drained := false
	go func() { done <- consumer.Run(runCtx) }()
	defer func() {
		stop()
		if !drained {
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Error("OCR consumer did not drain")
			}
		}
		_ = consumer.Close()
	}()
	for {
		mutex.Lock()
		finished := total == 6
		mutex.Unlock()
		waiting, err := client.LLen(ctx, "immich_bull:ocr:wait").Result()
		if err != nil {
			t.Fatal(err)
		}
		active, err := client.LLen(ctx, "immich_bull:ocr:active").Result()
		if err != nil {
			t.Fatal(err)
		}
		delayed, err := client.ZCard(ctx, "immich_bull:ocr:delayed").Result()
		if err != nil {
			t.Fatal(err)
		}
		complete, err := client.ZCard(ctx, "immich_bull:ocr:completed").Result()
		if err != nil {
			t.Fatal(err)
		}
		failed, err := client.ZCard(ctx, "immich_bull:ocr:failed").Result()
		if err != nil {
			t.Fatal(err)
		}
		if finished && waiting+active+delayed == 0 && complete == 2 && failed == 1 {
			break
		}
		select {
		case <-ctx.Done():
			mutex.Lock()
			t.Errorf("OCR composition incomplete: %d %v", total, seen)
			mutex.Unlock()
			t.FailNow()
		case <-time.After(10 * time.Millisecond):
		}
	}
	stop()
	select {
	case err := <-done:
		drained = true
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := consumer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := worker.Close(); err != nil {
		t.Fatal(err)
	}
	if err := worker.Close(); err != nil {
		t.Fatal(err)
	}
	if err := model.Configure(domain.MachineLearningEndpoints{Enabled: false}); err != nil {
		t.Fatal("Borrowed model was closed", err)
	}
	if pool.Stat().AcquiredConns() != 0 {
		t.Fatal("Worker leaked a database connection")
	}
	if err := pool.Ping(ctx); err != nil {
		t.Fatal("Borrowed pool was closed", err)
	}
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatal("Independent Redis client was closed", err)
	}
	response := httptest.NewRecorder()
	metrics.ServeHTTP(response, httptest.NewRequest("GET", "/metrics", nil))
	body := response.Body.String()
	for _, value := range []string{"immich_queues_ocr_active 0", "immich_jobs_ocr_queue_all_success_total 1", "immich_jobs_ocr_success_total 3", "immich_jobs_ocr_failed_total 2"} {
		line := strings.Replace(value, " ", `{otel_scope_name="nestjs-otel"} `, 1)
		if !strings.Contains(body, line+"\n") {
			t.Fatalf("Missing real metric: %s; actual: %s", value, body)
		}
	}
	mutex.Lock()
	counts := map[string]int{}
	for key, value := range seen {
		counts[key] = value
	}
	mutex.Unlock()
	if counts["OcrQueueAll"] != 1 || counts["Ocr"] != 5 {
		t.Fatalf("Unexpected actual chain: %v", counts)
	}
	if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"kind": "worker_ocr_real_composition", "initialTasks": 3, "totalExecutions": 6, "tasks": counts, "actualSQLFailureRetried": true, "failedOutcomeAttempts": 1, "metrics": true, "borrowedResourcesAlive": true, "businessStubs": false}); err != nil {
		t.Fatal(err)
	}
}
