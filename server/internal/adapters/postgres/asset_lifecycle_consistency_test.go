package postgres

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
)

// TestTrashLifecycleOwnedDatabase 在专属空库验证历史删除标记可恢复/清空，但离线、归属和永久删除边界不变。
// t 只访问显式 loopback 测试 URL；普通 go test 跳过，不读取或修复生产数据。
func TestTrashLifecycleOwnedDatabase(t *testing.T) {
	address := os.Getenv("UNIMICH_CONTENT_TEST_URL")
	if address == "" {
		t.Skip("Owned lifecycle PostgreSQL harness required")
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() != "127.0.0.1" || !strings.HasPrefix(u.Path, "/unimich_content_test_") {
		t.Fatal("Owned lifecycle database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var tables int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname='public'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatal("Empty lifecycle database required")
	}
	if _, err = pool.Exec(ctx, `CREATE TYPE assets_status_enum AS ENUM('active','trashed','deleted');
CREATE TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid,visibility text DEFAULT 'timeline',status assets_status_enum,"deletedAt" timestamptz,"isOffline" boolean DEFAULT false);
INSERT INTO asset VALUES
('00000000-0000-4000-8000-000000000001','10000000-0000-4000-8000-000000000001','timeline','trashed','1970-01-02',false),
('00000000-0000-4000-8000-000000000002','10000000-0000-4000-8000-000000000001','timeline','active','1970-01-02',true),
('00000000-0000-4000-8000-000000000003','10000000-0000-4000-8000-000000000001','timeline','active',NULL,false),
('00000000-0000-4000-8000-000000000004','10000000-0000-4000-8000-000000000001','timeline','deleted','1970-01-02',false),
('00000000-0000-4000-8000-000000000005','20000000-0000-4000-8000-000000000001','timeline','active','1970-01-02',true);`); err != nil {
		t.Fatal(err)
	}
	store := &MediaStore{pool: pool, q: sqlcgen.New(pool)}
	const owner = "10000000-0000-4000-8000-000000000001"
	const legacy = "00000000-0000-4000-8000-000000000002"
	// 选中恢复只清理本人的历史删除标记；活动文件、待永久删除项及他人记录不纳入更新计数。
	count, err := store.RestoreAssets(ctx, owner, []string{legacy, "00000000-0000-4000-8000-000000000003", "00000000-0000-4000-8000-000000000004", "00000000-0000-4000-8000-000000000005"})
	if err != nil || count != 1 {
		t.Fatal("Selected legacy restore did not respect state and owner")
	}
	var active, offline bool
	if err = pool.QueryRow(ctx, `SELECT status='active' AND "deletedAt" IS NULL,"isOffline" FROM asset WHERE id=$1`, legacy).Scan(&active, &offline); err != nil || !active || !offline {
		t.Fatal("Restore forged file availability")
	}
	// 整个回收站恢复同时处理新旧两类标记，不复活永久删除项。
	if _, err = pool.Exec(ctx, `UPDATE asset SET "deletedAt"='1970-01-02' WHERE id=$1`, legacy); err != nil {
		t.Fatal(err)
	}
	if count, err = store.RestoreTrash(ctx, owner); err != nil || count != 2 {
		t.Fatal("Restore-all omitted legacy trash")
	}
	// 重新构造本人两个可见回收站项，清空只标记这两项，不动在线或其他用户记录。
	if _, err = pool.Exec(ctx, `UPDATE asset SET "deletedAt"='1970-01-02',status=CASE WHEN id=$1 THEN 'active'::assets_status_enum ELSE 'trashed'::assets_status_enum END WHERE id IN($1,'00000000-0000-4000-8000-000000000001')`, legacy); err != nil {
		t.Fatal(err)
	}
	if count, err = store.EmptyTrash(ctx, owner); err != nil || count != 2 {
		t.Fatal("Empty-trash omitted legacy trash")
	}
	if count, err = store.EmptyTrash(ctx, owner); err != nil || count != 0 {
		t.Fatal("Repeated empty-trash changed rows")
	}
	var preserved bool
	if err = pool.QueryRow(ctx, `SELECT
(SELECT status='active' AND "deletedAt" IS NULL FROM asset WHERE id='00000000-0000-4000-8000-000000000003') AND
(SELECT status='active' AND "deletedAt" IS NOT NULL AND "isOffline" FROM asset WHERE id='00000000-0000-4000-8000-000000000005') AND
(SELECT status='deleted' AND "isOffline" FROM asset WHERE id=$1)`, legacy).Scan(&preserved); err != nil || !preserved {
		t.Fatal("Trash state or owner boundary changed")
	}
}
