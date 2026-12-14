package postgres

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
)

// 隔离库中与原查询逐页比较，包含 NULL EXIF、归档、已删除、伙伴共享及两类排除规则。
func TestRandomExclusionPages(t *testing.T) {
	address := os.Getenv("UNIMICH_COLLECTION_TEST_URL")
	if address == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, `
 CREATE TEMP TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid,visibility text default 'timeline',"deletedAt" timestamptz,type text default 'IMAGE');
 CREATE TEMP TABLE asset_exif("assetId" uuid PRIMARY KEY,city text,rating int);
 CREATE TEMP TABLE partner("sharedById" uuid,"sharedWithId" uuid,"inTimeline" bool);
 CREATE TEMP TABLE "user"(id uuid,"deletedAt" timestamptz);
 CREATE TEMP TABLE album(id uuid,"deletedAt" timestamptz);
 CREATE TEMP TABLE album_asset("albumId" uuid,"assetId" uuid);
 CREATE TEMP TABLE album_user("albumId" uuid,"userId" uuid);
 INSERT INTO "user" VALUES(md5('viewer')::uuid,NULL),(md5('partner')::uuid,NULL);
 INSERT INTO partner VALUES(md5('partner')::uuid,md5('viewer')::uuid,true);
 INSERT INTO asset SELECT md5(i::text)::uuid,
 CASE WHEN i%11=0 THEN md5('foreign')::uuid WHEN i%7=0 THEN md5('partner')::uuid ELSE md5('viewer')::uuid END,
 CASE WHEN i%13=0 THEN 'archive' WHEN i%17=0 THEN 'locked' ELSE 'timeline' END,
 CASE WHEN i%19=0 THEN now() ELSE NULL END,CASE WHEN i%3=0 THEN 'VIDEO' ELSE 'IMAGE' END
 FROM generate_series(1,260) i;
 INSERT INTO asset_exif SELECT md5(i::text)::uuid, CASE WHEN i%4=0 THEN 'excluded' ELSE NULL END,CASE WHEN i%5=0 THEN 1 ELSE NULL END FROM generate_series(1,260) i WHERE i%6<>0;
 INSERT INTO album VALUES(md5('album')::uuid,NULL),(md5('private')::uuid,NULL),(md5('deleted')::uuid,now());
 INSERT INTO album_user VALUES(md5('album')::uuid,md5('viewer')::uuid),(md5('deleted')::uuid,md5('viewer')::uuid);
 INSERT INTO album_asset SELECT md5('album')::uuid,md5(i::text)::uuid FROM generate_series(1,260) i WHERE i%9=0;
 INSERT INTO album_asset VALUES(md5('private')::uuid,md5('1')::uuid),(md5('deleted')::uuid,md5('2')::uuid);
 `)
	if err != nil {
		t.Fatal(err)
	}
	id := func(n string) string {
		var v string
		if e := conn.QueryRow(ctx, "SELECT md5($1)::uuid::text", n).Scan(&v); e != nil {
			t.Fatal(e)
		}
		return v
	}
	viewer := id("viewer")
	condition := domain.SearchCondition{Field: "city", Operator: "eq", Value: domain.SearchValue{Text: "excluded"}}
	for _, legacy := range []bool{false, true} {
		exclusions := &domain.CollectionSearch{AlbumIDs: []string{id("album"), id("private"), id("deleted")}, ExcludedIDs: []string{id("3")}}
		if legacy {
			exclusions.Legacy = []domain.MetadataSearch{{WithEXIF: true, Terms: []domain.SearchTerm{{Field: "city", Values: []string{"excluded"}}}}}
		} else {
			exclusions.Structured = []domain.StructuredSearch{{Filter: domain.SearchBranch{Conditions: []domain.SearchCondition{condition}}}}
		}
		for _, seed := range []uint32{0, 42, 4294967295} {
			for _, ratings := range [][]int32{nil, {0}, {0, 1}} {
				q := domain.MetadataSearch{Visibility: "timeline", Size: 17, Ratings: ratings, Shuffle: &domain.ShuffleCursor{Seed: seed}, Exclusions: exclusions}
				seen := map[string]bool{}
				for page := 0; ; page++ {
					if page > 20 {
						t.Fatal("pagination did not terminate")
					}
					old, e := legacySearchConditions(viewer, false, q, true)
					if e != nil {
						t.Fatal(e)
					}
					if e = old.excludeAlbums(viewer, q.Exclusions); e != nil {
						t.Fatal(e)
					}
					old.filterRandomRatings(q.Ratings)
					order := old.shuffleOrder(q.Shuffle)
					reference := `SELECT asset.id::text FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE ` + strings.Join(old.conditions, " AND ") + " ORDER BY " + order + " LIMIT " + old.bind(q.Size)
					run := func(sql string, args []any) []string {
						rows, e := conn.Query(ctx, sql, args...)
						if e != nil {
							t.Fatal(e)
						}
						v, e := pgx.CollectRows(rows, pgx.RowTo[string])
						if e != nil {
							t.Fatal(e)
						}
						return v
					}
					want := run(reference, old.args)
					sql, args, e := randomSampleSQL(viewer, false, q)
					if e != nil {
						t.Fatal(e)
					}
					got := run(sql, args)
					if !reflect.DeepEqual(want, got) {
						t.Fatalf("seed %d page %d legacy %v: %v vs %v", seed, page, legacy, want, got)
					}
					for _, v := range got {
						if seen[v] {
							t.Fatal("duplicate across pages")
						}
						seen[v] = true
					}
					if len(got) < int(q.Size) {
						break
					}
					q.Shuffle = &domain.ShuffleCursor{Seed: seed, After: got[len(got)-1]}
				}
				if len(seen) < 60 {
					t.Fatal("fixture must cover multiple pages")
				}
			}
		}
	}
	// 无智能规则、旧版无种子请求也须保留原有查询分支。
	for _, shuffle := range []*domain.ShuffleCursor{nil, {Seed: 7}} {
		q := domain.MetadataSearch{Visibility: "timeline", Size: 60, Shuffle: shuffle}
		sql, _, e := randomSampleSQL(viewer, false, q)
		if e != nil || strings.Contains(sql, "candidates") {
			t.Fatal("unexpected candidate boundary")
		}
	}
}
