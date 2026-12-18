package postgres

import (
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/mental1104/immich/server/internal/transport/httpapi"
	"os"
	"testing"
)

func TestSmartShareDatabase(t *testing.T) {
	dsn := os.Getenv("UNIMICH_UNIFIED_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("dedicated PostgreSQL required")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var isolated bool
	if err = pool.QueryRow(ctx, `SELECT current_database()='unimich_search_test_small' AND to_regclass('public.asset') IS NULL`).Scan(&isolated); err != nil || !isolated {
		t.Fatal("empty isolated database required")
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, e := pool.Exec(ctx, sql, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec(`CREATE TABLE "user"(id uuid primary key,"deletedAt" timestamptz);
 CREATE TABLE album(id uuid primary key default gen_random_uuid(),"albumName" text,"customGroupName" text,"albumThumbnailAssetId" uuid,"deletedAt" timestamptz,"updatedAt" timestamptz);
 CREATE TABLE album_user("albumId" uuid,"userId" uuid,role text,primary key("albumId","userId"));
 CREATE TABLE user_metadata("userId" uuid,key text,value jsonb,primary key("userId",key));
 CREATE TABLE fork_search_preset_folder(id uuid,"userId" uuid,name text);
 CREATE TABLE fork_search_preset(id uuid primary key,"userId" uuid,name text,conditions jsonb,"folderId" uuid,"sortOrder" int default 0,unique("userId",name));
 CREATE TABLE partner("sharedById" uuid,"sharedWithId" uuid,"inTimeline" boolean);
 CREATE TABLE asset(id uuid primary key,"ownerId" uuid,"fileCreatedAt" timestamptz,visibility text,"deletedAt" timestamptz);
 CREATE TABLE asset_exif("assetId" uuid,latitude float8,longitude float8);
 CREATE TABLE album_asset("albumId" uuid,"assetId" uuid,primary key("albumId","assetId"));
 CREATE TABLE shared_link("albumId" uuid);`)
	const owner = "11000000-0000-4000-8000-000000000001"
	const editor = "22000000-0000-4000-8000-000000000001"
	const rule = "33000000-0000-4000-8000-000000000001"
	exec(`INSERT INTO "user"(id) VALUES($1),($2)`, owner, editor)
	exec(`INSERT INTO fork_search_preset(id,"userId",name,conditions) VALUES($1,$2,'Travel','{"geo":[30,118,500],"takenAfter":"2026-01-01","takenBefore":"2026-01-01"}')`, rule, owner)
	exec(`INSERT INTO asset SELECT md5(i::text)::uuid,CASE WHEN i=3 THEN $2::uuid ELSE $1::uuid END,CASE WHEN i=5 THEN '2026-01-02' ELSE '2026-01-01' END::timestamptz,CASE WHEN i=4 THEN 'locked' ELSE 'timeline' END,NULL FROM generate_series(1,5)i`, owner, editor)
	exec(`INSERT INTO asset_exif SELECT md5(i::text)::uuid,30,118 FROM generate_series(1,5)i WHERE i!=2`)
	store := NewWorkerMediaStore(pool, config.IphoneBackup{})
	store.smartFilter = func(raw []byte) (domain.StructuredSearch, error) { return httpapi.SmartShareFilter(raw) }
	input := domain.SearchPresetInput{Name: "New", Conditions: []byte(`{"isFavorite":true}`)}
	created, e := store.CreateSearchPreset(ctx, owner, input)
	if e != nil {
		t.Fatal(e)
	}
	readDates := func() domain.SearchPreset {
		t.Helper()
		rows, e := store.SearchPresets(ctx, owner, true)
		if e != nil || len(rows) != 2 {
			t.Fatalf("dates %v %v", rows, e)
		}
		var found domain.SearchPreset
		for _, p := range rows {
			if p.ID == created.ID {
				found = p
			} else if p.CreatedAt != "" || p.UpdatedAt != "" {
				t.Fatal("fabricated historical dates")
			}
		}
		if found.CreatedAt == "" || found.UpdatedAt == "" {
			t.Fatal("missing dates")
		}
		return found
	}
	before := readDates()
	input.Name = "Edited"
	if _, e = store.UpdateSearchPreset(ctx, owner, created.ID, input); e != nil {
		t.Fatal(e)
	}
	if after := readDates(); after.CreatedAt != before.CreatedAt || after.UpdatedAt == before.UpdatedAt {
		t.Fatal("incorrect edit dates")
	}
	if ok, e := store.DeleteSearchPreset(ctx, owner, created.ID); e != nil || !ok {
		t.Fatal(e)
	}
	var remains bool
	if e := pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM user_metadata WHERE key=$1)`, presetDatePrefix+created.ID).Scan(&remains); e != nil || remains {
		t.Fatal("date cleanup", e)
	}
	if _, err = store.SharePreset(ctx, editor, rule); !errors.Is(err, ports.ErrNotFound) {
		t.Fatal(err)
	}
	album, err := store.SharePreset(ctx, owner, rule)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO album_user VALUES($1,$2,'editor')`, album, editor)
	check := func(n int) {
		t.Helper()
		var count int
		if e := pool.QueryRow(ctx, `SELECT count(*) FROM album_asset aa JOIN album_user au USING("albumId") WHERE aa."albumId"=$1 AND au."userId"=$2`, album, editor).Scan(&count); e != nil || count != n {
			t.Fatalf("expected %d got %d: %v", n, count, e)
		}
	}
	check(1)
	t.Run("organization", func(t *testing.T) {
		// 同一条规则的整理偏好与共享成员独立，旧客户端未提供开关时保留原值。
		before, err := store.SearchPresets(ctx, owner, true)
		if err != nil || len(before) != 1 || before[0].CountsAsOrganized != nil || before[0].SharedAlbumID != album {
			t.Fatal(before, err)
		}
		input := domain.SearchPresetInput{Name: before[0].Name, Conditions: before[0].Conditions, SessionEdit: true}
		for _, value := range []*bool{new(false), nil, new(true)} {
			input.CountsAsOrganized = value
			updated, err := store.UpdateSearchPreset(ctx, owner, rule, input)
			kept := value == nil || !*value
			if err != nil || (updated.CountsAsOrganized != nil && !*updated.CountsAsOrganized) != kept {
				t.Fatal(updated, err)
			}
			for _, catalog := range []bool{false, true} {
				rows, err := store.SearchPresets(ctx, owner, catalog)
				if err != nil || len(rows) != 1 || (rows[0].CountsAsOrganized != nil && !*rows[0].CountsAsOrganized) != kept ||
					string(rows[0].Conditions) != string(input.Conditions) || (catalog && rows[0].SharedAlbumID != album) {
					t.Fatal(rows, err)
				}
			}
		}
		input.Name = "Browse"
		input.CountsAsOrganized = new(false)
		created, err := store.CreateSearchPreset(ctx, owner, input)
		if err != nil || created.CountsAsOrganized == nil || *created.CountsAsOrganized {
			t.Fatal(created, err)
		}
		input.CountsAsOrganized = new(true)
		if _, err := store.UpdateSearchPreset(ctx, editor, created.ID, input); !errors.Is(err, ports.ErrNotFound) {
			t.Fatal("foreign preference update", err)
		}
		var n int
		for _, want := range []int{1, 0} {
			if want == 0 {
				if ok, err := store.DeleteSearchPreset(ctx, owner, created.ID); err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM user_metadata WHERE "userId"=$1 AND key LIKE 'fork-keep-pending:%'`, owner).Scan(&n); err != nil || n != want {
				t.Fatalf("organization exceptions %d want %d: %v", n, want, err)
			}
		}
	})
	check(1)
	exec(`INSERT INTO asset_exif VALUES(md5('2')::uuid,30,118); INSERT INTO album_asset SELECT id,md5('3')::uuid FROM album`)
	check(2)
	preview := func(n int64) string {
		t.Helper()
		d, e := store.ShareDelta(ctx, owner, rule, album, "")
		if e != nil || d.Count != n || len(d.Revision) != 64 {
			t.Fatal(d, e)
		}
		return d.Revision
	}
	if _, e := store.ShareDelta(ctx, editor, rule, album, ""); !errors.Is(e, ports.ErrNotFound) {
		t.Fatal(e)
	}
	if _, e := store.ShareDelta(ctx, owner, rule, editor, ""); !errors.Is(e, ports.ErrNotFound) {
		t.Fatal(e)
	}
	old := preview(1)
	if aid, e := store.SharePreset(ctx, owner, rule); e != nil || aid != album {
		t.Fatal(aid, e)
	}
	check(2)
	// 数量相同但资产被替换，旧确认不得生效。规则编辑也不得撤回已分享项目。
	exec(`UPDATE asset_exif SET latitude=40 WHERE "assetId"=md5('1')::uuid`)

	conditions := []byte(`{"anyOf":[{"takenAfter":"2026-01-01","takenBefore":"2026-01-01","geo":[40,118,100]},{"takenAfter":"2026-01-02","takenBefore":"2026-01-02","geo":[30,118,100]}]}`)
	if _, e := store.UpdateSearchPreset(ctx, owner, rule, domain.SearchPresetInput{Name: "Travel", Conditions: conditions, SessionEdit: true}); e != nil {
		t.Fatal(e)
	}
	if _, e := store.ShareDelta(ctx, owner, rule, album, old); e == nil {
		t.Fatal("stale revision accepted")
	}
	check(2)
	apply := func() {
		t.Helper()
		revision := preview(1)
		if d, e := store.ShareDelta(ctx, owner, rule, album, revision); e != nil || d.Count != 1 {
			t.Fatal(d, e)
		}
		preview(0)
		if _, e := store.ShareDelta(ctx, owner, rule, album, revision); e == nil {
			t.Fatal("replayed revision")
		}
	}
	apply()
	check(3)
	var correct bool
	if e := pool.QueryRow(ctx, `SELECT bool_and("assetId" IN (md5('1')::uuid,md5('3')::uuid,md5('5')::uuid)) FROM album_asset`).Scan(&correct); e != nil || !correct {
		t.Fatal(correct, e)
	}
	// 目录边界、子目录和文件名条件仅在所属组内有效。
	exec(`CREATE FUNCTION f_unaccent(text) RETURNS text LANGUAGE SQL IMMUTABLE AS 'SELECT $1';
 ALTER TABLE asset ADD COLUMN "originalPath" text, ADD COLUMN "originalFileName" text;
 UPDATE asset SET "originalPath"=CASE id WHEN md5('1')::uuid THEN '/a/sub/test' WHEN md5('2')::uuid THEN '/a/test' ELSE '/b/sub/test' END,
 "originalFileName"=CASE id WHEN md5('5')::uuid THEN 'b_1' ELSE 'a_1' END;
 UPDATE fork_search_preset SET conditions='{"anyOf":[{"directory":{"path":"/a","recursive":false},"fileName":{"operator":"startsWith","values":["a_","c_"]}},{"directory":{"path":"/b","recursive":true},"fileName":{"operator":"startsWith","values":["b_"]}}]}'`)
	apply()
	check(4)
	if e := pool.QueryRow(ctx, `SELECT bool_and("assetId" IN (md5('1')::uuid,md5('2')::uuid,md5('3')::uuid,md5('5')::uuid)) FROM album_asset`).Scan(&correct); e != nil || !correct {
		t.Fatal(correct, e)
	}
	if _, e := store.UpdateSearchPreset(ctx, owner, rule, domain.SearchPresetInput{Name: "Bad", Conditions: []byte(`{"mediaType":"image"}`)}); e == nil {
		t.Fatal("restricted update allowed")
	}
	if _, e := store.DeleteSearchPreset(ctx, owner, rule); e == nil {
		t.Fatal("active share deleted")
	}
	exec(`DELETE FROM album_user WHERE role='editor'`)
	check(0)
}
