package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"os"
	"strings"
	"testing"
)

func TestCollectionMembership(t *testing.T) {
	url := os.Getenv("UNIMICH_COLLECTION_TEST_URL")
	if url == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, `
 CREATE TEMP TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid,visibility text default 'timeline',type text default 'IMAGE',"deletedAt" timestamptz,"isFavorite" boolean default false);
 CREATE TEMP TABLE asset_exif("assetId" uuid PRIMARY KEY,city text);
 CREATE TEMP TABLE album(id uuid,"deletedAt" timestamptz);
 CREATE TEMP TABLE album_asset("albumId" uuid,"assetId" uuid);
 CREATE TEMP TABLE album_user("albumId" uuid,"userId" uuid);
 INSERT INTO asset(id,"ownerId") SELECT md5(i::text)::uuid,md5('owner')::uuid FROM generate_series(1,9) i;
 UPDATE asset SET type='VIDEO' WHERE id=md5('2')::uuid;
 UPDATE asset SET "isFavorite"=true WHERE id=md5('3')::uuid;
 UPDATE asset SET "ownerId"=md5('foreign')::uuid WHERE id IN(md5('7')::uuid,md5('8')::uuid);
 UPDATE asset SET visibility='locked' WHERE id=md5('9')::uuid;
 INSERT INTO asset_exif VALUES(md5('4')::uuid,'test');
 INSERT INTO album SELECT md5(i::text)::uuid,NULL FROM generate_series(1,3) i;
 INSERT INTO album_user SELECT id,md5('owner')::uuid FROM album WHERE id<>md5('3')::uuid;
 INSERT INTO album_asset SELECT id,md5('6')::uuid FROM album;
 INSERT INTO album_asset VALUES(md5('2')::uuid,md5('7')::uuid),(md5('3')::uuid,md5('8')::uuid),(md5('2')::uuid,md5('9')::uuid);`)
	if err != nil {
		t.Fatal(err)
	}
	id := func(n string) string {
		var value string
		if err := conn.QueryRow(ctx, "SELECT md5($1)::uuid::text", n).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	check := func(q domain.CollectionSearch, want string) {
		t.Helper()
		b, e := collectionConditions(id("owner"), q)
		if e != nil {
			t.Fatal(e)
		}
		var got string
		e = conn.QueryRow(ctx, `SELECT string_agg(i::text,',' ORDER BY i) FROM generate_series(1,9) i JOIN asset ON asset.id=md5(i::text)::uuid LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE `+strings.Join(b.conditions, " AND "), b.args...).Scan(&got)
		if e != nil || got != want {
			t.Fatalf("got %q want %q error %v", got, want, e)
		}
	}
	check(domain.CollectionSearch{}, "1,2,3,4,5")
	check(domain.CollectionSearch{Legacy: []domain.MetadataSearch{{Terms: []domain.SearchTerm{{Field: "isFavorite", Flag: true}}}}, Structured: []domain.StructuredSearch{{Filter: domain.SearchBranch{Conditions: []domain.SearchCondition{{Field: "city", Operator: "eq", Value: domain.SearchValue{Kind: domain.SearchText, Text: "test"}}}}}}, ExcludedIDs: []string{id("5")}}, "1,2")
	check(domain.CollectionSearch{AlbumIDs: []string{id("1"), id("2"), id("3")}}, "6,7")
}
