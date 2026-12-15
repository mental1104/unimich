package postgres

import (
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/domain"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestTimelineExclusionMonths(t *testing.T) {
	address := os.Getenv("UNIMICH_TIMELINE_TEST_URL")
	if address == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	cfg, e := pgxpool.ParseConfig(address)
	if e != nil {
		t.Fatal(e)
	}
	cfg.MaxConns = 1
	pool, e := pgxpool.NewWithConfig(t.Context(), cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	ctx := t.Context()
	schema := "timeline_exclusions_" + strings.ReplaceAll(domain.NewFutoUUID(), "-", "")
	if _, e = pool.Exec(ctx, "CREATE SCHEMA "+schema); e != nil {
		t.Fatal(e)
	}
	defer pool.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	if _, e = pool.Exec(ctx, "SET search_path="+schema+",public"); e != nil {
		t.Fatal(e)
	}
	_, e = pool.Exec(ctx, `CREATE TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid,type text default 'IMAGE',visibility text DEFAULT 'timeline',status text DEFAULT 'active',"deletedAt" timestamptz,"isFavorite" boolean DEFAULT false,"livePhotoVideoId" uuid,"stackId" uuid,duration integer,"localDateTime" timestamptz,"fileCreatedAt" timestamptz,"createdAt" timestamptz,"originalFileName" text DEFAULT 'synthetic',thumbhash bytea,width integer DEFAULT 1920,height integer DEFAULT 1080);
 CREATE TABLE asset_exif("assetId" uuid PRIMARY KEY,"projectionType" text,city text,country text,latitude double precision,longitude double precision,"fileSizeInByte" bigint);
 CREATE TABLE stack(id uuid PRIMARY KEY,"primaryAssetId" uuid);
 CREATE TABLE album(id uuid,"deletedAt" timestamptz);CREATE TABLE album_asset("albumId" uuid,"assetId" uuid);CREATE TABLE album_user("albumId" uuid,"userId" uuid);
 INSERT INTO asset(id,"ownerId","localDateTime","fileCreatedAt","createdAt") SELECT md5(i::text)::uuid,md5('owner')::uuid,'2020-01-01+00'::timestamptz+(i-1)*interval '15 days','2020-01-01+00'::timestamptz+(i-1)*interval '15 days','2020-01-01+00'::timestamptz+(i-1)*interval '15 days' FROM generate_series(1,8) i;
 INSERT INTO asset_exif("assetId",city) VALUES(md5('2')::uuid,'skip'),(md5('3')::uuid,'keep');
 INSERT INTO album VALUES(md5('exclude')::uuid,NULL),(md5('private')::uuid,NULL),(md5('deleted')::uuid,now());
 INSERT INTO album_user VALUES(md5('exclude')::uuid,md5('owner')::uuid),(md5('deleted')::uuid,md5('owner')::uuid);
 INSERT INTO album_asset VALUES(md5('exclude')::uuid,md5('4')::uuid),(md5('exclude')::uuid,NULL),(md5('private')::uuid,md5('1')::uuid),(md5('deleted')::uuid,md5('3')::uuid);`)
	if e != nil {
		t.Fatal(e)
	}
	id := func(s string) string {
		var v string
		if e := pool.QueryRow(ctx, "SELECT md5($1)::uuid::text", s).Scan(&v); e != nil {
			t.Fatal(e)
		}
		return v
	}
	owner := id("owner")
	actor := domain.Actor{User: domain.User{ID: owner}}
	store := &MediaStore{pool: pool}
	var before string
	if e = pool.QueryRow(ctx, "SHOW jit").Scan(&before); e != nil {
		t.Fatal(e)
	}
	for _, zone := range []string{"UTC", "Asia/Shanghai", "America/Los_Angeles"} {
		if _, e = pool.Exec(ctx, "SELECT set_config('TimeZone',$1,false)", zone); e != nil {
			t.Fatal(e)
		}
		for _, order := range []string{"asc", "desc"} {
			for _, by := range []string{"", "createdAt"} {
				q := domain.TimelineQuery{Visibility: "timeline", ScopeUsers: []string{owner}, Stacked: true, Order: order, OrderBy: by, Exclusions: &domain.CollectionSearch{AlbumIDs: []string{id("exclude"), id("private"), id("deleted")}, ExcludedIDs: []string{id("8")}, Structured: []domain.StructuredSearch{{Filter: domain.SearchBranch{Conditions: []domain.SearchCondition{{Field: "city", Operator: "eq", Value: domain.SearchValue{Text: "skip"}}}}}}}}
				buckets, e := store.TimelineBuckets(ctx, actor, q)
				if e != nil {
					t.Fatal(e)
				}
				var got []string
				for _, b := range buckets {
					raw, e := store.TimelineBucket(ctx, actor, q, b.Bucket)
					if e != nil {
						t.Fatal(e)
					}
					var items struct{ ID []string }
					if e = json.Unmarshal(raw, &items); e != nil {
						t.Fatal(e)
					}
					if int64(len(items.ID)) != b.Count {
						t.Fatal("count mismatch")
					}
					got = append(got, items.ID...)
				}
				want := []string{id("1"), id("3"), id("5"), id("6"), id("7")}
				if order == "desc" {
					for i, j := 0, len(want)-1; i < j; i, j = i+1, j-1 {
						want[i], want[j] = want[j], want[i]
					}
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("%s %s %s: %v", zone, order, by, got)
				}
				var after string
				if e = pool.QueryRow(ctx, "SHOW jit").Scan(&after); e != nil || after != before {
					t.Fatal("connection JIT setting leaked", e)
				}
			}
		}
	}
	// 未评级包括缺行、NULL 和显式零分。可见人脸被排除，隐藏人脸不影响时间线。
	_, e = pool.Exec(ctx, `ALTER TABLE asset_exif ADD COLUMN rating smallint;
UPDATE asset_exif SET rating=0 WHERE city='skip';
INSERT INTO asset_exif("assetId",rating) VALUES(md5('4')::uuid,3);
CREATE TABLE asset_face("assetId" uuid,"personGroupId" uuid,"isVisible" boolean,"deletedAt" timestamptz);
INSERT INTO asset_face VALUES(md5('5')::uuid,md5('person')::uuid,true,NULL),(md5('6')::uuid,md5('person')::uuid,false,NULL);
UPDATE asset SET "ownerId"=md5('other')::uuid WHERE id IN(md5('7')::uuid, md5('8')::uuid);
INSERT INTO album_asset VALUES(md5('exclude')::uuid,md5('7')::uuid);`)
	if e != nil {
		t.Fatal(e)
	}
	people := domain.SearchCondition{Field: "personIds", Operator: "any", Value: domain.SearchValue{Kind: domain.SearchTexts, Texts: []string{id("person")}}}
	q := domain.TimelineQuery{Visibility: "timeline", AssetType: "IMAGE", ScopeUsers: []string{owner}, SharedAlbums: true, Stacked: true, Order: "asc", Exclusions: &domain.CollectionSearch{Structured: []domain.StructuredSearch{{Filter: domain.SearchBranch{Conditions: []domain.SearchCondition{people}}}}}}
	for _, tc := range []struct {
		ratings []int32
		want    []string
	}{
		{nil, []string{"1", "2", "3", "4", "6", "7"}},
		{[]int32{0}, []string{"1", "2", "3", "6", "7"}},
		{[]int32{3}, []string{"4"}},
	} {
		q.Ratings = tc.ratings
		buckets, err := store.TimelineBuckets(ctx, actor, q)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, b := range buckets {
			raw, err := store.TimelineBucket(ctx, actor, q, b.Bucket)
			if err != nil {
				t.Fatal(err)
			}
			var items struct{ ID []string }
			if err = json.Unmarshal(raw, &items); err != nil || int64(len(items.ID)) != b.Count {
				t.Fatal("monthly count mismatch", err)
			}
			got = append(got, items.ID...)
		}
		var want []string
		for _, n := range tc.want {
			want = append(want, id(n))
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ratings %v: got %v, want %v", tc.ratings, got, want)
		}
	}
}
