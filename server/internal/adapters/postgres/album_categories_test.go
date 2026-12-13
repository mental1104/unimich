package postgres

import (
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
