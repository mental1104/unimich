package postgres

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/adapters/versioncheck"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
)

// TestWorkerVersionCheckRealTransport 的 t 装配真实配置、SQL、HTTP、固定规则和 Redis，交独立 Node 核验。
// 只允许本轮专属 loopback 库及 Node 已确认的私有发布地址，不访问真实发布服务或升级软件。
func TestWorkerVersionCheckRealTransport(t *testing.T) {
	dsn, path := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"), os.Getenv("UNIMICH_WORKER_VERSION_CHECK_REFERENCE")
	if dsn == "" || path == "" || os.Getenv("UNIMICH_WORKER_VERSION_TRANSPORT") != "isolated" {
		t.Skip("Run isolated real version transport harness")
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
	var reference struct{ Kind, Now string }
	if err := json.Unmarshal(raw, &reference); err != nil || reference.Kind != "original_worker_version_check" {
		t.Fatal("Invalid version reference")
	}
	now, err := time.Parse(time.RFC3339Nano, reference.Now)
	if err != nil {
		t.Fatal(err)
	}
	control := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", ContextTimeoutEnabled: true})
	defer control.Close()
	var ready struct{ Endpoint string }
	for {
		raw, err := control.Get(ctx, "unimich-version-transport-ready").Result()
		if err == nil && json.Unmarshal([]byte(raw), &ready) == nil && ready.Endpoint != "" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("Independent Node subscriber not ready")
		case <-time.After(25 * time.Millisecond):
		}
	}
	endpoint, err := url.Parse(ready.Endpoint)
	if err != nil || endpoint.Scheme != "http" || endpoint.Hostname() != "127.0.0.1" {
		t.Fatal("Isolated release endpoint required")
	}
	store := NewIdentityStore(pool)
	info, err := application.NewServerInfo(store, nil, nil, application.ServerEnvironment{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := versioncheck.NewRules()
	if err != nil {
		t.Fatal(err)
	}
	bus, err := events.NewConfigBus("127.0.0.1:6379", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	service := application.NewWorkerVersionCheck("production", info, store, versioncheck.NewSource(nil, ready.Endpoint), rules, bus, func() time.Time { return now })
	if outcome, err := service.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "backgroundTask", Name: "VersionCheck"}); err != nil || outcome != domain.WorkerJobSuccess {
		t.Fatalf("Real version check failed: %q %v", outcome, err)
	}
	if err := control.Set(ctx, "unimich-version-transport-done", "1", 0).Err(); err != nil {
		t.Fatal(err)
	}
}
