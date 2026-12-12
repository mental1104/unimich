package postgres

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMobileChanges(t *testing.T) {
	dsn := os.Getenv("MOBILE_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL with immich_uuid_v7")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, `
 CREATE TEMP TABLE asset(id uuid, "ownerId" uuid, "updateId" uuid, "localDateTime" timestamptz);
 CREATE TEMP TABLE asset_exif("assetId" uuid, "updateId" uuid);
 CREATE TEMP TABLE asset_audit("assetId" uuid, "ownerId" uuid, id uuid);
 INSERT INTO asset VALUES(gen_random_uuid(),gen_random_uuid(),public.immich_uuid_v7(now()-interval '3 seconds'),'2019-06-01 00:00:00+00');
 INSERT INTO asset_exif SELECT id,public.immich_uuid_v7(now()-interval '2 seconds') FROM asset;
 INSERT INTO asset_audit SELECT gen_random_uuid(),"ownerId",public.immich_uuid_v7(now()-interval '1 second') FROM asset;`)
	if err != nil {
		t.Fatal(err)
	}
	store := MediaStore{pool: pool}
	rows, _, err := store.MobileChanges(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].Month != "2019-06" || rows[0].ID != rows[1].ID || rows[1].Month != "2019-06" || rows[2].Month != "" || rows[0].Owner != rows[2].Owner {
		t.Fatalf("unexpected changes: %+v", rows)
	}
	next, _, err := store.MobileChanges(ctx, rows[1].Revision)
	if err != nil || len(next) != 1 || next[0] != rows[2] {
		t.Fatalf("cursor: %+v %v", next, err)
	}
}
