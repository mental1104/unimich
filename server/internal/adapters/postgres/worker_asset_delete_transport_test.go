package postgres

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	"os"
	"strings"
	"testing"
	"time"
)

// TestWorkerAssetDeletionRealTransport 装配真实查询/删除/用量/历史、BullMQ 生产者和 Redis 通知，交独立 Node 核验。
// 仅允许显式专属库与隔离标志；不启动 FileDelete/AssetDelete 消费者或接触媒体文件。
func TestWorkerAssetDeletionRealTransport(t *testing.T) {
	dsn, path := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"), os.Getenv("UNIMICH_WORKER_ASSET_DELETE_REFERENCE")
	if dsn == "" || path == "" || os.Getenv("UNIMICH_WORKER_DELETION_TRANSPORT") != "isolated" {
		t.Skip("Run isolated real deletion transport harness")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Kind, Now string
		Cases     []struct {
			Name string
			Data json.RawMessage
		}
	}
	if err = json.Unmarshal(raw, &reference); err != nil || reference.Kind != "original_worker_asset_delete" {
		t.Fatal("Invalid deletion reference")
	}
	var payload json.RawMessage
	for _, fixture := range reference.Cases {
		if fixture.Name == "motion" {
			payload = fixture.Data
		}
	}
	if len(payload) == 0 {
		t.Fatal("Motion reference missing")
	}
	now, err := time.Parse(time.RFC3339Nano, reference.Now)
	if err != nil {
		t.Fatal(err)
	}
	control := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", ContextTimeoutEnabled: true})
	defer control.Close()
	for {
		ready, err := control.Get(ctx, "unimich-deletion-transport-ready").Result()
		if err == nil && ready == "1" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("Independent Node subscriber not ready")
		case <-time.After(25 * time.Millisecond):
		}
	}
	jobs, err := jobqueue.NewBackground("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer jobs.Close()
	notifications, err := events.NewConfigBus("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer notifications.Close()
	service := application.NewWorkerAssetDeletion(NewIdentityStore(pool), jobs, notifications, func() time.Time { return now })
	outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Name: "AssetDelete", Queue: "backgroundTask", Data: payload})
	if err != nil || outcome != domain.WorkerJobSuccess {
		t.Fatalf("Real deletion failed: %q %v", outcome, err)
	}
	if err := control.Set(ctx, "unimich-deletion-transport-done", "1", 0).Err(); err != nil {
		t.Fatal(err)
	}
}
