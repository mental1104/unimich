package postgres

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"os"
	"testing"
)

// 只使用测试容器内的 Unix socket 和一次性空库，不接受外部连接串。
func TestCropStackLifecycle(t *testing.T) {
	if os.Getenv("UNIMICH_CROP_TEST") != "isolated" {
		t.Skip("requires disposable postgres container")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, "host=/var/run/postgresql user=postgres dbname=reframe_test")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	const owner = "00000000-0000-4000-8000-000000000001"
	const stack = "00000000-0000-4000-8000-000000000002"
	const original = "00000000-0000-4000-8000-000000000003"
	const crop = "00000000-0000-8000-8000-000000000004"
	_, err = pool.Exec(ctx, `CREATE TYPE assets_status_enum AS ENUM ('trashed','deleted');
 CREATE TABLE stack(id uuid PRIMARY KEY,"ownerId" uuid,"primaryAssetId" uuid);
 CREATE TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid,"stackId" uuid,"createdAt" timestamptz DEFAULT now(),"deletedAt" timestamptz,status assets_status_enum,visibility text DEFAULT 'timeline',type text DEFAULT 'IMAGE',"isOffline" bool DEFAULT false);
 CREATE TABLE fork_photo_edit_version(id uuid PRIMARY KEY,"ownerId" uuid,"assetId" uuid,"committedAt" timestamptz DEFAULT now())`)
	if err != nil {
		t.Fatal(err)
	}
	for i, sql := range []string{`INSERT INTO stack VALUES($1,$2,$3)`, `INSERT INTO asset(id,"ownerId","stackId") VALUES($3,$2,$1),($4,$2,$1)`, `INSERT INTO fork_photo_edit_version(id,"ownerId","assetId") SELECT $4,$2,$3 WHERE $1::uuid IS NOT NULL`} {
		args := []any{stack, owner, original, crop}
		if i == 0 {
			args = args[:3]
		}
		if _, err = pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	s := MediaStore{pool: pool, q: sqlcgen.New(pool)}
	groups, err := s.PhotoVersionStacks(ctx, owner, []string{stack})
	if err != nil || len(groups) != 1 || groups[0] != stack {
		t.Fatal(groups, err)
	}
	if err = s.TrashAssets(ctx, owner, []string{original}, false); err != nil {
		t.Fatal(err)
	}
	var cover string
	if err = pool.QueryRow(ctx, `SELECT "primaryAssetId"::text FROM stack JOIN asset ON asset.id="primaryAssetId" WHERE "deletedAt" IS NULL`).Scan(&cover); err != nil || cover != crop {
		t.Fatal(cover, err)
	}
}
