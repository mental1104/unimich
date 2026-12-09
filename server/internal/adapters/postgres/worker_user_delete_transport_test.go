package postgres

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
)

// TestWorkerUserDeletionRealTransport 的 t 装配真实配置、SQL、合成目录及 Redis 广播，交独立 Node 核验。
// 仅允许本轮专属库/固定合成根，不启动生产混合队列消费者，不接收宿主媒体挂载。
func TestWorkerUserDeletionRealTransport(t *testing.T) {
	dsn, path := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"), os.Getenv("UNIMICH_WORKER_USER_DELETE_REFERENCE")
	if dsn == "" || path == "" || os.Getenv("UNIMICH_WORKER_USER_DELETION_TRANSPORT") != "isolated" {
		t.Skip("Run isolated real user deletion transport")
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
		Kind, Root, Target, Other, Now string
		Cases                          []struct {
			Name  string
			Data  json.RawMessage
			Steps []struct{ Files []any }
		}
	}
	if err := json.Unmarshal(raw, &reference); err != nil {
		t.Fatal(err)
	}
	if reference.Kind != "original_worker_user_delete" || reference.Root != "/tmp/unimich-user-delete-media" {
		t.Fatal("Invalid user deletion reference")
	}
	index := -1
	for i, fixture := range reference.Cases {
		if fixture.Name == "normal" {
			index = i
		}
	}
	if index < 0 {
		t.Fatal("Normal reference missing")
	}
	fixture := reference.Cases[index]
	now, err := time.Parse(time.RFC3339Nano, reference.Now)
	if err != nil {
		t.Fatal(err)
	}
	if err := seedUserDeletionFiles(reference.Root, reference.Target, reference.Other, "normal", nil); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(reference.Root)
	control := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", ContextTimeoutEnabled: true})
	defer control.Close()
	for {
		ready, err := control.Get(ctx, "unimich-user-deletion-transport-ready").Result()
		if err == nil && ready == "1" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("Independent subscriber not ready")
		case <-time.After(25 * time.Millisecond):
		}
	}
	store := NewIdentityStore(pool)
	policy, err := application.NewServerInfo(store, nil, nil, application.ServerEnvironment{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	files, err := storage.NewWorkerUserDirectories(reference.Root)
	if err != nil {
		t.Fatal(err)
	}
	bus, err := events.NewConfigBus("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	service := application.NewWorkerUserDeletion(policy, store, files, bus, func() time.Time { return now })
	if outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "UserDelete", Data: fixture.Data}); err != nil || outcome != "" {
		t.Fatalf("User deletion failed: %q %v", outcome, err)
	}
	actual, err := snapshotUserDeletionFiles(reference.Root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual, fixture.Steps[0].Files) {
		t.Fatal("Physical file state mismatch")
	}
	if err := control.Set(ctx, "unimich-user-deletion-transport-done", "1", 0).Err(); err != nil {
		t.Fatal(err)
	}
}
