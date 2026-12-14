package postgres

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/capture"
)

// 在专用空库内新建随机 schema。测试与生产使用同一份建表文件及 sqlc 查询。
func TestCaptureQueue(t *testing.T) {
	if os.Getenv("UNIMICH_CAPTURE_STORE_TEST") != "isolated" {
		t.Skip("requires isolated capture_store_test PostgreSQL")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig("host=/var/run/postgresql user=postgres dbname=capture_store_test")
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("capture_test_%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE SCHEMA " + schema)
	defer exec("DROP SCHEMA " + schema + " CASCADE")
	exec("CREATE FUNCTION immich_uuid_v7() RETURNS uuid LANGUAGE sql AS 'SELECT gen_random_uuid()'; CREATE FUNCTION uuid_generate_v4() RETURNS uuid LANGUAGE sql AS 'SELECT gen_random_uuid()';")
	load := func(file string) {
		dir := os.Getenv("UNIMICH_CAPTURE_SCHEMA_DIR")
		if dir == "" {
			dir = "../../../db/schema"
		}
		b, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		exec(strings.ReplaceAll(string(b), "public.", schema+"."))
	}
	load("user_resources.sql")
	load("media.sql")
	exec(`ALTER TABLE asset ADD PRIMARY KEY(id);
          ALTER TABLE fork_asset_task_status ADD PRIMARY KEY("assetId","taskName");
          CREATE TABLE asset_job_status("assetId" uuid PRIMARY KEY, "metadataExtractedAt" timestamptz);`)
	load("capture.sql")
	load("capture_queue.sql")
	const id = "00000000-0000-4000-a000-000000000001"
	exec(`INSERT INTO asset(id,"ownerId",type,"originalPath","fileCreatedAt","fileModifiedAt",checksum,"originalFileName","localDateTime","checksumAlgorithm","isExternal","updatedAt")
        VALUES ($1,gen_random_uuid(),'IMAGE','/image.jpg',now(),now(),'test','image.jpg',now(),'sha1-path',true,now()-interval '1 hour')`, id)
	exec(`INSERT INTO asset_job_status VALUES ($1,now())`, id)
	exec(`INSERT INTO asset_exif("assetId",make,model) VALUES ($1,'Apple','Test')`, id)
	exec(`INSERT INTO asset_file("assetId",type,path) VALUES ($1,'preview','/preview.jpg')`, id)
	exec(`INSERT INTO fork_asset_task_status("assetId","taskName",status) VALUES ($1,'metadata-extraction','queued')`, id)
	get := func(query string) string {
		t.Helper()
		var v string
		if err := pool.QueryRow(ctx, query).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	stage := CaptureAnalysis
	store := NewIdentityStore(pool)
	enqueue := func(scope, model string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT fork_capture_backfill($1,$2,1,'apple',$3,'00000000-0000-0000-0000-000000000000','ffffffff-ffff-ffff-ffff-ffffffffffff')`, stage, scope, model).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	claim := func(want bool) *CaptureTask {
		t.Helper()
		task, err := store.ClaimCapture(ctx, stage, 1, 0)
		if err != nil || (task != nil) != want {
			t.Fatalf("claim wanted %v, got %v %v", want, task, err)
		}
		return task
	}
	finish := func(task *CaptureTask, reason string) {
		t.Helper()
		if err := store.FinishCapture(ctx, *task, reason, 1, &capture.Result{WBMode: new("auto")}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if enqueue("all", "wrong") != 0 || enqueue("missing", "test") != 1 || enqueue("all", "test") != 0 {
		t.Fatal("filter/idempotency")
	}
	claim(false)
	exec("UPDATE fork_capture_control SET concurrency=1,reconcile=true")
	first := claim(true)
	if get("SELECT priority::text FROM fork_capture_queue") != "true" {
		t.Fatal("expired lease would wait behind cold backfill")
	}
	claim(false)
	if _, err := store.CaptureSource(ctx, *first); err != nil {
		t.Fatal(err)
	}
	exec("UPDATE fork_capture_queue SET ready_at=now()-interval '1 second'")
	second := claim(true)
	finish(first, "")
	if get("SELECT count(*)::text FROM fork_asset_capture") != "0" {
		t.Fatal("stale lease published")
	}
	snapshot := []byte("current")
	if err := store.CompleteWorkerMetadataTask(ctx, id, time.Now(), first.SourceRevision, snapshot); err != nil {
		t.Fatal(err)
	}
	latest := claim(true)
	if latest.Generation == second.Generation || !bytes.Equal(latest.Snapshot, snapshot) {
		t.Fatal("new snapshot not used")
	}
	finish(second, "")
	if get("SELECT count(*)::text FROM fork_asset_capture") != "0" {
		t.Fatal("stale generation published")
	}
	finish(latest, "")
	if get(`SELECT status FROM fork_asset_task_status WHERE "taskName"='capture-analysis'`) != "completed" || get("SELECT count(snapshot)::text FROM fork_capture_queue") != "0" || enqueue("missing", "test") != 0 {
		t.Fatal("completion or terminal payload")
	}
	if enqueue("all", "test") != 1 {
		t.Fatal("force")
	}
	stale := claim(true)
	exec("UPDATE asset SET checksum='changed'")
	finish(stale, "")
	if get("SELECT state FROM fork_capture_queue") != "skipped" {
		t.Fatal("stale source")
	}
	if _, err := store.ReconcileCapture(ctx, ""); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		task := claim(true)
		finish(task, "read_original")
		claim(false)
		exec("UPDATE fork_capture_queue SET ready_at=now()-interval '1 second' WHERE stage='capture-analysis'")
	}
	if get("SELECT state FROM fork_capture_queue WHERE stage='capture-analysis'") != "failed" || enqueue("reconcile", "test") != 0 || enqueue("failed", "test") != 1 {
		t.Fatal("bounded retries")
	}
	stage = CaptureHistogram
	claim(true)
	// 模拟无法写入旁路，元数据完成不能被拖垮。
	exec(`UPDATE fork_asset_task_status SET status='running' WHERE "taskName"='metadata-extraction'`)
	if err := store.CompleteWorkerMetadataTask(ctx, id, time.Now(), get("SELECT fork_capture_revision(a) FROM asset a"), make([]byte, 17000)); err != nil {
		t.Fatal(err)
	}
	if get(`SELECT status FROM fork_asset_task_status WHERE "taskName"='metadata-extraction'`) != "completed" {
		t.Fatal("side branch blocked metadata")
	}
}
