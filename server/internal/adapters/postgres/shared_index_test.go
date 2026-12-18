package postgres

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"testing"
)

func TestSharedIndexDatabase(t *testing.T) {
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
	exec(`CREATE TABLE asset(id uuid,"ownerId" uuid,"deletedAt" timestamp, visibility text,status text,type text,checksum bytea);
CREATE TABLE asset_exif("assetId" uuid,latitude float8,longitude float8,city text,state text,country text,make text,model text,"lensModel" text);
CREATE TABLE asset_face("assetId" uuid,"personGroupId" uuid,"deletedAt" timestamp,"isVisible" boolean);
CREATE TABLE person_user("personGroupId" uuid,"sharedById" uuid,"sharedWithId" uuid);
CREATE TABLE person("personGroupId" uuid,"ownerId" uuid,"isHidden" boolean);
CREATE TABLE fork_semantic_match(asset uuid,term text,epoch int,formal boolean);
CREATE TABLE fork_semantic_recipe(id text,epoch int);
CREATE TABLE fork_semantic_state(asset uuid,model text,image bytea);
CREATE TABLE album_asset("assetId" uuid,"albumId" uuid);
CREATE TABLE album(id uuid,"deletedAt" timestamp);
CREATE TABLE album_user("albumId" uuid,"userId" uuid)`)
	const id = "00000000-0000-0000-0000-000000000001"
	const owner = "00000000-0000-0000-0000-000000000002"
	const viewer = "00000000-0000-0000-0000-000000000003"
	exec(`INSERT INTO asset VALUES($1,$2,NULL,'timeline','active','IMAGE',NULL)`, id, owner)
	exec("INSERT INTO album VALUES($1,NULL)", id)
	exec("INSERT INTO album_asset VALUES($1,$1)", id)
	exec("INSERT INTO asset_face VALUES($1,$1,NULL,true)", id)
	exec("INSERT INTO person VALUES($1,$2,false)", id, owner)
	store := &AlbumStore{pool: pool}
	check := func(count, people int) {
		t.Helper()
		got, err := store.SharedIndex(ctx, viewer, []string{id})
		if err != nil || len(got) != count || (count > 0 && len(got[0].People) != people) {
			t.Fatalf("got %+v %v", got, err)
		}
	}
	check(0, 0)
	exec("INSERT INTO album_user VALUES($1,$2)", id, viewer)
	check(1, 0)
	exec("INSERT INTO person_user VALUES($1,$2,$3)", id, owner, viewer)
	check(1, 1)
	exec(`UPDATE person SET "isHidden"=true`)
	check(1, 0)
	exec("DELETE FROM album_user")
	check(0, 0)
}
