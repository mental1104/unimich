package postgres

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/jobqueue"
	"github.com/mental1104/immich/server/internal/domain"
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

func TestAlbumMediaRedis(t *testing.T) {
	if os.Getenv("UNIMICH_ALBUM_COUNT_TEST") != "isolated" {
		t.Skip("dedicated PostgreSQL and Valkey required")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, "postgres://postgres@127.0.0.1/album_test?sslmode=disable&pool_max_conns=1")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(sql string) {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TEMP TABLE asset(id int,"updateId" int,"ownerId" uuid, type text,visibility text,"deletedAt" timestamptz);
 CREATE TEMP TABLE asset_exif("assetId" int primary key,"updateId" int);
 CREATE TEMP TABLE partner("sharedWithId" uuid,"sharedById" uuid,"inTimeline" boolean);
 CREATE TEMP TABLE "user"(id uuid,"deletedAt" timestamptz);
 CREATE TEMP TABLE asset_face();CREATE TEMP TABLE asset_file();CREATE TEMP TABLE tag_asset();
 CREATE TEMP TABLE tag_closure();CREATE TEMP TABLE album_asset();CREATE TEMP TABLE ocr_search();
 CREATE TEMP TABLE person();CREATE TEMP TABLE person_group();
 CREATE INDEX ON asset("updateId");
 INSERT INTO asset SELECT i,i,'00000000-0000-4000-8000-000000000001','IMAGE','timeline',NULL FROM generate_series(1,100000) AS i;
 INSERT INTO asset VALUES(100001,100001,'00000000-0000-4000-8000-000000000001','VIDEO','timeline',NULL);`)
	cache := jobqueue.NewSearchCache("127.0.0.1:6379", "", "", 0)
	defer cache.Close()
	s := MediaStore{pool: pool, AlbumCounts: cache}
	const owner = "00000000-0000-4000-8000-000000000001"
	filters := []domain.AlbumMediaFilter{
		{Legacy: &domain.MetadataSearch{Visibility: "timeline"}},
		{Legacy: &domain.MetadataSearch{Terms: []domain.SearchTerm{{Field: "type", Text: "IMAGE"}}}},
		{Structured: &domain.StructuredSearch{Filter: domain.SearchBranch{Conditions: []domain.SearchCondition{{Field: "type", Operator: "eq", Value: domain.SearchValue{Kind: domain.SearchText, Text: "VIDEO"}}}}}},
		{},
	}
	check := func(user string, want domain.AlbumMedia) {
		start := time.Now()
		got, err := s.SearchAlbumMedia(ctx, user, false, filters)
		if err != nil || len(got) != 4 || got[0] == nil || *got[0] != want || got[1] == nil || got[1].Image != want.Image || got[1].Video || got[2] == nil || got[2].Image || got[2].Video != want.Video || got[3] != nil {
			t.Fatalf("unexpected media flags %v %v", got, err)
		}
		t.Log(time.Since(start))
	}
	both := domain.AlbumMedia{Image: true, Video: true}
	check(owner, both)
	check(owner, both)
	b, err := s.albumMediaConditions(ctx, owner, false, filters[0])
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := cache.ReadAlbumCount(ctx, "media:v1:"+albumCountKey(owner, s.albumCountRevision(ctx, owner), b)); !ok || n != 3 {
		t.Fatal("missing flags")
	}
	check("00000000-0000-4000-8000-000000000002", domain.AlbumMedia{})
	exec(`UPDATE asset SET type='IMAGE',"updateId"=100002 WHERE id=100001`)
	check(owner, domain.AlbumMedia{Image: true})
	_ = cache.Close()
	check(owner, domain.AlbumMedia{Image: true})
}
