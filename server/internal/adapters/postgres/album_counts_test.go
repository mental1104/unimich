package postgres

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
)

func TestAlbumCountKey(t *testing.T) {
	b := searchSQL{conditions: []string{"asset.id=$1"}, args: []any{1}}
	key := albumCountKey("a", "r", b)
	if len(key) != 64 || key != albumCountKey("a", "r", b) || key == albumCountKey("b", "r", b) || key == albumCountKey("a", "s", b) {
		t.Fatal("invalid cache identity")
	}
	b.args[0] = 2
	if key == albumCountKey("a", "r", b) {
		t.Fatal("parameter collision")
	}
	b.args[0] = 1
	b.conditions[0] = "asset.id!=$1"
	if key == albumCountKey("a", "r", b) {
		t.Fatal("predicate collision")
	}
}

// 仅在独立回环测试容器中运行。所有关系使用临时表。
func TestAlbumCountRedis(t *testing.T) {
	if os.Getenv("UNIMICH_ALBUM_COUNT_TEST") != "isolated" {
		t.Skip("dedicated PostgreSQL and Valkey required")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, "postgres://postgres@127.0.0.1/album_test?sslmode=disable&pool_max_conns=1")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(sql string) {
		t.Helper()
		if _, e := pool.Exec(ctx, sql); e != nil {
			t.Fatal(e)
		}
	}
	exec(`CREATE TEMP TABLE asset(id int, "updateId" int);
 CREATE TEMP TABLE asset_exif("assetId" int, "updateId" int);
 CREATE TEMP TABLE partner("sharedWithId" text, "inTimeline" boolean);
 CREATE TEMP TABLE asset_face();CREATE TEMP TABLE asset_file();CREATE TEMP TABLE tag_asset();
 CREATE TEMP TABLE tag_closure();CREATE TEMP TABLE album_asset();CREATE TEMP TABLE ocr_search();
 CREATE TEMP TABLE person();CREATE TEMP TABLE person_group();
 CREATE INDEX ON asset("updateId");
 INSERT INTO asset SELECT i,i FROM generate_series(1,100000) AS i;
 CREATE TEMP SEQUENCE evaluations;`)
	cache := jobqueue.NewSearchCache("127.0.0.1:6379", "", "", 0)
	defer cache.Close()
	s := MediaStore{pool: pool, AlbumCounts: cache}
	b := searchSQL{conditions: []string{"asset.id <= $1 AND nextval('evaluations')>0"}, args: []any{100001}}
	check := func(want, eval int64, on bool) {
		t.Helper()
		start := time.Now()
		n, e := s.albumSearchCount(ctx, "owner", b, on)
		elapsed := time.Since(start)
		var calls int64
		if err := pool.QueryRow(ctx, "SELECT last_value FROM evaluations").Scan(&calls); err != nil {
			t.Fatal(err)
		}
		if e != nil || n != want || calls != eval {
			t.Fatalf("total=%d calls=%d err=%v", n, calls, e)
		}
		t.Logf("total=%d evaluations=%d elapsed=%v", n, calls, elapsed)
	}
	check(100000, 100000, true)
	check(100000, 100000, true)
	check(100000, 200000, false)
	exec("INSERT INTO asset VALUES(100001,100001)")
	check(100001, 300001, true)
	check(100001, 300001, true)
	exec("INSERT INTO partner VALUES('owner',true)")
	check(100001, 400002, true)
	exec("DELETE FROM partner")
	b.args[0] = 1
	check(1, 400003, true)
	_ = cache.Close()
	check(1, 400004, true)
}
