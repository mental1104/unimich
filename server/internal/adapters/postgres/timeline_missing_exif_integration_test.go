package postgres

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/domain"
)

// 仅自有隔离库：缺EXIF的合法资源必须与月计数一致，不能遗漏或放宽owner/visibility过滤。
func TestTimelineMissingExifOwnedDatabase(t *testing.T) {
	address := os.Getenv("UNIMICH_TIMELINE_TEST_URL")
	if address == "" {
		t.Skip("Owned PostgreSQL harness required")
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() != "127.0.0.1" || !strings.HasPrefix(u.Path, "/unimich_timeline_test_") {
		t.Fatal("Owned database required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(address)
	if err != nil {
		t.Fatal(err)
	}
	schema := "timeline_" + strings.ReplaceAll(domain.NewFutoUUID(), "-", "")
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err = pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, e := pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); e != nil {
			t.Error(e)
		}
	}()
	_, err = pool.Exec(ctx, `CREATE TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid,type text,visibility text DEFAULT 'timeline',status text DEFAULT 'active',"deletedAt" timestamptz,"isFavorite" boolean DEFAULT false,"livePhotoVideoId" uuid,"stackId" uuid,duration integer,"localDateTime" timestamptz DEFAULT '2020-01-02T03:04:05Z',"fileCreatedAt" timestamptz DEFAULT '2020-01-02T03:04:05Z',"createdAt" timestamptz DEFAULT '2020-01-03T03:04:05Z',"originalFileName" text DEFAULT 'synthetic',thumbhash bytea,width integer DEFAULT 1920,height integer DEFAULT 1080);
CREATE TABLE asset_exif("assetId" uuid PRIMARY KEY,"projectionType" text,city text,country text,latitude double precision,longitude double precision,"fileSizeInByte" bigint);
CREATE TABLE stack(id uuid PRIMARY KEY,"primaryAssetId" uuid);`)
	if err != nil {
		t.Fatal(err)
	}
	owner, other, photo, video, archive, hidden, trashed, foreign := domain.NewFutoUUID(), domain.NewFutoUUID(), domain.NewFutoUUID(), domain.NewFutoUUID(), domain.NewFutoUUID(), domain.NewFutoUUID(), domain.NewFutoUUID(), domain.NewFutoUUID()
	_, err = pool.Exec(ctx, `INSERT INTO asset(id,"ownerId",type,visibility,"deletedAt","isFavorite")VALUES($1,$2,'IMAGE','timeline',NULL,false),($3,$2,'VIDEO','timeline',NULL,true),($4,$2,'IMAGE','archive',NULL,false),($5,$2,'IMAGE','hidden',NULL,false),($6,$2,'VIDEO','timeline',now(),false),($7,$8,'IMAGE','timeline',NULL,false)`, photo, owner, video, archive, hidden, trashed, foreign, other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO asset_exif("assetId",city)VALUES($1,'synthetic')`, photo); err != nil {
		t.Fatal(err)
	}
	for _, edge := range []struct{ id, instant string }{{photo, "2020-01-01T00:00:01Z"}, {video, "2020-01-31T23:59:59Z"}} {
		if _, err = pool.Exec(ctx, `UPDATE asset SET "localDateTime"=$2::timestamptz,"fileCreatedAt"=$2::timestamptz WHERE id=$1::uuid`, edge.id, edge.instant); err != nil {
			t.Fatal(err)
		}
	}
	store := &MediaStore{pool: pool}
	actor := domain.Actor{User: domain.User{ID: owner}}
	for _, ids := range [][]string{nil, {video, foreign, archive}} {
		raw, e := store.TimelineBucket(ctx, actor, domain.TimelineQuery{Random: true, SelectedIDs: ids, Visibility: "timeline", ScopeUsers: []string{owner}}, "random")
		var got struct{ ID []string }
		if e != nil || json.Unmarshal(raw, &got) != nil || (ids == nil && len(got.ID) != 2) || (ids != nil && (len(got.ID) != 1 || got.ID[0] != video)) {
			t.Fatalf("random scope: %v %v", got.ID, e)
		}
	}
	for _, zone := range []string{"UTC", "Asia/Shanghai", "America/Los_Angeles"} {
		t.Run(zone, func(t *testing.T) {
			if _, e := pool.Exec(ctx, `SELECT set_config('TimeZone',$1,false)`, zone); e != nil {
				t.Fatal(e)
			}
			for _, tc := range []struct {
				name string
				q    domain.TimelineQuery
				ids  []string
			}{
				{"default", domain.TimelineQuery{ScopeUsers: []string{owner}}, []string{photo, video, archive}},
				{"upload month", domain.TimelineQuery{ScopeUsers: []string{owner}, OrderBy: "createdAt"}, []string{photo, video, archive}},
				{"stacked nullable metadata", domain.TimelineQuery{ScopeUsers: []string{owner}, Stacked: true, Coordinates: true, Visibility: "timeline"}, []string{photo, video}},
				{"video without metadata", domain.TimelineQuery{ScopeUsers: []string{owner}, AssetType: "VIDEO", MetadataHidden: true}, []string{video}},
				{"trash without metadata", domain.TimelineQuery{ScopeUsers: []string{owner}, Trashed: true}, []string{trashed}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					buckets, e := store.TimelineBuckets(ctx, actor, tc.q)
					if e != nil {
						t.Fatal(e)
					}
					if len(buckets) != 1 || buckets[0].Count != int64(len(tc.ids)) {
						t.Fatalf("Unexpected bucket count: %+v", buckets)
					}
					if buckets[0].Bucket != "2020-01-01" {
						t.Fatal("UTC month boundary shifted with session timezone")
					}
					for _, bucketID := range []string{buckets[0].Bucket, buckets[0].Bucket + "T00:00:00Z"} {
						raw, e := store.TimelineBucket(ctx, actor, tc.q, bucketID)
						if e != nil {
							t.Fatal(e)
						}
						var result struct {
							IDs        []string  `json:"id"`
							Projection []any     `json:"projectionType"`
							Ratio      []float64 `json:"ratio"`
						}
						if e = json.Unmarshal(raw, &result); e != nil {
							t.Fatal(e)
						}
						found := map[string]bool{}
						for _, id := range result.IDs {
							found[id] = true
						}
						if len(result.IDs) != len(tc.ids) {
							t.Fatalf("Summary has %d assets, detail has %d", buckets[0].Count, len(result.IDs))
						}
						for _, id := range tc.ids {
							if !found[id] {
								t.Fatal("Authorized asset missing from detail")
							}
						}
						if len(result.Projection) != len(tc.ids) || len(result.Ratio) != len(tc.ids) {
							t.Fatal("Parallel arrays lost alignment")
						}
					}
				})
			}
		})
	}

	if _, err = pool.Exec(ctx, `CREATE TABLE album_asset("albumId" uuid,"assetId" uuid);
 INSERT INTO asset(id,"ownerId",type) SELECT md5(i::text)::uuid,'`+owner+`','IMAGE' FROM generate_series(1,100)i;
 INSERT INTO album_asset SELECT '`+owner+`',id FROM asset WHERE "originalFileName"='synthetic' AND id IN(SELECT md5(i::text)::uuid FROM generate_series(1,100)i)`); err != nil {
		t.Fatal(err)
	}
	raw, err := store.TimelineBucket(ctx, actor, domain.TimelineQuery{AlbumID: owner, Random: true, Stacked: true}, "random")
	var batch struct {
		ID      []string
		Members [][]string
	}
	if err != nil || json.Unmarshal(raw, &batch) != nil || len(batch.ID) != 60 || len(batch.Members) != 60 {
		t.Fatalf("album random batch: %d %v", len(batch.ID), err)
	}
	seen := map[string]bool{}
	for _, id := range batch.ID {
		if seen[id] || id == photo || id == video {
			t.Fatal("wrong random membership")
		}
		seen[id] = true
	}

	cursor := &domain.ShuffleCursor{Seed: 42}
	q := domain.TimelineQuery{AlbumID: owner, Random: true, Shuffle: cursor}
	seen = map[string]bool{}
	for page, size := range []int{60, 40, 0} {
		raw, err := store.TimelineBucket(ctx, actor, q, "random")
		if err != nil || json.Unmarshal(raw, &batch) != nil || len(batch.ID) != size {
			t.Fatalf("page %d: %d %v", page, len(batch.ID), err)
		}
		for _, id := range batch.ID {
			if seen[id] || id == photo || id == video {
				t.Fatal("duplicate or unrelated asset")
			}
			seen[id] = true
			cursor.After = id
		}
		if page == 0 {
			if _, err := pool.Exec(ctx, "DELETE FROM album_asset WHERE \"assetId\"=$1", cursor.After); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(seen) != 100 {
		t.Fatal("missing asset")
	}

	t.Run("recent stack crosses month once", func(t *testing.T) {
		stackID, version := domain.NewFutoUUID(), domain.NewFutoUUID()
		if _, err := pool.Exec(ctx, `INSERT INTO stack VALUES ($1,$2)`, stackID, photo); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE asset SET "stackId"=$1,"createdAt"=CASE WHEN id=$2 THEN "createdAt" ELSE '2026-05-01'::timestamptz END WHERE id IN ($2,$3,$4)`, stackID, photo, hidden, trashed); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO asset(id,"ownerId",type,"stackId","createdAt") VALUES ($1,$2,'IMAGE',$3,'2025-07-15T08:00:00Z')`, version, owner, stackID); err != nil {
			t.Fatal(err)
		}
		q := domain.TimelineQuery{ScopeUsers: []string{owner}, Stacked: true, OrderBy: "createdAt", Visibility: "timeline", Exclusions: &domain.CollectionSearch{}}
		buckets, err := store.TimelineBuckets(ctx, actor, q)
		if err != nil || len(buckets) != 2 || buckets[0].Bucket != "2025-07-01" || buckets[0].Count != 1 {
			t.Fatalf("recent buckets: %+v %v", buckets, err)
		}
		for _, month := range []string{"2025-07-01", "2020-01-01"} {
			data, err := store.TimelineBucket(ctx, actor, q, month)
			var got struct{ ID, CreatedAt, FileCreatedAt []string }
			if err != nil || json.Unmarshal(data, &got) != nil {
				t.Fatal("recent detail", err)
			}
			if month == "2025-07-01" {
				if len(got.ID) != 1 || got.ID[0] != photo || got.CreatedAt[0] != "2025-07-15T08:00:00.000Z" || !strings.HasPrefix(got.FileCreatedAt[0], "2020-") {
					t.Fatalf("recent cover: %+v", got)
				}
			} else {
				for _, id := range got.ID {
					if id == photo || id == version {
						t.Fatal("stack repeated in old month")
					}
				}
			}
		}
	})
}
