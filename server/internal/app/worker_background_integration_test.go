package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/observability"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
)

// backgroundRootDescriptors 读取当前进程指向 root 的目录句柄数；只观察本轮合成根，不遍历生产文件。
func backgroundRootDescriptors(t *testing.T, root string) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range entries {
		target, _ := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
		if target == root {
			count++
		}
	}
	return count
}

// TestWorkerBackgroundRealComposition 的 t 使用真实组合根执行 17 种任务及全部下游任务。
// Node 独立订阅/入队并最终核验数据库/文件/队列，本测试不使用业务替身、不接生产配置或媒体。
func TestWorkerBackgroundRealComposition(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_BACKGROUND_COMPOSITION_TEST") != "isolated" {
		t.Skip("Run isolated real background composition harness")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	cfg.MaxConns = 4
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer client.Close()
	for {
		ready, err := client.Get(ctx, "unimich-background-composition-ready").Result()
		if err == nil && ready == "1" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("Independent Node fixture did not become ready")
		case <-time.After(25 * time.Millisecond):
		}
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	bus, err := events.NewConfigBus("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	root := "/tmp/unimich-background-composition/media"
	if backgroundRootDescriptors(t, root) != 0 {
		t.Fatal("Unexpected pre-existing media root descriptor")
	}
	metrics := observability.NewWorkerMetrics(true)
	fixed := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	worker, err := newBackgroundWorker(config.Config{Environment: "production", MediaLocation: root, RedisAddress: "127.0.0.1:6379", MachineLearningEnabled: false, MachineLearningURL: "http://127.0.0.1:3003"}, pool, bus, metrics, func() time.Time { return fixed })
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	if backgroundRootDescriptors(t, root) != 1 {
		t.Fatal("Worker did not open the expected single media root")
	}
	versionStartup := os.Getenv("UNIMICH_WORKER_BACKGROUND_VERSION_STARTUP_TEST") == "isolated"
	expectedTotal := 24
	if versionStartup {
		expectedTotal = 25
		if err := worker.StartVersion(ctx); err != nil {
			t.Fatal(err)
		}
		if err := worker.StartVersion(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var mutex sync.Mutex
	seen := map[string]int{}
	total := 0
	// 观察器只计数，所有负载均原样进入真实路由、生命周期及全部真实业务适配器。
	process := func(ctx context.Context, job ports.QueuedJob) error {
		err := worker.tasks.Run(ctx, job)
		mutex.Lock()
		seen[job.Name]++
		total++
		mutex.Unlock()
		return err
	}
	consumer, err := jobqueue.NewConsumer(jobqueue.ConsumerOptions{Address: "127.0.0.1:6379", Queue: "backgroundTask", ShutdownGrace: time.Second}, process)
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Close()
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- consumer.Run(runCtx) }()
	for {
		mutex.Lock()
		finished := total == expectedTotal
		mutex.Unlock()
		waiting, err := client.LLen(ctx, "immich_bull:backgroundTask:wait").Result()
		if err != nil {
			t.Fatal(err)
		}
		active, err := client.LLen(ctx, "immich_bull:backgroundTask:active").Result()
		if err != nil {
			t.Fatal(err)
		}
		completed, err := client.ZCard(ctx, "immich_bull:backgroundTask:completed").Result()
		if err != nil {
			t.Fatal(err)
		}
		if finished && waiting == 0 && active == 0 && completed == 17 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("Consumer stopped early: %v", err)
		case <-ctx.Done():
			mutex.Lock()
			t.Errorf("Composition incomplete: total=%d tasks=%v", total, seen)
			mutex.Unlock()
			t.FailNow()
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
		t.Fatal("Real background consumer did not drain")
	}
	mutex.Lock()
	counts := make(map[string]int, len(seen))
	for name, count := range seen {
		counts[name] = count
	}
	mutex.Unlock()
	if len(counts) != 17 || counts["AssetDelete"] != 3 || counts["FileDelete"] != 4 || counts["UserDelete"] != 3 {
		t.Fatalf("Unexpected task chain: %v", counts)
	}
	wantMemory := 1
	if versionStartup {
		wantMemory = 2
	}
	if counts["MemoryGenerate"] != wantMemory {
		t.Fatalf("Unexpected upgrade memory tasks: %v", counts)
	}
	response := httptest.NewRecorder()
	metrics.ServeHTTP(response, httptest.NewRequest("GET", "/metrics", nil))
	body := response.Body.String()
	if strings.Contains(body, "_failed_total{") || !strings.Contains(body, "immich_queues_background_task_active{otel_scope_name=\"nestjs-otel\"} 0") || !strings.Contains(body, "immich_jobs_version_check_skipped_total{otel_scope_name=\"nestjs-otel\"} 1") {
		t.Fatalf("Real handlers reported errors or failed to drain: %s", body)
	}
	if err := worker.Close(); err != nil {
		t.Fatal(err)
	}
	if err := worker.Close(); err != nil {
		t.Fatal(err)
	}
	if backgroundRootDescriptors(t, root) != 0 {
		t.Fatal("Worker leaked media directory descriptor")
	}
	if pool.Stat().AcquiredConns() != 0 {
		t.Fatal("Worker leaked version leadership connection")
	}
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("Worker closed borrowed pool: %v", err)
	}
	if err := bus.LibraryChanged(ctx, "LibraryUpdate"); err != nil {
		t.Fatalf("Worker closed borrowed event bus: %v", err)
	}
	receipt, err := json.Marshal(map[string]any{"kind": "worker_background_real_composition", "taskCounts": counts, "initialTasks": 17, "totalTasks": expectedTotal, "versionStartup": versionStartup, "businessStubs": false, "failedMetrics": false, "rootDescriptorsAfterClose": 0, "borrowedResourcesAlive": true, "fullQueueAcceptance": false})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("/tmp/worker-background-composition-native.json", receipt, 0600); err != nil {
		t.Fatal(err)
	}
	if err := client.Set(ctx, "unimich-background-composition-finished", "1", 0).Err(); err != nil {
		t.Fatal(err)
	}
}
