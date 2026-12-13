package postgres

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"testing"
	"time"
)

func TestWatchWaitsForTimelinePublication(t *testing.T) {
	url := os.Getenv("UNIMICH_WATCH_TEST_URL")
	if url == "" {
		t.Skip("isolated empty PostgreSQL required")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = "watch_echo_test"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, `create schema watch_echo_test;
 create table asset(id uuid primary key,"originalPath" text,"libraryId" uuid,"isExternal" bool,"backupChecksum" bytea,status text,"isOffline" bool,"deletedAt" timestamptz,"contentChecksum" bytea);
 create table asset_metadata("assetId" uuid,key text,value jsonb);
 create table asset_exif("assetId" uuid,"fileSizeInByte" bigint);
 create table fork_iphone_image_fingerprint("assetId" uuid,"fileChecksum" bytea,signature text);
 insert into asset values ('00000000-0000-4000-8000-000000000001','/test.png','00000000-0000-4000-8000-000000000002',true,null,'active',false,null,null);
 insert into asset_metadata select id,'fork.timeline-date-freeze','{"phase":"prepared"}' from asset`)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, "drop schema watch_echo_test cascade")
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "select id from asset for update"); err != nil {
		t.Fatal(err)
	}
	store := NewIdentityStore(pool)
	read := func() ([]ports.LibraryWatchAsset, error) {
		return store.WorkerLibraryWatchAssets(ctx, "00000000-0000-4000-8000-000000000002", []string{"/test.png"})
	}
	done := make(chan error, 1)
	var assets []ports.LibraryWatchAsset
	go func() { var e error; assets, e = read(); done <- e }()
	select {
	case err := <-done:
		t.Fatal("read before publish", err)
	case <-time.After(100 * time.Millisecond):
	}
	plan := ports.WorkerTimelinePlan{AfterChecksum: "0000000000000000000000000000000000000000"}
	err = workerTimelineUpdate(ctx, tx, "00000000-0000-4000-8000-000000000001", plan, "published", nil, []byte(`{"phase":"embedded","plan":{"afterChecksum":"0000000000000000000000000000000000000000"}}`), true)
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil || len(assets) != 1 || assets[0].Signature != "published" || len(assets[0].Checksum) != 20 {
		t.Fatal(assets, err)
	}
	for _, q := range []string{`update asset set "isOffline"=true`, `update asset set "isOffline"=false,"contentChecksum"=null`} {
		if _, err = pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
		rows, e := read()
		if e != nil || len(rows) != 1 || rows[0].Signature != "" {
			t.Fatal(rows, e)
		}
	}
}
