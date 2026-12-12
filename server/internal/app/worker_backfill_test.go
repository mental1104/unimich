package app

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/redis/go-redis/v9"
)

func TestPipelineJobs(t *testing.T) {
	a := postgres.PipelineCandidate{ID: "asset", OwnerId: "owner", Type: "VIDEO"}
	for _, s := range fillStages {
		spec := s.spec(a)
		if spec.Opts.JobID != a.ID {
			t.Fatal(s)
		}
		data := spec.Data.(map[string]string)
		if s.task == "raw-pairing" {
			if data["assetId"] != a.ID || data["ownerId"] != a.OwnerId {
				t.Fatal(data)
			}
		} else if data["id"] != a.ID || s.task == "metadata-extraction" && data["assetType"] != "VIDEO" {
			t.Fatal(data)
		}
	}
}

// 使用专用空库和本机隔离 Valkey DB 15，复用 raw-pairing-schema.sql 的表。
func TestPipelineRestart(t *testing.T) {
	host := os.Getenv("UNIMICH_FILL_TEST_HOST")
	if host == "" {
		t.Skip("requires isolated database and Valkey")
	}
	ip := net.ParseIP(host)
	if ip == nil || (!ip.IsPrivate() && !ip.IsLoopback()) {
		t.Fatal("test host required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, e := pgxpool.New(ctx, "postgres://postgres@"+host+"/unimich_worker_test_fill?sslmode=disable")
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	var empty bool
	if e = pool.QueryRow(ctx, "SELECT NOT EXISTS(SELECT FROM pg_tables WHERE schemaname='public')").Scan(&empty); e != nil || !empty {
		t.Fatal("empty test schema required", e)
	}
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", DB: 15})
	defer client.Close()
	if n, e := client.DBSize(ctx).Result(); e != nil || n != 0 {
		t.Fatal("empty test Redis required", e)
	}
	schema, e := os.ReadFile("/tmp/raw-pairing-schema.sql")
	if e != nil {
		t.Fatal(e)
	}
	_, e = pool.Exec(ctx, string(schema)+`
 CREATE TABLE asset_job_status("assetId" uuid PRIMARY KEY,"metadataExtractedAt" timestamptz,"facesRecognizedAt" timestamptz,"ocrAt" timestamptz,"duplicatesDetectedAt" timestamptz);
 CREATE TABLE smart_search("assetId" uuid PRIMARY KEY);
 INSERT INTO asset(id,"ownerId","originalFileName","originalPath") SELECT md5(i::text)::uuid,md5('x')::uuid,'a','/a' FROM generate_series(1,70)i;
 INSERT INTO asset_exif("assetId") SELECT id FROM asset WHERE id<>md5('70')::uuid;
 INSERT INTO fork_asset_task_status("assetId","taskName",status) SELECT md5(n::text)::uuid,'raw-pairing',v FROM unnest(ARRAY['failed','running','completed','skipped','queued']) WITH ORDINALITY t(v,n);
 `)
	if e != nil {
		t.Fatal(e)
	}
	s := fillStages[0]
	q, e := jobqueue.PipelineQueue(client, s.queue)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Close()
	if e = q.Pause(ctx); e != nil {
		t.Fatal(e)
	}
	tick := func(busy bool) {
		t.Helper()
		_, e := s.tick(ctx, pool, client, nil, "")
		if busy && !errors.Is(e, errPipelineBusy) || !busy && e != nil {
			t.Fatal("busy", busy, e)
		}
	}
	tick(true)
	if e = q.Resume(ctx); e != nil {
		t.Fatal(e)
	}
	tick(false)
	tick(true)
	const key = "immich_bull:nikonPairing:wait"
	ids, e := client.LRange(ctx, key, 0, -1).Result()
	if e != nil || len(ids) != 64 {
		t.Fatal(len(ids), e)
	}
	for _, id := range ids {
		if _, e = pool.Exec(ctx, `insert into fork_asset_task_status("assetId","taskName",status) values($1,'raw-pairing','completed')`, id); e != nil {
			t.Fatal(e)
		}
	}
	if e = client.Del(ctx, key).Err(); e != nil {
		t.Fatal(e)
	}
	tick(false)
	if n, e := client.LLen(ctx, key).Result(); e != nil || n != 0 {
		t.Fatal("replayed completed jobs", n, e)
	}
}
