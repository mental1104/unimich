package postgres

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/adapters/storage"
	"github.com/mental1104/immich/server/go-api/internal/application"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TestContentCatalogOwnedDatabase 在专属空 PostgreSQL 验证跨用户版本、COW、回收、并发及取消。
// 必须由隔离 harness 注入 URL/DDL/合成夹具；不接受非 loopback 或非测试命名数据库。
func TestContentCatalogOwnedDatabase(t *testing.T) {
	address := os.Getenv("UNIMICH_CONTENT_TEST_URL")
	if address == "" {
		t.Skip("Owned content PostgreSQL harness required")
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.Hostname() != "127.0.0.1" || !strings.HasPrefix(parsed.Path, "/unimich_content_test_") {
		t.Fatal("Owned content database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var name string
	var tables int
	if err = pool.QueryRow(ctx, `SELECT current_database(),(SELECT count(*) FROM pg_tables WHERE schemaname='public')`).Scan(&name, &tables); err != nil || name != strings.TrimPrefix(parsed.Path, "/") || tables != 0 {
		t.Fatal("Empty dedicated content database required")
	}
	ddl, err := os.ReadFile(os.Getenv("UNIMICH_CONTENT_TEST_DDL"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `CREATE TABLE asset(id uuid PRIMARY KEY, "ownerId" uuid NOT NULL, "deletedAt" timestamptz,
"updateId" uuid NOT NULL DEFAULT gen_random_uuid(), "originalPath" text NOT NULL DEFAULT '', checksum bytea,
"contentChecksum" bytea,"backupChecksum" bytea,"backupMetadata" bytea,"backupSourceId" uuid,"libraryId" uuid,
"isOffline" boolean NOT NULL DEFAULT false);`+string(ddl)); err != nil {
		t.Fatal(err)
	}
	left, right := contentDatabasePair(t)
	a, err := domain.InspectContent(left)
	if err != nil {
		t.Fatal(err)
	}
	b, err := domain.InspectContent(right)
	if err != nil {
		t.Fatal(err)
	}
	if a.Fingerprint != b.Fingerprint || bytes.Equal(a.FileSHA256, b.FileSHA256) {
		t.Fatal("Independent metadata versions required")
	}
	catalog := NewContentCatalog(pool)
	q := sqlcgen.New(pool)
	const ownerA = "10000000-0000-4000-8000-000000000001"
	const ownerB = "10000000-0000-4000-8000-000000000002"
	const assetA = "20000000-0000-4000-8000-000000000001"
	const assetB = "20000000-0000-4000-8000-000000000002"
	const assetC = "20000000-0000-4000-8000-000000000003"
	if _, err = pool.Exec(ctx, `INSERT INTO asset(id,"ownerId") VALUES($1,$2),($3,$4),($5,$2)`, assetA, ownerA, assetB, ownerB, assetC); err != nil {
		t.Fatal(err)
	}
	session, err := catalog.Lock(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	object, err := session.Publish(ctx, "/owned/content/first", a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = domain.VerifyContentVersion(left, b); err != nil {
		t.Fatal(err)
	}
	for _, input := range []domain.ContentVersionCommit{
		{AssetID: assetA, UserID: ownerA, ContentID: object.ID, Evidence: a},
		{AssetID: assetB, UserID: ownerB, ContentID: object.ID, Evidence: b},
	} {
		if _, err = session.CommitVersion(ctx, input); err != nil {
			t.Fatal(err)
		}
	}
	count, err := q.ContentReferenceCount(ctx, object.ID)
	if err != nil || count != 2 {
		t.Fatal("Cross-user references lost")
	}
	if _, err = session.CommitVersion(ctx, domain.ContentVersionCommit{AssetID: assetB, UserID: ownerA, ContentID: object.ID, ExpectedRevision: 1, Evidence: b}); err == nil {
		t.Fatal("Foreign asset mutation accepted")
	}
	if _, err = session.CommitVersion(ctx, domain.ContentVersionCommit{AssetID: assetA, UserID: ownerA, ContentID: object.ID, Evidence: a}); err != nil {
		t.Fatal("Committed upload retry was not idempotent")
	}
	count, err = q.ContentReferenceCount(ctx, object.ID)
	if err != nil || count != 2 {
		t.Fatal("Upload retry added a reference")
	}
	if _, err = session.CommitVersion(ctx, domain.ContentVersionCommit{AssetID: assetA, UserID: ownerA, ContentID: object.ID, Evidence: b}); err == nil {
		t.Fatal("Stale COW accepted")
	}
	if _, err = session.BeginCollection(ctx, object.ID); err == nil {
		t.Fatal("Referenced content collected")
	}

	// 同一指纹等待可取消；取消不能把仍持会话锁的连接泄漏到连接池。
	short, stop := context.WithTimeout(ctx, 60*time.Millisecond)
	_, err = catalog.Lock(short, a)
	stop()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Lock cancellation failed: %v", err)
	}
	otherEvidence, err := domain.InspectContent([]byte("synthetic changed pixels"))
	if err != nil {
		t.Fatal(err)
	}
	other, err := catalog.Lock(ctx, otherEvidence)
	if err != nil {
		t.Fatal(err)
	}
	newObject, err := other.Publish(ctx, "/owned/content/changed", otherEvidence)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = other.CommitVersion(ctx, domain.ContentVersionCommit{AssetID: assetA, UserID: ownerA, ContentID: newObject.ID, ExpectedRevision: 1, Evidence: otherEvidence}); err != nil {
		t.Fatal(err)
	}
	if err = other.Close(); err != nil {
		t.Fatal(err)
	}
	count, err = q.ContentReferenceCount(ctx, object.ID)
	if err != nil || count != 2 {
		t.Fatal("COW released retained original")
	}
	if _, err = pool.Exec(ctx, `UPDATE asset SET "deletedAt"=now() WHERE id=$1`, assetA); err != nil {
		t.Fatal(err)
	}
	if _, err = session.BeginCollection(ctx, object.ID); err == nil {
		t.Fatal("Trashed version lost its content")
	}
	if _, err = pool.Exec(ctx, `DELETE FROM asset WHERE id=$1`, assetA); err != nil {
		t.Fatal(err)
	}
	count, err = q.ContentReferenceCount(ctx, object.ID)
	if err != nil || count != 1 {
		t.Fatal("Deleting A affected B")
	}
	if _, err = domain.VerifyContentVersion(left, b); err != nil {
		t.Fatal("B recovery changed after deleting A")
	}
	if _, err = pool.Exec(ctx, `DELETE FROM asset WHERE id=$1`, assetB); err != nil {
		t.Fatal(err)
	}
	if _, err = session.BeginCollection(ctx, object.ID); err != nil {
		t.Fatal(err)
	}
	if resumed, cause := session.BeginCollection(ctx, object.ID); cause != nil || resumed != object.Path {
		t.Fatal("Interrupted collection did not resume")
	}
	if _, err = session.CommitVersion(ctx, domain.ContentVersionCommit{AssetID: assetC, UserID: ownerA, ContentID: object.ID, Evidence: a}); err == nil {
		t.Fatal("Deleting object gained a reference")
	}
	if err = session.FinishCollection(ctx, object.ID); err != nil {
		t.Fatal(err)
	}
	if err = session.FinishCollection(ctx, object.ID); err != nil {
		t.Fatal("Collection retry was not idempotent")
	}
	if err = session.Close(); err != nil {
		t.Fatal(err)
	}

	// 多个请求同时命中同一内容：只发布一个对象，每个账号资产得到独立引用。
	var published atomic.Int32
	var workers sync.WaitGroup
	failures := make(chan error, 8)
	for index := 0; index < 8; index++ {
		id := fmt.Sprintf("30000000-0000-4000-8000-%012d", index+1)
		if _, err = pool.Exec(ctx, `INSERT INTO asset(id,"ownerId") VALUES($1,$2)`, id, ownerA); err != nil {
			t.Fatal(err)
		}
		workers.Add(1)
		// 每个协程拥有自己的资产 ID、数据库连接和锁；错误通过有界 channel 返回主测试。
		go func(asset string) {
			defer workers.Done()
			lease, cause := catalog.Lock(ctx, a)
			if cause != nil {
				failures <- cause
				return
			}
			defer lease.Close()
			found, cause := lease.Find(ctx)
			if cause != nil {
				failures <- cause
				return
			}
			if found == nil {
				found, cause = lease.Publish(ctx, "/owned/content/concurrent", a)
				if cause != nil {
					failures <- cause
					return
				}
				published.Add(1)
			}
			_, cause = lease.CommitVersion(ctx, domain.ContentVersionCommit{AssetID: asset, UserID: ownerA, ContentID: found.ID, Evidence: a})
			if cause != nil {
				failures <- cause
			}
		}(id)
	}
	workers.Wait()
	close(failures)
	for cause := range failures {
		t.Error(cause)
	}
	if published.Load() != 1 {
		t.Fatalf("Duplicate publication count: %d", published.Load())
	}
	lease, err := catalog.Lock(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	final, err := lease.Find(ctx)
	if err != nil || final == nil {
		t.Fatal("Concurrent object missing")
	}
	count, err = q.ContentReferenceCount(ctx, final.ID)
	if err != nil || count != 8 {
		t.Fatalf("Concurrent references lost: %d %v", count, err)
	}
	ready, err := q.ContentCatalogReady(ctx, domain.ContentFingerprintVersion)
	if err != nil || ready == nil || *ready {
		t.Fatal("Catalog enabled without legacy inventory")
	}
	verifyContentInventoryDatabase(t, ctx, pool, catalog)
	// 运行实际追加迁移的 down SQL：有引用必须拒绝，显式清空本轮测试对象后才允许回退。
	rollback, err := os.ReadFile(os.Getenv("UNIMICH_CONTENT_TEST_ROLLBACK"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, string(rollback)); err == nil {
		t.Fatal("Migration rollback discarded referenced content")
	}
	if _, err = pool.Exec(ctx, `DELETE FROM asset; DELETE FROM fork_content_object;`); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, string(rollback)); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname='public' AND tablename LIKE 'fork_%'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatal("Empty migration rollback incomplete")
	}
}

// verifyContentInventoryDatabase 使用真实文件和数据库核验全库分页、失败、并发更新及默认关闭门禁。
// t 管理专属目录，ctx/pool/catalog 来自本轮隔离数据库；不触及任何真实资产。
func verifyContentInventoryDatabase(t *testing.T, ctx context.Context, pool *pgxpool.Pool, catalog *ContentCatalog) {
	t.Helper()
	if _, err := pool.Exec(ctx, `CREATE TABLE fork_iphone_source_snapshot("sourceId" uuid,checksum bytea,path text);`); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, `DROP TABLE fork_iphone_source_snapshot`)
	// 超过两页的未核验资产，确保 keyset 扫描不会只检查首个批次。
	if _, err := pool.Exec(ctx, `INSERT INTO asset(id,"ownerId") SELECT md5('content-inventory-'||n)::uuid,md5('content-inventory-owner')::uuid FROM generate_series(1,205) n`); err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	files, err := storage.NewContentFiles(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	data := []byte("synthetic inventory content")
	evidence, err := domain.InspectContent(data)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "source")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	id := "ffffffff-0000-4000-8000-000000000001"
	if _, err = pool.Exec(ctx, `INSERT INTO asset(id,"ownerId","originalPath",checksum) VALUES ($1,$1,$2,$3)`, id, path, evidence.FileSHA1); err != nil {
		t.Fatal(err)
	}
	page, err := catalog.InventorySources(ctx, "ffffffff-0000-4000-8000-000000000000", 100)
	if err != nil || len(page) != 1 || page[0].ID != id {
		t.Fatalf("Inventory source paging failed: %v", err)
	}
	record, err := files.InspectInventory(ctx, page[0])
	if err != nil || record.Failure != "" {
		t.Fatalf("Inventory stable read failed: %v", err)
	}
	if _, err = pool.Exec(ctx, `UPDATE asset SET "updateId"=gen_random_uuid() WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if stored, err := catalog.RecordInventory(ctx, record); err != nil || stored {
		t.Fatal("Changed asset accepted stale inventory")
	}
	if _, err = pool.Exec(ctx, `INSERT INTO asset(id,"ownerId","libraryId","originalPath") VALUES ('ffffffff-0000-4000-8000-000000000002',$1,$1,$2)`, id, path); err != nil {
		t.Fatal(err)
	}
	var total int64
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM asset`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	summary, err := application.NewContentInventory(catalog, files).Run(ctx)
	// 前序并发测试的八个 current 引用已提交；它们不属于尚未覆盖的旧存量。
	if err != nil || summary.Scanned != total || summary.Verified != 2 || summary.Failed != total-2 || summary.Pending != total-10 {
		t.Fatalf("Inventory coverage differs: %+v %v", summary, err)
	}
	if _, err = pool.Exec(ctx, `UPDATE asset SET "updateId"=gen_random_uuid() WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if pending, err := catalog.InventoryPendingCount(ctx); err != nil || pending != total-9 {
		t.Fatal("Updated inventory was treated as verified")
	}
	if _, err = pool.Exec(ctx, `INSERT INTO fork_content_catalog("fingerprintVersion",ready,"verifiedAt") VALUES (1,true,now())`); err != nil {
		t.Fatal(err)
	}
	if ready, err := sqlcgen.New(pool).ContentCatalogReady(ctx, 1); err != nil || ready == nil || *ready {
		t.Fatal("Ready flag bypassed incomplete legacy coverage")
	}
}

// contentDatabasePair 从 harness 提供的冻结合成 JPEG 夹具读取两个独立元数据版本，t 负责报告失败。
func contentDatabasePair(t *testing.T) ([]byte, []byte) {
	t.Helper()
	raw, err := os.ReadFile(os.Getenv("UNIMICH_CONTENT_TEST_FIXTURE"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct{ Source, Restored, Error string }
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, item := range fixture.Cases {
		if item.Error != "" || item.Restored == "" {
			continue
		}
		a, err := base64.StdEncoding.DecodeString(item.Source)
		if err != nil {
			t.Fatal(err)
		}
		b, err := base64.StdEncoding.DecodeString(item.Restored)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a, b) {
			return a, b
		}
	}
	t.Fatal("Independent metadata fixture missing")
	return nil, nil
}
