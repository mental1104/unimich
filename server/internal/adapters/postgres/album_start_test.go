package postgres

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
)

func mixedAlbumQuery() domain.StructuredSearch {
	path := domain.SearchCondition{Field: "originalPath", Operator: "startsWith", Value: domain.SearchValue{Kind: domain.SearchText, Text: "/trip/"}}
	tag := domain.SearchCondition{Field: "tagIds", Operator: "any", Value: domain.SearchValue{Kind: domain.SearchTexts, Texts: []string{"00000000-0000-0000-0000-000000000003"}}}
	groups := domain.SearchCondition{Field: "forkGroups", Operator: "any", Value: domain.SearchValue{Kind: domain.SearchGroups, Groups: []domain.SearchBranch{{Conditions: []domain.SearchCondition{path}}, {Conditions: []domain.SearchCondition{tag}}}}}
	return domain.StructuredSearch{Browse: domain.AlbumBrowse{Order: "latest"}, Filter: domain.SearchBranch{Conditions: []domain.SearchCondition{groups}}}
}

func TestMixedAlbumPage(t *testing.T) {
	q := mixedAlbumQuery()
	for _, want := range []bool{true, false} {
		b, err := structuredSearchConditions("viewer", q)
		if err != nil || strings.Contains(strings.Join(b.conditions, " AND "), "WITH hits") != want {
			t.Fatal(err, b.conditions)
		}
		q.Filter.Conditions[0].Value.Groups[1].Conditions[0].Operator = "none"
	}
}

func TestMixedAlbumResults(t *testing.T) {
	if os.Getenv("UNIMICH_ALBUM_COUNT_TEST") != "isolated" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, "postgres://postgres@127.0.0.1/album_test?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, `
 CREATE TEMP TABLE asset(id int,"ownerId" uuid,"originalPath" text,"stackId" int,visibility text,type text,"deletedAt" timestamp);
 CREATE TEMP TABLE asset_exif("assetId" int,rating int);
 CREATE TEMP TABLE partner("sharedById" uuid,"sharedWithId" uuid,"inTimeline" bool);
 CREATE TEMP TABLE "user"(id uuid,"deletedAt" timestamp);
 CREATE TEMP TABLE tag_asset("assetId" int,"tagId" uuid);
 CREATE TEMP TABLE tag_closure(id_ancestor uuid,id_descendant uuid);
 CREATE FUNCTION pg_temp.f_unaccent(text) RETURNS text LANGUAGE sql IMMUTABLE AS 'SELECT $1';
 INSERT INTO asset SELECT i,('00000000-0000-0000-0000-00000000000'||case when i=4 then 2 else 1 end)::uuid,
 case when i in(1,4) then '/trip/file' else '/other' end,case when i<>3 then 1 end,
 case when i=5 then 'archive' else 'timeline' end,case when i=6 then 'VIDEO' else 'IMAGE' end,
 case when i=7 then now() end FROM generate_series(1,8)i;
 INSERT INTO asset_exif VALUES(8,1);
 INSERT INTO tag_asset SELECT i,'00000000-0000-0000-0000-000000000003' FROM generate_series(1,3,2)i;
 INSERT INTO tag_closure SELECT DISTINCT "tagId","tagId" FROM tag_asset;`)
	if err != nil {
		t.Fatal(err)
	}
	q := mixedAlbumQuery()
	q.Browse.Ratings = []int32{0, 5}
	for _, order := range []string{"latest", ""} {
		q.Browse.Active = true
		q.Browse.Order = order
		b, err := structuredSearchConditions("00000000-0000-0000-0000-000000000001", q)
		if err != nil {
			t.Fatal(err)
		}
		stmt := `SELECT string_agg(asset.id::text,',' ORDER BY asset.id) FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE ` + strings.Join(b.conditions, " AND ")
		var got string
		if err := conn.QueryRow(ctx, strings.ReplaceAll(stmt, "f_unaccent(", "pg_temp.f_unaccent("), b.args...).Scan(&got); err != nil || got != "1,2,3" {
			t.Fatal(err, got)
		}
	}
}
