package postgres

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestWorkerFacialRecognitionLockLifecycle 的 t 验证真实 900 等待取消、两连接池本地串行及后端断开后的连接回收。
// 仅操作专属 loopback 测试库的锁/连接，不运行迁移、媒体删除或生产进程操作。
func TestWorkerFacialRecognitionLockLifecycle(t *testing.T) {
	dsn := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL")
	if dsn == "" || os.Getenv("UNIMICH_WORKER_FACIAL_RECOGNITION_TEST") != "isolated" {
		t.Skip("Run isolated facial recognition lock lifecycle harness")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated loopback database required")
	}
	cfg.MaxConns = 2
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	control, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close(ctx)
	store := recognitionLockTestStore(t, pool)
	t.Run("external-wait-cancel", func(t *testing.T) {
		if _, err := control.Exec(ctx, "SELECT pg_advisory_lock(900)"); err != nil {
			t.Fatal(err)
		}
		defer control.Exec(ctx, "SELECT pg_advisory_unlock(900)")
		waitCtx, stop := context.WithCancel(ctx)
		defer stop()
		var called atomic.Bool
		done := make(chan error, 1)
		go func() {
			done <- store.WithWorkerFacialRecognitionLock(waitCtx, func() error { called.Store(true); return nil })
		}()
		deadline := time.Now().Add(2 * time.Second)
		for {
			var count int
			if err := control.QueryRow(ctx, "SELECT count(*) FROM pg_locks WHERE locktype='advisory' AND objid=900 AND NOT granted").Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count == 1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("Actual advisory lock wait not observed")
			}
			time.Sleep(10 * time.Millisecond)
		}
		stop()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Lock wait lost cancellation: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Lock wait did not cancel")
		}
		if called.Load() || pool.Stat().AcquiredConns() != 0 {
			t.Fatal("Cancelled wait ran callback or leaked connection")
		}
	})
	t.Run("local-serialization-two-connections", func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		defer once.Do(func() { close(release) })
		done := make(chan error, 2)
		var callbacks atomic.Int32
		go func() {
			done <- store.WithWorkerFacialRecognitionLock(ctx, func() error {
				callbacks.Add(1)
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
				var value int
				return pool.QueryRow(ctx, "SELECT 1").Scan(&value)
			})
		}()
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("First lock callback not entered")
		}
		go func() {
			done <- store.WithWorkerFacialRecognitionLock(ctx, func() error { callbacks.Add(1); var value int; return pool.QueryRow(ctx, "SELECT 1").Scan(&value) })
		}()
		// 让第二调用进入等待；第一个仍需空闲 SQL 连接执行查询，本地门不能被 PG 会话锁等待替代。
		select {
		case err := <-done:
			t.Fatalf("Callback finished before release: %v", err)
		case <-time.After(25 * time.Millisecond):
		}
		if callbacks.Load() != 1 || pool.Stat().AcquiredConns() != 1 {
			t.Fatal("Local waiter consumed database connection")
		}
		once.Do(func() { close(release) })
		for i := 0; i < 2; i++ {
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("Two-connection cleanup deadlocked")
			}
		}
		if callbacks.Load() != 2 || pool.Stat().AcquiredConns() != 0 {
			t.Fatal("Serialized callbacks or cleanup mismatch")
		}
	})
	t.Run("terminated-lock-connection", func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		defer once.Do(func() { close(release) })
		done := make(chan error, 1)
		go func() {
			done <- store.WithWorkerFacialRecognitionLock(ctx, func() error {
				close(entered)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
		}()
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("Lock callback not entered")
		}
		var pid int
		if err := control.QueryRow(ctx, "SELECT pid FROM pg_locks WHERE locktype='advisory' AND objid=900 AND granted AND pid<>pg_backend_pid()").Scan(&pid); err != nil {
			t.Fatal(err)
		}
		var terminated bool
		if err := control.QueryRow(ctx, "SELECT pg_terminate_backend($1)", pid).Scan(&terminated); err != nil || !terminated {
			t.Fatalf("Owned lock connection not terminated: %v", err)
		}
		once.Do(func() { close(release) })
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("Disconnected unlock reported success")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Disconnected cleanup did not finish")
		}
		if pool.Stat().AcquiredConns() != 0 {
			t.Fatal("Disconnected lock connection leaked")
		}
		if err := store.WithWorkerFacialRecognitionLock(ctx, func() error { return nil }); err != nil {
			t.Fatalf("Next lock attempt did not recover: %v", err)
		}
	})
	var available bool
	if err := control.QueryRow(ctx, "SELECT pg_try_advisory_lock(900)").Scan(&available); err != nil || !available {
		t.Fatalf("900 lock leaked: %v", err)
	}
	_, _ = control.Exec(ctx, "SELECT pg_advisory_unlock(900)")
}

// recognitionLockTestStore 为 t 的专属 pool 构造当前 probes=1 的真实人脸识别锁实例。
func recognitionLockTestStore(t *testing.T, pool *pgxpool.Pool) *WorkerFacialRecognitionStore {
	t.Helper()
	store, err := NewWorkerFacialRecognitionStore(pool, "vchord", func() int { return 1 })
	if err != nil {
		t.Fatal(err)
	}
	return store
}
