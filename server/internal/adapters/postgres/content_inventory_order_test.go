package postgres

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestOrderedInventoryOwnedDatabase 在独占空测试库验证类型屏障、时间倒序、缺失时间回退和同时间稳定 ID。
// t 接收真实 PostgreSQL 排序结果；只允许 loopback、指定测试库前缀和空 public schema。
func TestOrderedInventoryOwnedDatabase(t *testing.T) {
	address := os.Getenv("UNIMICH_CONTENT_TEST_URL")
	if address == "" {
		t.Skip("Owned content PostgreSQL harness required")
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.Hostname() != "127.0.0.1" || !strings.HasPrefix(parsed.Path, "/unimich_content_test_") {
		t.Fatal("Owned content database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var tables int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname='public'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatal("Empty dedicated database required")
	}
	if _, err = pool.Exec(ctx, `CREATE TABLE asset(id uuid PRIMARY KEY,type text,"fileCreatedAt" timestamptz,"createdAt" timestamptz);
INSERT INTO asset VALUES
('00000000-0000-0000-0000-000000000001','VIDEO','2026-12-10','2026-12-10'),
('00000000-0000-0000-0000-000000000002','IMAGE','2000-01-01','2026-12-10'),
('00000000-0000-0000-0000-000000000003','IMAGE',NULL,'2026-12-09'),
('00000000-0000-0000-0000-000000000004','IMAGE','2026-12-09','2026-12-10'),
('00000000-0000-0000-0000-000000000005','VIDEO','2020-01-01','2026-12-10');`); err != nil {
		t.Fatal(err)
	}
	plan, err := NewContentCatalog(pool).PlanOrderedInventory(ctx)
	if err != nil || len(plan) != 5 {
		t.Fatal("Incomplete ordering plan")
	}
	for i, suffix := range []string{"004", "003", "002", "001", "005"} {
		if !strings.HasSuffix(plan[i].ID, suffix) {
			t.Fatal("Media or capture ordering differs")
		}
	}
	// 为精确 ID 读取准备最小恢复资料，核对排序改动没有丢掉旧上传的逻辑来源和摘要。
	if _, err = pool.Exec(ctx, `ALTER TABLE asset ADD COLUMN "ownerId" uuid DEFAULT gen_random_uuid(),
ADD COLUMN "updateId" uuid DEFAULT gen_random_uuid(),ADD COLUMN "originalPath" text DEFAULT '/synthetic/original',
ADD COLUMN "backupSourceId" uuid,ADD COLUMN "contentChecksum" bytea,ADD COLUMN "backupChecksum" bytea,
ADD COLUMN checksum bytea,ADD COLUMN "libraryId" uuid,ADD COLUMN "backupMetadata" bytea,ADD COLUMN "isOffline" boolean DEFAULT false;
CREATE TABLE fork_asset_version(id uuid,"assetId" uuid,current boolean,"fileSHA1" bytea,recovery bytea,"contentId" uuid);
CREATE TABLE fork_content_object(id uuid,path text);
CREATE TABLE fork_iphone_source_snapshot("sourceId" uuid,checksum bytea,path text);`); err != nil {
		t.Fatal(err)
	}
	source, err := NewContentCatalog(pool).InventorySource(ctx, plan[0].ID)
	if err != nil || source.ID != plan[0].ID || source.Path != "/synthetic/original" || source.InitialChecksum {
		t.Fatal("Original source lookup changed")
	}
	if _, err = pool.Exec(ctx, `UPDATE asset SET "libraryId"=gen_random_uuid() WHERE id=$1`, source.ID); err != nil {
		t.Fatal(err)
	}
	source, err = NewContentCatalog(pool).InventorySource(ctx, source.ID)
	if err != nil || !source.InitialChecksum {
		t.Fatal("External library initial checksum rule changed")
	}
}
