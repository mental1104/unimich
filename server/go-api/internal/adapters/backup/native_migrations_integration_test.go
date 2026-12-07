package backup

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"os"
	"strings"
	"testing"
	"time"
)

// TestNativeRestoreMigrationsOwnedDatabase 在harness提供的全新专用数据库执行130份实际迁移并验证重入账本。
// 不提供专用配置时跳过；不使用主测试库、媒体或任何生产数据库。
func TestNativeRestoreMigrationsOwnedDatabase(t *testing.T) {
	database := os.Getenv("UNIMICH_RESTORE_MIGRATIONS_DATABASE")
	if database == "" {
		t.Skip("Owned schema migration harness required")
	}
	if !strings.HasPrefix(database, "contract_restore1970_mig_") {
		t.Fatal("Dedicated migration database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	config, err := pgx.ParseConfig("")
	if err != nil || config.Database != database {
		t.Fatal("Migration database configuration mismatch")
	}
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		t.Fatal("Dedicated migration database unavailable")
	}
	defer conn.Close(context.Background())
	var name string
	var tables int
	mode := os.Getenv("UNIMICH_RESTORE_MIGRATIONS_MODE")
	if err = conn.QueryRow(ctx, `SELECT current_database(),(SELECT count(*)FROM pg_tables WHERE schemaname='public')`).Scan(&name, &tables); err != nil || name != database {
		t.Fatal("Owned migration database mismatch")
	}
	if mode == "" || mode == "empty" {
		if tables != 0 {
			t.Fatal("Empty migration fixture required")
		}
	} else if mode == "typeorm" || mode == "before-ocr" {
		if tables == 0 {
			t.Fatal("Original legacy migration fixture required")
		}
	} else {
		t.Fatal("Unknown original migration fixture")
	}
	if err = runNativeMigrations(ctx, conn); err != nil {
		t.Fatal(err)
	}
	var count int
	var before, after string
	if err = conn.QueryRow(ctx, `SELECT count(*),md5(json_agg(t ORDER BY name)::text)FROM kysely_migrations t`).Scan(&count, &before); err != nil || count != 130 {
		t.Fatal("Original migration ledger incomplete")
	}
	if err = runNativeMigrations(ctx, conn); err != nil {
		t.Fatal(err)
	}
	if err = conn.QueryRow(ctx, `SELECT md5(json_agg(t ORDER BY name)::text)FROM kysely_migrations t`).Scan(&after); err != nil || before != after {
		t.Fatal("Repeated migration rewrote executed ledger")
	}
	t.Log("All 130 original migrations applied; repeated migration preserves ledger")
	// 恢复锁既兼容原目标库621，也在目标连接关闭期间由目录库锁阻止第二个恢复。
	restorer := NewPostgresRestore(config, nil, "")
	operation, acquired, err := restorer.AcquireRestore(ctx)
	if err != nil || !acquired {
		t.Fatal("Initial restore lock unavailable")
	}
	op := operation.(*postgresRestoreOperation)
	if op.coordinator == nil {
		_ = op.Close()
		t.Fatal("Owned legacy restore coordinator unavailable")
	}
	defer op.Close()
	if err = op.conn.Close(ctx); err != nil {
		t.Fatal(err)
	}
	op.conn, op.queries = nil, nil
	second, locked, err := restorer.AcquireRestore(ctx)
	if second != nil {
		_ = second.Close()
	}
	if err != nil || locked {
		t.Fatal("Coordinator failed to serialize disconnected target database")
	}
	if err = op.Close(); err != nil {
		t.Fatal(err)
	}
	// 原版只持有621时，Go仍必须拒绝并清理其目录库连接。
	if locked, err = sqlcgen.New(conn).RestoreTryLock(ctx); err != nil || !locked {
		t.Fatal("Original maintenance lock unavailable")
	}
	second, locked, err = restorer.AcquireRestore(ctx)
	if second != nil {
		_ = second.Close()
	}
	_ = sqlcgen.New(conn).RestoreUnlock(ctx)
	if err != nil || locked {
		t.Fatal("Original maintenance lock was bypassed")
	}
	second, locked, err = restorer.AcquireRestore(ctx)
	if err != nil || !locked {
		t.Fatal("Restore lock leaked after cleanup")
	}
	_ = second.Close()
}
