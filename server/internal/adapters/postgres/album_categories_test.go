package postgres

import (
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
)

// 仅在独立的空测试库中建表，事务回滚后不留数据。
func TestEmptyAlbumGroupVisibility(t *testing.T) {
	if os.Getenv("UNIMICH_ALBUM_GROUP_TEST") != "isolated" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, "host=/var/run/postgresql user=postgres dbname=postgres")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `
 CREATE TABLE public.album(id int,"deletedAt" timestamp,"customGroupName" text);
 CREATE TABLE public.album_user("albumId" int,"userId" text);
 CREATE TABLE public.fork_search_preset("userId" text,"folderId" int);
 CREATE TABLE public.fork_search_preset_folder(id int,"userId" text,name text);
 CREATE TABLE public.fork_album_category(id text,"userId" text);
 CREATE TABLE public.fork_album_group_category("userId" text, "groupName" text,"categoryId" text);
 INSERT INTO public.fork_search_preset_folder VALUES(1,'owner','Winter');
 INSERT INTO public.fork_album_category VALUES('a','owner'),('b','other');
 INSERT INTO public.fork_album_group_category VALUES('owner','Winter','a'),('other','Winter','b');
 `)
	if err != nil {
		t.Fatal(err)
	}
	q := sqlcgen.New(tx)
	name := "Winter"
	for _, user := range []string{"owner", "other"} {
		visible, err := q.VisibleAlbumGroup(ctx, sqlcgen.VisibleAlbumGroupParams{UserId: user, CustomGroupName: &name})
		if err != nil || visible != (user == "owner") {
			t.Fatalf("visibility %s: %v %v", user, visible, err)
		}
		rows, err := q.AlbumCategoryGroups(ctx, user)
		if err != nil || (user == "owner" && (len(rows) != 1 || rows[0].CategoryId != "a")) || (user == "other" && len(rows) != 0) {
			t.Fatalf("groups %s: %v %v", user, rows, err)
		}
	}
}

// 专用空库中验证跨分区重名、默认分区冲突保护和不同账号的独立显示名。
func TestAlbumGroupNamespace(t *testing.T) {
	if os.Getenv("UNIMICH_ALBUM_GROUP_TEST") != "isolated" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := t.Context()
	pool, e := pgxpool.New(ctx, "host=/var/run/postgresql user=postgres dbname=album_scope_test")
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	_, e = pool.Exec(ctx, `
 CREATE TABLE public."user"(id text PRIMARY KEY);
 CREATE TABLE public.album(id int,"deletedAt" timestamp,"customGroupName" text);
 CREATE TABLE public.album_user("albumId" int,"userId" text);
 CREATE TABLE public.fork_search_preset("userId" text,"folderId" int);
 CREATE TABLE public.fork_search_preset_folder(id int,"userId" text,name text);
 CREATE TABLE public.fork_album_category(id text,"userId" text,name text);
 CREATE TABLE public.fork_album_group_category("userId" text,"groupName" text,"categoryId" text,PRIMARY KEY("userId","groupName"));
 CREATE TABLE public.user_metadata("userId" text,key text,value jsonb,PRIMARY KEY("userId",key));
 INSERT INTO public."user" VALUES('owner'),('other');
 INSERT INTO public.fork_search_preset_folder VALUES(1,'owner','Winter'),(2,'owner','Winter (2)'),(3,'other','Winter (2)');
 INSERT INTO public.fork_album_category VALUES('a','owner','Trips');
 `)
	if e != nil {
		t.Fatal(e)
	}
	s := MediaStore{pool: pool, q: sqlcgen.New(pool)}
	category, label := "a", "Winter"
	ok, e := s.AssignAlbumCategory(ctx, "owner", "Winter (2)", &category, &label)
	if !ok || e != nil {
		t.Fatal(e)
	}
	state, e := s.AlbumCategoryState(ctx, "owner")
	if e != nil || len(state.Groups) != 1 || state.Labels["Winter (2)"] != label {
		t.Fatalf("%+v %v", state, e)
	}
	if _, e = s.AssignAlbumCategory(ctx, "owner", "Winter (2)", nil, nil); !errors.Is(e, ports.ErrAlbumCategoryConflict) {
		t.Fatal(e)
	}
	if _, e = s.DeleteAlbumCategory(ctx, "owner", "a"); !errors.Is(e, ports.ErrAlbumCategoryConflict) {
		t.Fatal(e)
	}
	state, e = s.AlbumCategoryState(ctx, "other")
	if e != nil || len(state.Groups) != 0 || len(state.Labels) != 0 {
		t.Fatalf("%+v %v", state, e)
	}
}
