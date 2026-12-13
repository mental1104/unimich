package main

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
)

// TestCoverageBytesOwnedDatabase 使用独占空库，核对旧外部资产没有独立摘要时仍须读取真实内容。
func TestCoverageBytesOwnedDatabase(t *testing.T) {
	addr := os.Getenv("UNIMICH_CONTENT_TEST_URL")
	if addr == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	u, err := url.Parse(addr)
	if err != nil || u.Hostname() != "127.0.0.1" || !strings.HasPrefix(u.Path, "/unimich_content_test_") {
		t.Fatal("owned database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var tables int
	if err = pool.QueryRow(ctx, "select count(*) from pg_tables where schemaname='public'").Scan(&tables); err != nil || tables != 0 {
		t.Fatal("empty test database required")
	}
	ddl, err := os.ReadFile(os.Getenv("UNIMICH_CONTENT_TEST_DDL"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `CREATE TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid DEFAULT gen_random_uuid(),"updateId" uuid DEFAULT gen_random_uuid(),
 "originalPath" text,"isOffline" boolean DEFAULT false,"libraryId" uuid DEFAULT gen_random_uuid(),"backupSourceId" uuid,
 "backupChecksum" bytea,"contentChecksum" bytea,checksum bytea,"backupMetadata" bytea);
 CREATE TABLE fork_iphone_source_snapshot("sourceId" uuid,checksum bytea,path text);`+string(ddl)); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files, err := storage.NewContentFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	catalog := postgres.NewContentCatalog(pool)
	path := filepath.Join(dir, "original")
	if err = os.WriteFile(path, []byte("same-size-A"), 0600); err != nil {
		t.Fatal(err)
	}
	e, _, err := files.Inspect(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO asset(id,"originalPath") SELECT md5(i::text)::uuid,$1 FROM generate_series(1,10) i`, path); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO fork_content_index("assetId","fingerprintVersion",status,signature,kind,format,fingerprint,"fileSHA1","fileSHA256","checkedAt")
 SELECT id,1,'ready',jsonb_build_object('path',"originalPath",'file','0:1:2:3:4')::text,$1,$2,$3,$4,$5,now() FROM asset`, e.Kind, e.Format, e.Fingerprint, e.FileSHA1, e.FileSHA256); err != nil {
		t.Fatal(err)
	}
	verify := func() error {
		return verifyInventoryCoverage(ctx, pool, catalog, files, func(any) error { return nil })
	}
	if err = verify(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("same-size-B"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = verify(); err == nil {
		t.Fatal("replaced file passed coverage")
	}
}
