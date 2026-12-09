package postgres

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestWorkerVersionLeadershipLifecycle 的 t 用真实连接验证 800 的独占、释放转移及连接终止后的资源回收。
// 只终止本测试通过专属池明确持有的后端，禁止接收生产连接或任意 PID。
func TestWorkerVersionLeadershipLifecycle(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_VERSION_BOOTSTRAP_TEST") != "isolated" {
		t.Skip("Run isolated version leadership harness")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	cfg.MaxConns = 4
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	control, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close(ctx)
	first, second := NewWorkerVersionStore(pool), NewWorkerVersionStore(pool)
	defer first.Close()
	defer second.Close()
	if ok, err := first.TryWorkerVersionLeadership(ctx); err != nil || !ok {
		t.Fatalf("First role did not acquire leadership: %v %v", ok, err)
	}
	if ok, err := second.TryWorkerVersionLeadership(ctx); err != nil || ok {
		t.Fatalf("Leadership was duplicated: %v %v", ok, err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if ok, err := second.TryWorkerVersionLeadership(ctx); err != nil || !ok {
		t.Fatalf("Leadership did not transfer: %v %v", ok, err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	terminated := NewWorkerVersionStore(pool)
	defer terminated.Close()
	if ok, err := terminated.TryWorkerVersionLeadership(ctx); err != nil || !ok {
		t.Fatal("Termination fixture did not acquire leadership")
	}
	pid := terminated.leader.Conn().PgConn().PID()
	if _, err := control.Exec(ctx, "SELECT pg_terminate_backend($1)", pid); err != nil {
		t.Fatal(err)
	}
	if err := terminated.Close(); err == nil {
		t.Fatal("Lost leadership connection was treated as clean release")
	}
	replacement := NewWorkerVersionStore(pool)
	defer replacement.Close()
	if ok, err := replacement.TryWorkerVersionLeadership(ctx); err != nil || !ok {
		t.Fatalf("Dead leadership was not released: %v %v", ok, err)
	}
	if err := replacement.Close(); err != nil {
		t.Fatal(err)
	}
	if pool.Stat().AcquiredConns() != 0 {
		t.Fatal("Leadership cleanup leaked connection")
	}
	if _, err := first.TryWorkerVersionLeadership(ctx); err == nil {
		t.Fatal("Closed leadership store restarted")
	}
}
