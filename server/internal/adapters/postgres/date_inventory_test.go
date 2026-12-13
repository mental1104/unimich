package postgres

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"testing"
	"time"
)

// 使用临时表，覆盖首次接入和旧指纹补核的不同准入条件。
func TestDateInventoryOwnedDatabase(t *testing.T) {
	addr := os.Getenv("UNIMICH_CONTENT_TEST_URL")
	if addr == "" {
		t.Skip("owned PostgreSQL required")
	}
	cfg, err := pgxpool.ParseConfig(addr)
	if err != nil || cfg.ConnConfig.Host != "127.0.0.1" || cfg.ConnConfig.Database != "unimich_content_test_date8" {
		t.Fatal("expected isolated date test database")
	}
	cfg.MaxConns = 1
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, `CREATE TEMP TABLE asset(id text,type text,"createdAt" timestamptz,"deletedAt" timestamptz,"isOffline" boolean,"contentChecksum" bytea);
 CREATE TEMP TABLE asset_job_status("assetId" text,"metadataExtractedAt" timestamptz);
 CREATE TEMP TABLE fork_asset_task_status("assetId" text,"taskName" text,status text,"completedAt" timestamptz);
 CREATE TEMP TABLE fork_content_index("assetId" text,"fingerprintVersion" int,status text);
 CREATE TEMP TABLE asset_metadata("assetId" text,key text,value jsonb);
 CREATE TEMP TABLE fork_asset_version("assetId" text,current boolean);
 INSERT INTO asset SELECT n::text,CASE WHEN n=4 THEN 'VIDEO' ELSE 'IMAGE' END,CASE WHEN n<4 THEN '2020-01-01' ELSE '2026-01-01' END::timestamptz,NULL,n=7,decode('ab','hex') FROM generate_series(1,8) n;
 INSERT INTO asset_job_status VALUES('1',now());
 INSERT INTO fork_asset_task_status SELECT id,'timeline-date-freeze',CASE WHEN id='5' THEN 'skipped' ELSE 'completed' END,now() FROM asset WHERE id NOT IN('4','6');
 INSERT INTO fork_content_index VALUES('1',1,'changed'),('2',1,'ready'),('3',1,'changed');
 INSERT INTO asset_metadata SELECT id,'fork.timeline-date-freeze','{"phase":"embedded","plan":{"afterChecksum":"ab"}}' FROM asset WHERE id IN('1','2');
 INSERT INTO fork_asset_version VALUES('8',true);`)
	if err != nil {
		t.Fatal(err)
	}
	store := NewWorkerTimelineStore(pool)
	for id, want := range map[string]bool{"1": false, "4": false, "5": false, "6": true, "7": false} {
		if got, e := store.NeedsIntakeDate(ctx, id); e != nil || got != want {
			t.Fatal(id, got, e)
		}
	}
	q := DateInventory{ContentCatalog: NewContentCatalog(pool), Since: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)}
	plan, err := q.PlanPendingInventory(ctx)
	if err != nil || len(plan) != 3 {
		t.Fatal(plan, err)
	}
	want := map[string]bool{"1": true, "4": true, "5": true}
	for _, item := range plan {
		delete(want, item.ID)
	}
	if len(want) > 0 {
		t.Fatal(want)
	}
	if _, err = pool.Exec(ctx, `UPDATE fork_content_index SET status='ready' WHERE "assetId"='1'`); err != nil {
		t.Fatal(err)
	}
	plan, err = q.PlanPendingInventory(ctx)
	if err != nil || len(plan) != 2 {
		t.Fatal("ready file reselected", plan, err)
	}
	// 入库尚未建立 EXIF 行时允许第一次锁定；之后不可使用旧快照覆盖。
	_, err = pool.Exec(ctx, `CREATE TEMP TABLE asset_exif("assetId" text primary key,"dateTimeOriginal" timestamptz,"lockedProperties" text[],"timeZone" text);
 ALTER TABLE asset ADD COLUMN "localDateTime" timestamp,ADD COLUMN "fileCreatedAt" timestamptz;
 ALTER TABLE asset_metadata ADD UNIQUE("assetId",key)`)
	if err != nil {
		t.Fatal(err)
	}
	date := ports.WorkerTimelineDate{"instant": "2026-12-01T06:00:00Z", "timeZone": "Asia/Shanghai"}
	initial := ports.WorkerTimelineAsset{ID: "6", Initial: true, MissingExif: true}
	if err = store.LockWorkerTimelineDate(ctx, initial, date, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if err = store.LockWorkerTimelineDate(ctx, initial, date, []byte("{}")); err == nil || err.Error() != "TIMELINE_DATE_CHANGED" {
		t.Fatal("stale lock accepted", err)
	}
	initial.ID = "1"
	initial.Initial = false
	if err = store.LockWorkerTimelineDate(ctx, initial, date, []byte("{}")); err == nil || err.Error() != "TIMELINE_DATE_CHANGED" {
		t.Fatal("lost legacy EXIF treated as initial", err)
	}
}
