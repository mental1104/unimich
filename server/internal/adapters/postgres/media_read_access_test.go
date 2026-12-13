package postgres

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
)

// 仅在专用空库中运行，事务结束后不保留测试关系。
func TestMediaReadAccess(t *testing.T) {
	if os.Getenv("UNIMICH_MEDIA_READ_TEST") != "isolated" {
		t.Skip("requires isolated postgres")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, "host=/var/run/postgresql user=postgres dbname=media_range_test")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(sql string) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	const owner = "00000000-0000-0000-0000-000000000001"
	const viewer = "00000000-0000-0000-0000-000000000002"
	const asset = "00000000-0000-0000-0000-000000000003"
	const motion = "00000000-0000-0000-0000-000000000004"
	exec(`CREATE TABLE public.asset(id uuid primary key,"ownerId" uuid,visibility text,"deletedAt" timestamptz,"livePhotoVideoId" uuid,"isExternal" boolean,"libraryId" uuid,"originalPath" text);
 CREATE TABLE public.asset_file("assetId" uuid,path text);
 INSERT INTO public.asset VALUES ('` + asset + `','` + owner + `','timeline',null,'` + motion + `',true,gen_random_uuid(),'/original');
 INSERT INTO public.asset_file VALUES ('` + asset + `','/preview');`)
	store := MediaStore{q: sqlcgen.New(tx)}
	check := func(user, id string, elevated, want bool) {
		t.Helper()
		got, err := store.CanReadMedia(ctx, user, id, elevated)
		if err != nil || got != want {
			t.Fatalf("read=%v want=%v err=%v", got, want, err)
		}
	}
	path := func(name string, want bool) {
		t.Helper()
		got, err := store.RegisteredExternalMedia(ctx, name)
		if err != nil || got != want {
			t.Fatalf("registered=%v want=%v err=%v", got, want, err)
		}
	}
	// 故意先不建共享表，确保本人读取不会执行共享查询。
	check(owner, asset, false, true)
	exec(`UPDATE public.asset SET visibility='locked'`)
	check(owner, asset, true, true)
	exec(`CREATE TABLE public.album(id uuid,"deletedAt" timestamptz);
 CREATE TABLE public.album_asset("albumId" uuid,"assetId" uuid);
 CREATE TABLE public.album_user("albumId" uuid,"userId" uuid);
 CREATE TABLE public."user"(id uuid,"deletedAt" timestamptz);
 CREATE TABLE public.partner("sharedById" uuid,"sharedWithId" uuid);
 INSERT INTO public."user" VALUES ('` + owner + `',null),('` + viewer + `',null);`)
	check(owner, asset, false, false)
	check(viewer, asset, true, false)
	exec(`UPDATE public.asset SET visibility='timeline'; INSERT INTO public.partner VALUES ('` + owner + `','` + viewer + `')`)
	check(viewer, asset, false, true)
	exec(`DELETE FROM public.partner; INSERT INTO public.album VALUES(gen_random_uuid(),null);
 INSERT INTO public.album_asset SELECT id,'` + asset + `' FROM public.album;
 INSERT INTO public.album_user SELECT id,'` + viewer + `' FROM public.album`)
	check(viewer, asset, false, true)
	check(viewer, motion, false, true)
	exec(`DELETE FROM public.album_user`)
	check(viewer, asset, false, false)
	path("/original", true)
	path("/preview", true)
	path("/unknown", false)
	exec(`UPDATE public.asset SET "isExternal"=false`)
	path("/original", false)
	path("/preview", false)
	exec(`UPDATE public.asset SET "isExternal"=true,"libraryId"=null`)
	path("/original", false)
	path("/preview", false)
}
