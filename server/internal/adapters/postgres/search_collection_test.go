package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/domain"
	"os"
	"strings"
	"testing"
	"time"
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
 CREATE TEMP TABLE user_metadata("userId" uuid,key text,value jsonb);
 CREATE TEMP TABLE album(id uuid,"deletedAt" timestamptz,"customGroupName" text);
 CREATE TEMP TABLE fork_search_preset(id text,"userId" uuid,"folderId" int);
 CREATE TEMP TABLE fork_search_preset_folder(id int,"userId" uuid,name text);
 INSERT INTO fork_search_preset VALUES ('rule',md5('owner')::uuid,1);
 INSERT INTO fork_search_preset_folder VALUES (1,md5('owner')::uuid,'Camera');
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
	// 只有共享副本的照片可以重新出现，另有普通相簿的照片仍隐藏，其他账号的选择无效。
	_, err = conn.Exec(ctx, `
 INSERT INTO album_asset VALUES(md5('1')::uuid,md5('1')::uuid);
 INSERT INTO user_metadata VALUES
 (md5('owner')::uuid,'fork-smart-share:rule',jsonb_build_object('albumId',md5('1')::uuid)),
 (md5('foreign')::uuid,'fork-keep-pending:rule','true');`)
	if err != nil {
		t.Fatal(err)
	}
	check(domain.CollectionSearch{}, "2,3,4,5")
	if _, err = conn.Exec(ctx, `INSERT INTO user_metadata VALUES(md5('owner')::uuid,'fork-keep-pending:rule','true')`); err != nil {
		t.Fatal(err)
	}
	check(domain.CollectionSearch{}, "1,2,3,4,5")
	check(domain.CollectionSearch{AlbumIDs: []string{id("1")}}, "1,6")
	sql, args, err := collectionCount(id("owner"), domain.CollectionSearch{})
	if err != nil {
		t.Fatal(err)
	}
	var total int
	if err = conn.QueryRow(ctx, sql, args...).Scan(&total); err != nil || total != 5 {
		t.Fatalf("pending total %d: %v", total, err)
	}
	// 分组默认关闭同样适用于共享副本。显式计入及恢复继承均不改变普通相簿浏览。
	set := func(value string, want string) {
		t.Helper()
		_, err := conn.Exec(ctx, `INSERT INTO user_metadata VALUES(md5('owner')::uuid,'fork-browse:album-organization',$1::jsonb)`, value)
		if err != nil {
			t.Fatal(err)
		}
		check(domain.CollectionSearch{}, want)
		if _, err = conn.Exec(ctx, `DELETE FROM user_metadata WHERE key='fork-browse:album-organization'`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = conn.Exec(ctx, `UPDATE album SET "customGroupName"='Camera'; DELETE FROM user_metadata WHERE key='fork-keep-pending:rule'`); err != nil {
		t.Fatal(err)
	}
	set(`{"group:Camera":"false"}`, "1,2,3,4,5,6")
	set(`{"group:Camera":"false","smart:rule":"true"}`, "2,3,4,5")
	set(`{"group:Camera":"false","smart:rule":"inherit","album:`+id("2")+`":"true"}`, "1,2,3,4,5")
	set(`{"smart:rule":"false"}`, "1,2,3,4,5")
}

func TestCollectionPrefixGrouping(t *testing.T) {
	url := os.Getenv("UNIMICH_COLLECTION_TEST_URL")
	if url == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, `
 CREATE TEMP TABLE asset(id int PRIMARY KEY,"ownerId" text,visibility text default 'timeline',type text default 'IMAGE',"deletedAt" timestamptz,"originalPath" text,"originalFileName" text);
 CREATE TEMP TABLE asset_exif("assetId" int PRIMARY KEY,make text);
 CREATE TEMP TABLE user_metadata("userId" text,key text,value jsonb);
 CREATE TEMP TABLE album(id int,"deletedAt" timestamptz,"customGroupName" text);
 CREATE TEMP TABLE fork_search_preset(id text,"userId" text,"folderId" int);
 CREATE TEMP TABLE fork_search_preset_folder(id int,"userId" text,name text);
 CREATE TEMP TABLE album_asset("albumId" int,"assetId" int);
 CREATE TEMP TABLE tag_asset("assetId" int,"tagId" int);
 CREATE TEMP TABLE tag_closure(id_descendant int,id_ancestor uuid);
 CREATE FUNCTION pg_temp.identity_text(text) RETURNS text LANGUAGE SQL IMMUTABLE AS 'SELECT $1';
 INSERT INTO asset(id,"ownerId","originalPath","originalFileName") VALUES
 (1,'u','/A/f','n_1'),(2,'u','/a/f','NA1'),(3,'u','/a/f','s%2'),(4,'u','/b/f','abc'),(5,'u','/c/f','abc'),(6,'u','/c/f','abc'),(7,'u','/d/f','abc'),(8,'u','/d/f','abc'),(9,'u','/d/f','abc');
 INSERT INTO asset_exif VALUES(4,'Test'),(5,'Test'),(7,NULL);
 INSERT INTO tag_asset VALUES(7,1),(8,1);
 INSERT INTO tag_closure VALUES(1,md5('tag')::uuid);
 INSERT INTO album VALUES(1,NULL); INSERT INTO album_asset VALUES(1,9);`)
	if err != nil {
		t.Fatal(err)
	}
	c := func(f domain.SearchField, op domain.SearchOperator, v string) domain.SearchCondition {
		return domain.SearchCondition{Field: f, Operator: op, Value: domain.SearchValue{Text: v}}
	}
	rule := func(dir, prefix string) domain.StructuredSearch {
		terms := []domain.SearchCondition{c("visibility", "eq", "timeline"), c("originalPath", "startsWith", dir)}
		var or []domain.SearchBranch
		if prefix != "" {
			or = []domain.SearchBranch{{Conditions: []domain.SearchCondition{c("originalFileName", "startsWith", prefix)}}}
		} else {
			terms = append(terms, c("make", "eq", "Test"), c("type", "eq", "IMAGE"))
		}
		return domain.StructuredSearch{Filter: domain.SearchBranch{Conditions: terms}, Or: or}
	}
	var tag string
	if err = conn.QueryRow(ctx, "select md5('tag')::uuid::text").Scan(&tag); err != nil {
		t.Fatal(err)
	}
	q := domain.CollectionSearch{Legacy: []domain.MetadataSearch{{WithEXIF: true, Terms: []domain.SearchTerm{{Field: "tagIds", Values: []string{tag}}}}}, Structured: []domain.StructuredSearch{rule("/a/", `N\_`), rule("/a/", `s\%`), rule("/b/", ""), rule("/c/", "")}}
	b, err := collectionConditions("u", q)
	if err != nil {
		t.Fatal(err)
	}
	sql := collectionFrom(`SELECT string_agg(asset.id::text,',' ORDER BY asset.id) FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id`, &b, true)
	local := func(sql string) string { return strings.ReplaceAll(sql, "f_unaccent(", "pg_temp.identity_text(") }
	var got string
	if err = conn.QueryRow(ctx, local(sql), b.args...).Scan(&got); err != nil || got != "2,6,8" {
		t.Fatalf("page %s %v", got, err)
	}
	sql, args, err := collectionCount("u", q)
	if err != nil {
		t.Fatal(err)
	}
	var total int
	if err = conn.QueryRow(ctx, local(sql), args...).Scan(&total); err != nil || total != 3 {
		t.Fatalf("count %d %v", total, err)
	}
	mixed := rule("/a/", "n")
	mixed.Filter.Conditions = append(mixed.Filter.Conditions, c("originalPath", "notLike", "%/%"))
	if _, _, ok := collectionPrefixes(mixed); ok {
		t.Fatal("non-recursive filter lost")
	}
}

func TestAlbumRatingsAcrossViews(t *testing.T) {
	url := os.Getenv("UNIMICH_COLLECTION_TEST_URL")
	if url == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	const album = "ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"
	_, err = conn.Exec(ctx, `CREATE TEMP TABLE asset(id uuid, n int, "deletedAt" timestamptz,visibility text default 'timeline',type text default 'IMAGE');
 CREATE TEMP TABLE asset_exif("assetId" uuid,rating smallint);
 CREATE TEMP TABLE album(id uuid,"deletedAt" timestamptz);
 CREATE TEMP TABLE album_user("albumId" uuid,"userId" uuid);
 CREATE TEMP TABLE album_asset("albumId" uuid,"assetId" uuid);
 INSERT INTO asset(id,n) SELECT md5(i::text)::uuid,i FROM generate_series(1,8)i;
 INSERT INTO asset_exif SELECT id,case when n<=5 then n end FROM asset WHERE n<=6;
 INSERT INTO album VALUES('`+album+`',null);
 INSERT INTO album_user SELECT id,id FROM album;
 INSERT INTO album_asset SELECT album.id,asset.id FROM album,asset WHERE n<=7;`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ratings []int32
		want    string
	}{
		{nil, "1,2,3,4,5,6,7"}, {[]int32{5, 4, 3, 0}, "3,4,5,6,7"}, {[]int32{0}, "6,7"}, {[]int32{1, 2}, "1,2"}, {[]int32{5}, "5"},
	} {
		check := func(b *searchSQL, from string) {
			t.Helper()
			var got string
			err := conn.QueryRow(ctx, "SELECT string_agg(asset.n::text,',' ORDER BY asset.n)"+from+" WHERE "+strings.Join(b.conditions, " AND "), b.args...).Scan(&got)
			if err != nil || got != tc.want {
				t.Fatalf("ratings %v got %q want %q: %v", tc.ratings, got, tc.want, err)
			}
		}
		for _, detail := range []bool{true, false} {
			b, from, _ := timelineSQL(domain.Actor{}, domain.TimelineQuery{AlbumID: album, AlbumRatings: tc.ratings}, detail)
			check(b, from)
			b, from, _ = timelineSQL(domain.Actor{}, domain.TimelineQuery{Ratings: tc.ratings}, detail)
			b.conditions = append(b.conditions, "asset.n<=7")
			check(b, from)
		}
		if tc.ratings != nil {
			random := searchSQL{conditions: []string{"asset.n<=7"}}
			random.filterRandomRatings(tc.ratings)
			check(&random, " FROM asset LEFT JOIN asset_exif ON asset_exif.\"assetId\"=asset.id")
		}
		b, err := collectionConditions(album, domain.CollectionSearch{AlbumIDs: []string{album}, AlbumRatings: tc.ratings})
		if err != nil {
			t.Fatal(err)
		}
		check(&b, ` FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id`)
	}
}

func TestCollectionShufflePages(t *testing.T) {
	url := os.Getenv("UNIMICH_COLLECTION_TEST_URL")
	if url == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	read := func(seed uint32, offset, limit int) string {
		t.Helper()
		b := searchSQL{}
		order := collectionOrder(&b, domain.CollectionSearch{AlbumIDs: []string{"album"}, ShuffleSeed: &seed})
		var ids string
		err := conn.QueryRow(ctx, `SELECT string_agg(id::text,',') FROM (SELECT id FROM (SELECT md5(i::text)::uuid AS id FROM generate_series(1,231) i) asset ORDER BY `+order+` LIMIT $2 OFFSET $3) page`, b.args[0], limit, offset).Scan(&ids)
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	all := read(42, 0, 231)
	if all != read(42, 0, 100)+","+read(42, 100, 100)+","+read(42, 200, 100) || all == read(43, 0, 231) {
		t.Fatal("inconsistent shuffle")
	}
}

func TestCollectionLatestPhotos(t *testing.T) {
	url := os.Getenv("UNIMICH_COLLECTION_TEST_URL")
	if url == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, `CREATE TEMP TABLE asset(id int,"ownerId" text default 'me',visibility text default 'timeline',type text default 'IMAGE',"deletedAt" timestamptz,"createdAt" int,"fileCreatedAt" int);
 INSERT INTO asset(id,"createdAt","fileCreatedAt") SELECT i,i/2,-i FROM generate_series(1,210)i;
 UPDATE asset SET type='VIDEO' WHERE id=210;
 UPDATE asset SET visibility='archive' WHERE id=209;
 UPDATE asset SET visibility='locked' WHERE id=208;
 UPDATE asset SET "deletedAt"=now() WHERE id=207;
 UPDATE asset SET "ownerId"='other' WHERE id=206;`)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := conn.Query(ctx, latestPhotoIDs, "me")
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(ids) != 200 || ids[0] != "205" || ids[1] != "204" || ids[199] != "6" {
		t.Fatal(err, ids)
	}
}

func TestCollectionThemeCovers(t *testing.T) {
	url := os.Getenv("UNIMICH_COLLECTION_TEST_URL")
	if url == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, `CREATE TEMP TABLE asset(id int,type text default 'IMAGE', visibility text default 'timeline',"deletedAt" timestamptz,width int,height int);
 CREATE TEMP TABLE asset_exif("assetId" int,rating smallint);
 CREATE TEMP TABLE album(id uuid,"deletedAt" timestamptz);
 CREATE TEMP TABLE album_user("albumId" uuid,"userId" text);
 CREATE TEMP TABLE album_asset("albumId" uuid,"assetId" int);
 INSERT INTO album VALUES ('ed2ac309-bb72-46d5-b572-b7bd09a4ebcc',null);
 INSERT INTO album_user SELECT id,'me' FROM album;
 INSERT INTO asset(id,width,height) VALUES(1,1500,1000),(2,1000,1500),(3,2000,1000),(4,1500,1000);
 INSERT INTO asset_exif VALUES(3,1),(4,5);
 UPDATE asset SET visibility='locked' WHERE id=4;
 INSERT INTO album_asset SELECT album.id,asset.id FROM album,asset;`)
	if err != nil {
		t.Fatal(err)
	}
	var album string
	var ids []string
	args := []string{"ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"}
	if err := conn.QueryRow(ctx, themeCoverIDsSQL, "me", args).Scan(&album, &ids); err != nil || album != args[0] || strings.Join(ids, ",") != "1,2,3" {
		t.Fatal(err, album, ids)
	}
	if err := conn.QueryRow(ctx, themeCoverIDsSQL, "other", args).Scan(&album, &ids); err != pgx.ErrNoRows {
		t.Fatal("unexpected access", err)
	}
	for _, tc := range []struct {
		user  string
		ratio float64
		want  string
	}{{"me", 1.8, "1"}, {"me", 0.7, "2"}, {"other", 1.5, ""}} {
		rows, err := conn.Query(ctx, themeCoverSQL, tc.user, []string{"ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"}, []float64{tc.ratio})
		if err != nil {
			t.Fatal(err)
		}
		var album, id string
		for rows.Next() {
			if err := rows.Scan(&album, &id); err != nil {
				t.Fatal(err)
			}
		}
		if rows.Err() != nil || id != tc.want {
			t.Fatal(tc, rows.Err(), id)
		}
	}
}

func TestAlbumBrowseIntersection(t *testing.T) {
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
	_, err = conn.Exec(ctx, `CREATE TEMP TABLE asset(id int,"ownerId" uuid,"isFavorite" boolean,type text);
 CREATE TEMP TABLE asset_exif(id int,rating integer);
 INSERT INTO asset SELECT i,CASE WHEN i=2 THEN '00000000-0000-4000-8000-000000000002'::uuid ELSE '00000000-0000-4000-8000-000000000001'::uuid END,i!=3,CASE WHEN i=4 THEN 'VIDEO' ELSE 'IMAGE' END FROM generate_series(1,6)i;
 INSERT INTO asset_exif VALUES (5,2),(6,5);`)
	if err != nil {
		t.Fatal(err)
	}
	b := searchSQL{}
	b.filterAlbumBrowse(b.bind("00000000-0000-4000-8000-000000000001")+"::uuid", domain.AlbumBrowse{Favorites: true, Media: "IMAGE", Ratings: []int32{5, 0}})
	var ids string
	if err = conn.QueryRow(ctx, "SELECT string_agg(asset.id::text,',' ORDER BY asset.id) FROM asset LEFT JOIN asset_exif USING(id) WHERE "+strings.Join(b.conditions, " AND "), b.args...).Scan(&ids); err != nil || ids != "1,6" {
		t.Fatalf("ids=%s err=%v", ids, err)
	}
}

func TestTimelineExclusionMembership(t *testing.T) {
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
	_, err = pool.Exec(ctx, `
 CREATE TEMP TABLE user_metadata("userId" uuid,key text,value jsonb,PRIMARY KEY("userId",key));
 CREATE TEMP TABLE fork_search_preset(id uuid,"userId" uuid);
 CREATE TEMP TABLE album(id uuid,"deletedAt" timestamp);
 CREATE TEMP TABLE album_user("albumId" uuid,"userId" uuid);
 CREATE TEMP TABLE album_asset("albumId" uuid,"assetId" uuid);
 CREATE TEMP TABLE asset(id uuid,"deletedAt" timestamp,visibility text,"isFavorite" boolean);
 CREATE TEMP TABLE asset_exif("assetId" uuid);
 INSERT INTO album SELECT md5(i::text)::uuid,NULL FROM generate_series(1,2)i;
 INSERT INTO album_user SELECT id,md5('owner')::uuid FROM album;
 INSERT INTO fork_search_preset VALUES(md5('3')::uuid,md5('owner')::uuid);
 INSERT INTO asset SELECT md5(i::text)::uuid,NULL,'timeline',i=3 FROM generate_series(1,5)i;
 INSERT INTO album_asset SELECT id,md5('1')::uuid FROM album;`)
	if err != nil {
		t.Fatal(err)
	}
	id := func(key string) string {
		var result string
		if err := pool.QueryRow(ctx, "SELECT md5($1)::uuid::text", key).Scan(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	owner, other, a, b := id("owner"), id("other"), id("1"), id("2")
	store := MediaStore{pool: pool}
	for _, key := range []string{a, b, "smart:" + id("3")} {
		for _, user := range []string{owner, other, owner} {
			ok, err := store.SetTimelineExclusion(ctx, user, key, true)
			if err != nil || ok != (user == owner) {
				t.Fatalf("write %v %v", ok, err)
			}
		}
	}
	if _, err = store.SetTimelineExclusion(ctx, owner, a, false); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM user_metadata").Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
	scope := &domain.CollectionSearch{AlbumIDs: []string{a, b}, Legacy: []domain.MetadataSearch{{Terms: []domain.SearchTerm{{Field: "isFavorite", Flag: true}}}}, ExcludedIDs: []string{id("4")}}
	check := func(user, want string) {
		t.Helper()
		for _, detail := range []bool{true, false} {
			sql, from, _ := timelineSQL(domain.Actor{}, domain.TimelineQuery{}, detail)
			if e := sql.excludeAlbums(user, scope); e != nil {
				t.Fatal(e)
			}
			var got string
			err := pool.QueryRow(ctx, "SELECT string_agg(i::text,',' ORDER BY i)"+from+" JOIN generate_series(1,5)i ON asset.id=md5(i::text)::uuid WHERE "+strings.Join(sql.conditions, " AND "), sql.args...).Scan(&got)
			if err != nil || got != want {
				t.Fatal(got, want, err)
			}
		}
	}
	check(owner, "2,5")
	check(other, "1,2,5")
	scope.AlbumIDs = []string{b}
	check(owner, "2,5")
	if _, err = pool.Exec(ctx, `INSERT INTO album_asset VALUES(md5('2')::uuid,md5('2')::uuid)`); err != nil {
		t.Fatal(err)
	}
	check(owner, "5")
	if _, err = pool.Exec(ctx, `UPDATE album SET "deletedAt"=now()`); err != nil {
		t.Fatal(err)
	}
	check(owner, "1,2,5")
}

func TestPendingTimedRules(t *testing.T) {
	url := os.Getenv("UNIMICH_COLLECTION_TEST_URL")
	if url == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := t.Context()
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	config.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, `
 SET jit=on;
 CREATE TEMP TABLE asset(id int PRIMARY KEY,"ownerId" text,visibility text default 'timeline',type text default 'IMAGE',"deletedAt" timestamptz,"fileCreatedAt" timestamptz);
 CREATE TEMP TABLE asset_exif("assetId" int PRIMARY KEY,latitude float8,longitude float8);
 CREATE TEMP TABLE user_metadata("userId" text,key text,value jsonb);
 CREATE TEMP TABLE album(id int,"deletedAt" timestamptz,"customGroupName" text); CREATE TEMP TABLE fork_search_preset(id text,"userId" text,"folderId" int); CREATE TEMP TABLE fork_search_preset_folder(id int,"userId" text,name text);
 CREATE TEMP TABLE album_asset("albumId" int,"assetId" int);
 INSERT INTO asset(id,"ownerId","fileCreatedAt") SELECT i,'u',to_timestamp(i) FROM generate_series(1,6) i;
 INSERT INTO asset_exif VALUES(1,30,120),(2,30,120),(3,31,120),(4,NULL,120),(6,30,120);`)
	if err != nil {
		t.Fatal(err)
	}
	rule := domain.StructuredSearch{Or: []domain.SearchBranch{{Conditions: []domain.SearchCondition{
		{Field: "takenAt", Operator: "gte", Value: domain.SearchValue{Kind: domain.SearchDate, Date: time.Unix(2, 0)}},
		{Field: "takenAt", Operator: "lt", Value: domain.SearchValue{Kind: domain.SearchDate, Date: time.Unix(6, 0)}},
		{Field: "forkGeo", Operator: "within", Value: domain.SearchValue{Numbers: []float64{30, 120, 100}}},
	}}}}
	s := &MediaStore{pool: pool}
	q := domain.CollectionSearch{Mode: "page", Page: 1, Structured: []domain.StructuredSearch{rule}}
	ids, _, err := s.collectionIDs(ctx, "u", q)
	if err != nil || strings.Join(ids, ",") != "6,5,4,3,1" {
		t.Fatalf("page %v %v", ids, err)
	}
	q.Mode = "count"
	_, total, err := s.collectionIDs(ctx, "u", q)
	if err != nil || total != 5 {
		t.Fatalf("count %d %v", total, err)
	}
	var jit string
	if err := pool.QueryRow(ctx, "SHOW jit").Scan(&jit); err != nil || jit != "on" {
		t.Fatalf("jit %q %v", jit, err)
	}
}
