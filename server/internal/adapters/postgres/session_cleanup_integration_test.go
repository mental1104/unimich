package postgres

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
)

// TestSessionCleanupPostgres 在显式指定的专属空测试库验证真实 SQL 的边界、外键级联与重入。
// 不读取默认生产配置；数据库名必须以 unimich_worker_test_ 开头，所有夹具在事务回滚。
func TestSessionCleanupPostgres(t *testing.T) {
	dsn := os.Getenv("UNIMICH_WORKER_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("Set dedicated worker test database URL")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(cfg.ConnConfig.Database, "unimich_worker_test_") {
		t.Fatal("Dedicated worker test database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	// 最小独立表验证删除条件与外键语义，不把 sqlc 分析 schema 当作生产迁移执行。
	_, err = tx.Exec(ctx, `CREATE TABLE public.session(id integer PRIMARY KEY,"updatedAt" timestamptz NOT NULL,"expiresAt" timestamptz,"parentId" integer REFERENCES public.session(id) ON DELETE CASCADE);
 CREATE TABLE public.session_sync_checkpoint(id integer PRIMARY KEY,"sessionId" integer NOT NULL REFERENCES public.session(id) ON DELETE CASCADE)`)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	cutoff := now.AddDate(0, 0, -90)
	// 使用独立固定数据覆盖边界两侧、NULL、未来到期及级联删除，避免只检查返回码。
	_, err = tx.Exec(ctx, `INSERT INTO public.session(id,"updatedAt","expiresAt","parentId") VALUES
 (1,$1,NULL,NULL),(2,$1::timestamptz+interval '1 microsecond',$2::timestamptz+interval '1 day',NULL),
 (3,$2,$2,NULL),(4,$2,$2::timestamptz-interval '1 microsecond',NULL),
 (5,$2,$2::timestamptz+interval '1 microsecond',NULL),(6,$1::timestamptz-interval '1 microsecond',$2::timestamptz+interval '1 day',NULL),
 (7,$2,NULL,NULL),(8,$2,NULL,1)`, cutoff, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO public.session_sync_checkpoint VALUES(1,3),(2,7)`); err != nil {
		t.Fatal(err)
	}
	store := NewIdentityStore(pool)
	store.queries = sqlcgen.New(tx)
	count, err := store.CleanupExpiredSessions(ctx, cutoff, now)
	if err != nil || count != 4 {
		t.Fatalf("Unexpected direct deletion count: %d %v", count, err)
	}
	var remaining []int
	rows, err := tx.Query(ctx, `SELECT id FROM public.session ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		remaining = append(remaining, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	if len(remaining) != 3 || remaining[0] != 2 || remaining[1] != 5 || remaining[2] != 7 {
		t.Fatalf("Unexpected surviving sessions: %v", remaining)
	}
	var checkpoints int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM public.session_sync_checkpoint WHERE "sessionId"=7`).Scan(&checkpoints); err != nil || checkpoints != 1 {
		t.Fatalf("Live checkpoint changed: %d %v", checkpoints, err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM public.session_sync_checkpoint`).Scan(&checkpoints); err != nil || checkpoints != 1 {
		t.Fatalf("Expired checkpoint was not cascaded: %d %v", checkpoints, err)
	}
	if count, err := store.CleanupExpiredSessions(ctx, cutoff, now); err != nil || count != 0 {
		t.Fatalf("Cleanup is not idempotent: %d %v", count, err)
	}
}
