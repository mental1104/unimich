package content_test

import (
	"context"
	"errors"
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

// TestContentCollectionOwnedDatabase 用真实目录、文件与引用验证最后引用回收及删除中断恢复。
func TestContentCollectionOwnedDatabase(t *testing.T) {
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
	if _, err = pool.Exec(ctx, `CREATE TABLE asset(id uuid PRIMARY KEY);`+string(ddl)); err != nil {
		t.Fatal(err)
	}
	catalog := postgres.NewContentCatalog(pool)
	files, err := storage.NewContentFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	collector := contentstorage.NewCollector(catalog, files)
	data := []byte("synthetic reference collection fixture")
	e, err := domain.InspectContent(data)
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "source")
	if err = os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	publish := func() domain.ContentObject {
		path, err := files.Publish(ctx, source, e)
		if err != nil {
			t.Fatal(err)
		}
		lease, err := catalog.Lock(ctx, e)
		if err != nil {
			t.Fatal(err)
		}
		object, err := lease.Publish(ctx, path, e)
		closed := lease.Close()
		if err != nil || closed != nil {
			t.Fatal(err, closed)
		}
		return *object
	}
	object := publish()
	if _, err = pool.Exec(ctx, `INSERT INTO asset(id) VALUES('00000000-0000-4000-8000-000000000001'),('00000000-0000-4000-8000-000000000002')`); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO fork_asset_version("assetId","contentId",revision,"fileSHA1","fileSHA256","fileSize") SELECT id,$1,1,$2,$3,$4 FROM asset;`, object.ID, e.FileSHA1, e.FileSHA256, e.Size); err != nil {
		t.Fatal(err)
	}
	if err = collector.Collect(ctx, 32); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(object.Path); err != nil {
		t.Fatal("Referenced object collected", err)
	}
	if _, err = pool.Exec(ctx, `DELETE FROM asset WHERE id='00000000-0000-4000-8000-000000000001'`); err != nil {
		t.Fatal(err)
	}
	if err = collector.Collect(ctx, 32); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(object.Path); err != nil {
		t.Fatal("Other account reference lost", err)
	}
	if _, err = pool.Exec(ctx, `DELETE FROM asset`); err != nil {
		t.Fatal(err)
	}
	if err = collector.Collect(ctx, 32); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(object.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Unreferenced file retained", err)
	}
	var count int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM fork_content_object`).Scan(&count); err != nil || count != 0 {
		t.Fatal("Unreferenced directory retained", err, count)
	}
	// 模拟标记并删文件后进程中断：目录仍deleting，下一轮必须完成，不重建文件。
	object = publish()
	lease, err := catalog.Lock(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = lease.BeginCollection(ctx, object.ID); err != nil {
		t.Fatal(err)
	}
	object.State = "deleting"
	if err = files.RemoveCollected(ctx, object); err != nil {
		t.Fatal(err)
	}
	if err = lease.Close(); err != nil {
		t.Fatal(err)
	}
	if err = collector.Collect(ctx, 32); err != nil {
		t.Fatal("Interrupted collection not recovered", err)
	}
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM fork_content_object`).Scan(&count); err != nil || count != 0 {
		t.Fatal("Deleting row retained", err, count)
	}
}
