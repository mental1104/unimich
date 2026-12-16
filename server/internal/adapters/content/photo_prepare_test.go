package content_test

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	contentstorage "github.com/mental1104/immich/server/internal/adapters/content"
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/domain"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPhotoPrepareOwnedDatabase(t *testing.T) {
	address := os.Getenv("UNIMICH_CONTENT_TEST_URL")
	if address == "" {
		t.Skip("Owned content collection database required")
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() != "127.0.0.1" || !strings.HasPrefix(u.Path, "/unimich_content_test_") {
		t.Fatal("Owned loopback database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var tables int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname='public'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatal("Empty owned database required", err)
	}
	ddl, err := os.ReadFile(os.Getenv("UNIMICH_CONTENT_TEST_DDL"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `CREATE TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid NOT NULL,"updateId" uuid NOT NULL DEFAULT gen_random_uuid(),
 type text DEFAULT 'IMAGE',status text DEFAULT 'active',"deletedAt" timestamptz,"isOffline" boolean DEFAULT false,
 "originalPath" text NOT NULL DEFAULT '',checksum bytea,"contentChecksum" bytea,"backupChecksum" bytea,"backupMetadata" bytea,"backupSourceId" uuid,"libraryId" uuid);
 CREATE TABLE fork_iphone_source_snapshot("sourceId" uuid,checksum bytea,path text);`+string(ddl)); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO fork_content_catalog("fingerprintVersion") VALUES(1);`); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `WITH stale AS (INSERT INTO asset(id,"ownerId") SELECT gen_random_uuid(),gen_random_uuid() FROM generate_series(1,7) RETURNING id)
 INSERT INTO fork_content_index("assetId","fingerprintVersion",status) SELECT id,1,'changed' FROM stale`); err != nil {
		t.Fatal(err)
	}
	files, err := storage.NewContentFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	gate := contentstorage.NewMediaUploads(postgres.NewContentCatalog(pool), files, true, true)
	data := []byte("independent staged photo")
	e, err := domain.InspectContent(data)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "upload.jpg")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	input := domain.StagedMedia{Path: path, Type: "IMAGE", Size: e.Size, Hash: e.FileSHA1}
	if _, _, err = gate.Prepare(ctx, input); err == nil {
		t.Fatal("Non-multipart path bypassed coverage")
	}
	input.Multipart = true
	input.Size++
	if _, _, err = gate.Prepare(ctx, input); err == nil {
		t.Fatal("Invalid upload accepted")
	}
	input.Size--
	for _, reuse := range []bool{false, true} {
		binding, release, err := gate.Prepare(ctx, input)
		if err != nil {
			t.Fatal(err)
		}
		if binding == nil || binding.Reused != reuse || !binding.Evidence.MatchesFile(e) {
			t.Fatal("Unexpected full upload binding")
		}
		if err = release(); err != nil {
			t.Fatal(err)
		}
	}
}
