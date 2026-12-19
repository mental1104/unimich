package postgres

import (
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/domain"
)

func TestCollectionSuggestions(t *testing.T) {
	url := os.Getenv("UNIMICH_COLLECTION_TEST_URL")
	if url == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`
 CREATE TEMP TABLE asset(id uuid PRIMARY KEY, "ownerId" uuid default md5('owner')::uuid,
   visibility text default 'timeline', type text default 'IMAGE',"deletedAt" timestamptz,
   "originalFileName" text default 'sample.jpg', "originalPath" text default '/demo/sample.jpg',
   "fileCreatedAt" timestamptz default '2026-01-10 09:10:11.123456Z',"isFavorite" bool default false);
 CREATE TEMP TABLE asset_exif("assetId" uuid PRIMARY KEY, make text, model text, city text, latitude float8, longitude float8);
 CREATE TEMP TABLE album(id uuid PRIMARY KEY,"albumName" text,"deletedAt" timestamptz,"customGroupName" text);
 CREATE TEMP TABLE fork_search_preset(id uuid,"userId" uuid,"folderId" uuid);
 CREATE TEMP TABLE fork_search_preset_folder(id uuid,"userId" uuid,name text);
 CREATE TEMP TABLE album_user("albumId" uuid,"userId" uuid,role text);
 CREATE TEMP TABLE album_asset("albumId" uuid,"assetId" uuid);
 CREATE INDEX ON album_asset("assetId");
 CREATE TEMP TABLE user_metadata("userId" uuid,key text,value jsonb);
 CREATE TEMP TABLE shared_link("albumId" uuid);
 CREATE FUNCTION pg_temp.id(i int) RETURNS uuid LANGUAGE sql AS $$ SELECT lpad(i::text,32,'0')::uuid $$;
 INSERT INTO asset(id) SELECT pg_temp.id(i) FROM generate_series(1,5005)i;
 UPDATE asset SET "isFavorite"=true WHERE id=pg_temp.id(5003);
 INSERT INTO asset_exif VALUES (pg_temp.id(5004),NULL,NULL,'skip',NULL,NULL),
   (pg_temp.id(5002),'example','camera','demo',31,122);
 INSERT INTO album SELECT pg_temp.id(i),'sample-'||i,NULL FROM generate_series(1,6)i;
 INSERT INTO album_user SELECT id,md5('owner')::uuid,CASE WHEN id=pg_temp.id(5) THEN 'editor' ELSE 'owner' END FROM album;
 INSERT INTO album_user VALUES(pg_temp.id(2),md5('other')::uuid,'viewer');
 INSERT INTO shared_link VALUES(pg_temp.id(3));
 INSERT INTO user_metadata VALUES(md5('owner')::uuid,'fork-smart-share:demo',jsonb_build_object('albumId',pg_temp.id(4)));
 UPDATE album SET "deletedAt"=now() WHERE id=pg_temp.id(6);
 INSERT INTO asset(id) SELECT pg_temp.id(i) FROM generate_series(6001,6014)i;
 INSERT INTO album_asset SELECT pg_temp.id(i),pg_temp.id(i+6000) FROM generate_series(1,5)i;
 INSERT INTO album_asset SELECT pg_temp.id(1),pg_temp.id(i) FROM generate_series(6006,6011)i;
 UPDATE asset SET "fileCreatedAt"="fileCreatedAt"+interval '1 hour' WHERE id=pg_temp.id(6006);
 UPDATE asset SET "fileCreatedAt"="fileCreatedAt"+interval '1 day' WHERE id=pg_temp.id(6007);
 UPDATE asset SET "ownerId"=md5('other')::uuid WHERE id IN(pg_temp.id(6008),pg_temp.id(6012));
 UPDATE asset SET visibility='locked' WHERE id IN(pg_temp.id(6009),pg_temp.id(6013));
 UPDATE asset SET "deletedAt"=now() WHERE id IN(pg_temp.id(6010),pg_temp.id(6014));
 UPDATE asset SET visibility='archive' WHERE id=pg_temp.id(6011);
 INSERT INTO asset_exif SELECT pg_temp.id(i),NULL,NULL,NULL,
   CASE i WHEN 6001 THEN 30 WHEN 6006 THEN 32 WHEN 6007 THEN NULL ELSE 60 END,
   120 FROM generate_series(6001,6011)i;
 `)
	var owner string
	if err := pool.QueryRow(ctx, "SELECT md5('owner')::uuid::text").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	const prefix = "00000000-0000-0000-0000-00000000"
	s := MediaStore{pool: pool}
	q := domain.CollectionSearch{Mode: "suggestions", Page: 1,
		ExcludedIDs: []string{prefix + "5005"},
		Legacy:      []domain.MetadataSearch{{Terms: []domain.SearchTerm{{Field: "isFavorite", Flag: true}}}},
		Structured: []domain.StructuredSearch{{Filter: domain.SearchBranch{Conditions: []domain.SearchCondition{
			{Field: "city", Operator: "eq", Value: domain.SearchValue{Kind: domain.SearchText, Text: "skip"}},
		}}}},
	}
	read := func(q domain.CollectionSearch) domain.SearchPage {
		t.Helper()
		result, total, err := s.SearchCollection(ctx, owner, q)
		if err != nil || result.Items != nil || total != 0 {
			t.Fatal(err, total, len(result.Items))
		}
		return result
	}
	first := read(q)
	if len(first.Suggestions) != suggestionPageSize || !first.HasNext || len(first.AlbumDays) != 2 || first.AlbumsTruncated {
		t.Fatal(len(first.Suggestions), first.HasNext, first.AlbumDays)
	}
	top, last := first.Suggestions[0], first.Suggestions[suggestionPageSize-1]
	if top.ID != prefix+"5002" || top.Model == nil || *top.Model != "camera" || top.OriginalPath != "/demo/sample.jpg" || last.ID != prefix+"0003" || last.FileCreatedAt.Nanosecond() != 123456000 {
		t.Fatal(top, last)
	}
	one, two := first.AlbumDays[0], first.AlbumDays[1]
	if one.ID != prefix+"0001" || one.Latitude != nil || one.Longitude != nil || two.Name != "sample-1" || two.End.Sub(two.Start) != time.Hour || two.Latitude == nil || *two.Latitude != 31 {
		t.Fatal(one, two)
	}
	next := q
	next.Page = 2
	next.SuggestionAfter = &domain.PendingCursor{TakenAt: last.FileCreatedAt, ID: last.ID}
	second := read(next)
	if second.HasNext || len(second.Suggestions) != 2 || second.Suggestions[0].ID != prefix+"0002" || second.Suggestions[1].ID != prefix+"0001" || len(second.AlbumDays) != 0 {
		t.Fatal(len(second.Suggestions), second.HasNext, len(second.AlbumDays))
	}
	exec(`INSERT INTO album_asset VALUES(pg_temp.id(1),pg_temp.id(2));
 INSERT INTO asset(id,"fileCreatedAt") SELECT pg_temp.id(10000+i),'1990-01-01'::timestamptz+interval '1 day'*i FROM generate_series(1,10000)i;
 INSERT INTO album_asset SELECT pg_temp.id(1),pg_temp.id(10000+i) FROM generate_series(1,10000)i;
 ANALYZE asset; ANALYZE album_asset;`)
	if changed := read(next); len(changed.Suggestions) != 1 || changed.Suggestions[0].ID != prefix+"0001" {
		t.Fatal("changed membership ignored")
	}
	if bounded := read(q); len(bounded.AlbumDays) != suggestionAlbumDays || !bounded.AlbumsTruncated {
		t.Fatal("unbounded album references")
	}
}
