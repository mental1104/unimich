package postgres

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/domain"
)

// workerLedgerSnapshot 保留独立 SQL 回读的阶段状态，不使用被测适配器解码结果。
type workerLedgerSnapshot struct {
	status                             string
	attempts, generation               int
	queued, started, completed, failed *time.Time
	message                            *string
}

// readWorkerLedger 从 tx 中读取精确资产阶段；缺失或查询失败使测试终止。
func readWorkerLedger(t *testing.T, ctx context.Context, tx pgx.Tx, task domain.WorkerTaskRef) workerLedgerSnapshot {
	t.Helper()
	var row workerLedgerSnapshot
	err := tx.QueryRow(ctx, `SELECT status,attempts,generation,"queuedAt","startedAt","completedAt","failedAt","errorMessage" FROM public.fork_asset_task_status WHERE "assetId"=$1 AND "taskName"=$2`, task.AssetID, task.Stage).Scan(&row.status, &row.attempts, &row.generation, &row.queued, &row.started, &row.completed, &row.failed, &row.message)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// TestWorkerTaskLedgerPostgres 在专属空测试库验证真实 sqlc 查询的阶段迁移、保留字段与 UTF-16 错误截断。
// 显式测试环境与库名前缀保护，全部表和数据在事务结束时回滚；不执行生产 schema 迁移。
func TestWorkerTaskLedgerPostgres(t *testing.T) {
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
	_, err = tx.Exec(ctx, `CREATE TABLE public.fork_asset_task_status("assetId" uuid NOT NULL,"taskName" varchar NOT NULL,status varchar NOT NULL,attempts integer NOT NULL DEFAULT 0,generation integer NOT NULL DEFAULT 1,"queuedAt" timestamptz,"startedAt" timestamptz,"completedAt" timestamptz,"failedAt" timestamptz,"errorMessage" text,"createdAt" timestamptz NOT NULL DEFAULT now(),"updatedAt" timestamptz NOT NULL DEFAULT now(),PRIMARY KEY("assetId","taskName"))`)
	if err != nil {
		t.Fatal(err)
	}
	store := NewIdentityStore(pool)
	store.queries = sqlcgen.New(tx)
	task := domain.WorkerTaskRef{AssetID: "00000000-0000-4000-8000-000000000001", Stage: "ocr"}
	past := time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	_, err = tx.Exec(ctx, `INSERT INTO public.fork_asset_task_status("assetId","taskName",status,attempts,generation,"queuedAt","completedAt","failedAt","errorMessage") VALUES($1,$2,'failed',2,7,$3,$3,$3,'old error')`, task.AssetID, task.Stage, past)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.StartWorkerTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	row := readWorkerLedger(t, ctx, tx, task)
	if row.status != "running" || row.attempts != 3 || row.generation != 7 || row.queued == nil || !row.queued.Equal(past) || row.started == nil || row.completed != nil || row.failed != nil || row.message != nil {
		t.Fatalf("Invalid start transition: %+v", row)
	}
	// 原错误截断按 UTF-16 单元；第 4000 单元落在 emoji 代理对中间，落库后应为替代字符。
	failure := errors.New(strings.Repeat("a", 3999) + "😀tail")
	if err := store.FailWorkerTask(ctx, task, failure, true); err != nil {
		t.Fatal(err)
	}
	row = readWorkerLedger(t, ctx, tx, task)
	if row.status != "queued" || row.attempts != 3 || row.generation != 7 || row.failed != nil || row.message == nil || *row.message != strings.Repeat("a", 3999)+"�" {
		t.Fatalf("Invalid retry transition: status=%s attempts=%d", row.status, row.attempts)
	}
	if err := store.StartWorkerTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishWorkerTask(ctx, task, domain.WorkerJobSuccess); err != nil {
		t.Fatal(err)
	}
	row = readWorkerLedger(t, ctx, tx, task)
	if row.status != "completed" || row.attempts != 4 || row.generation != 7 || row.completed == nil || row.failed != nil || row.message != nil {
		t.Fatalf("Invalid completion: %+v", row)
	}
	if err := store.FailWorkerTask(ctx, task, errors.New("final failure"), false); err != nil {
		t.Fatal(err)
	}
	row = readWorkerLedger(t, ctx, tx, task)
	if row.status != "failed" || row.failed == nil || row.completed == nil || row.attempts != 4 || row.generation != 7 {
		t.Fatalf("Final failure lost preserved fields: %+v", row)
	}
	if err := store.FinishWorkerTask(ctx, task, domain.WorkerJobSkipped); err != nil {
		t.Fatal(err)
	}
	row = readWorkerLedger(t, ctx, tx, task)
	if row.status != "skipped" || row.failed != nil || row.message != nil {
		t.Fatalf("Invalid skipped transition: %+v", row)
	}
	if err := store.FinishWorkerTask(ctx, task, domain.WorkerJobFailed); err == nil {
		t.Fatal("Invalid finish result accepted")
	}
	metadata := domain.WorkerTaskRef{AssetID: task.AssetID, Stage: "metadata-extraction"}
	if err := store.StartWorkerTask(ctx, metadata); err != nil {
		t.Fatal(err)
	}
	if err := store.FailWorkerTask(ctx, metadata, errors.New("metadata failure"), true); err != nil {
		t.Fatal(err)
	}
	row = readWorkerLedger(t, ctx, tx, metadata)
	if row.status != "failed" || row.attempts != 1 || row.generation != 1 {
		t.Fatalf("Metadata failure incorrectly queued: %+v", row)
	}
}
