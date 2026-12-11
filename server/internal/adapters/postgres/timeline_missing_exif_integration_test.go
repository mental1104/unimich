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
	store := &MediaStore{pool: pool}
	actor := domain.Actor{User: domain.User{ID: owner}}
	for _, tc := range []struct {
		name string
		q    domain.TimelineQuery
		ids  []string
	}{
		{"default", domain.TimelineQuery{ScopeUsers: []string{owner}}, []string{photo, video, archive}},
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
			raw, e := store.TimelineBucket(ctx, actor, tc.q, buckets[0].Bucket)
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
		})
	}
}
