package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/go-api/internal/config"
)

// TestBackupUploadLockPoolIsolation 仅在显式命名的空测试库验证851锁等待不饿死业务池。
// 1/4连接覆盖最小配置及生产配置；持锁回调仍须能查询业务池，失败/取消后锁必须释放。
func TestBackupUploadLockPoolIsolation(t *testing.T) {
	dsn := os.Getenv("UNIMICH_BACKUP_LOCK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("owned lock test database not configured")
	}
	for _, size := range []int32{1, 4} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cfg, err := pgxpool.ParseConfig(dsn)
			if err != nil {
				t.Fatal(err)
			}
			cfg.MaxConns = size
			pool, err := pgxpool.NewWithConfig(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			var name string
			if err = pool.QueryRow(ctx, "SELECT current_database()").Scan(&name); err != nil || !strings.HasPrefix(name, "remmich_lock_test") {
				t.Fatal("owned test database required")
			}
			store, err := NewMediaStore(ctx, pool, config.IphoneBackup{})
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			defer once.Do(func() { close(release) })
			errorsOut := make(chan error, 5)
			go func() {
				errorsOut <- store.WithBackupUploadLock(ctx, func() error {
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
						return ctx.Err()
					}
					_, e := pool.Exec(ctx, "SELECT 1")
					return e
				})
			}()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			for range 4 {
				go func() {
					errorsOut <- store.WithBackupUploadLock(ctx, func() error { _, e := pool.Exec(ctx, "SELECT 1"); return e })
				}()
			}
			// 等待者必须进入独立锁池排队；主池仍可立即响应图库查询。
			deadline := time.Now().Add(time.Second)
			for store.backupLocks.Stat().EmptyAcquireCount() < 4 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			readCtx, stop := context.WithTimeout(ctx, time.Second)
			_, err = pool.Exec(readCtx, "SELECT 1")
			stop()
			if err != nil {
				t.Fatal("business pool starved by lock waiters:", err)
			}
			waitCtx, stop := context.WithTimeout(ctx, 30*time.Millisecond)
			err = store.WithBackupUploadLock(waitCtx, func() error { t.Error("cancelled waiter entered"); return nil })
			stop()
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("expected cancelled waiter, got %v", err)
			}
			once.Do(func() { close(release) })
			for range 5 {
				if err = <-errorsOut; err != nil {
					t.Fatal(err)
				}
			}
			marker := errors.New("synthetic callback failure")
			if err = store.WithBackupUploadLock(ctx, func() error { return marker }); !errors.Is(err, marker) {
				t.Fatal(err)
			}
			if err = store.WithBackupUploadLock(ctx, func() error { return nil }); err != nil {
				t.Fatal("lock leaked after callback failure:", err)
			}
		})
	}
}
