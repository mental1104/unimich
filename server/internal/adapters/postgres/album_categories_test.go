package postgres

import (
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/ports"
	"maps"
	"os"
	"slices"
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
 CREATE TABLE public.album(id uuid,"deletedAt" timestamp,"customGroupName" text);
 CREATE TABLE public.album_user("albumId" uuid,"userId" text);
 CREATE TABLE public.fork_search_preset(id uuid, "userId" text,"folderId" int);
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

	t.Run("headings", func(t *testing.T) {
		const regular = "01000000-0000-4000-8000-000000000001"
		const smart = "smart:02000000-0000-4000-8000-000000000002"
		const group = "Winter (2)"
		exec := func(q string) {
			t.Helper()
			if _, e := pool.Exec(ctx, q); e != nil {
				t.Fatal(e)
			}
		}
		exec(`INSERT INTO public.album VALUES('01000000-0000-4000-8000-000000000001',NULL,'Winter (2)');
  INSERT INTO public.album_user SELECT id,'owner' FROM public.album;
  INSERT INTO public.album_user SELECT id,'other' FROM public.album;
  INSERT INTO public.fork_search_preset VALUES ('02000000-0000-4000-8000-000000000002','owner',2);
  INSERT INTO public.user_metadata VALUES('owner','fork-timeline:example','true');`)
		set := func(user, scope, title string, want bool, keys ...string) {
			t.Helper()
			if ok, err := s.SetAlbumHeading(ctx, user, scope, keys, title); err != nil || ok != want {
				t.Fatalf("%v %v", ok, err)
			}
		}
		check := func(user string, want map[string]string) {
			t.Helper()
			state, err := s.AlbumCategoryState(ctx, user)
			if err != nil || !maps.Equal(state.Headings, want) {
				t.Fatalf("%+v %v", state, err)
			}
			if user == "owner" && (len(state.TimelineExclusions) != 1 || state.TimelineExclusions[0] != "example") {
				t.Fatal(state)
			}
		}
		check("owner", nil)
		set("owner", "Winter", "City", false, regular, smart)
		set("owner", group, "City", true, regular, smart)
		check("owner", map[string]string{regular: "City", smart: "City"})
		check("other", nil)
		set("other", group, "Private", false, regular, smart)
		check("other", nil)
		set("other", group, "Private", true, regular)
		set("owner", group, "New", true, smart)
		check("owner", map[string]string{regular: "City", smart: "New"})
		set("owner", group, "", true, regular)
		set("owner", group, "", true, regular)
		check("owner", map[string]string{smart: "New"})
		check("other", map[string]string{regular: "Private"})
		exec(`UPDATE public.album SET "customGroupName"='Winter'`)
		set("owner", group, "", false, regular, smart)
		check("owner", map[string]string{smart: "New"})
		check("other", nil)
		exec(`UPDATE public.fork_search_preset SET "folderId"=1`)
		check("owner", nil)
		set("owner", "Winter", "New", true, regular, smart)
		exec(`DELETE FROM public.album_user WHERE "userId"='owner'; DELETE FROM public.fork_search_preset`)
		check("owner", nil)
		exec(`UPDATE public.album SET "deletedAt"=now()`)
		set("other", "Winter", "Title", false, regular)
	})

	t.Run("heading order", func(t *testing.T) {
		const group = "Winter (2)"
		const a = "10000000-0000-4000-8000-000000000001"
		const b = "10000000-0000-4000-8000-000000000002"
		const c = "10000000-0000-4000-8000-000000000003"
		const d = "smart:10000000-0000-4000-8000-000000000004"
		exec := func(query string) {
			t.Helper()
			if _, err := pool.Exec(ctx, query); err != nil {
				t.Fatal(err)
			}
		}
		exec(`INSERT INTO album VALUES
 ('10000000-0000-4000-8000-000000000001',NULL,'Winter (2)'),
 ('10000000-0000-4000-8000-000000000002',NULL,'Winter (2)'),
 ('10000000-0000-4000-8000-000000000003',NULL,'Winter (2)');
 INSERT INTO album_user SELECT a.id,u.id FROM album a CROSS JOIN "user" u WHERE a."deletedAt" IS NULL;
 INSERT INTO fork_search_preset VALUES('10000000-0000-4000-8000-000000000004','owner',2)`)
		set := func(title string, keys ...string) {
			t.Helper()
			if ok, err := s.SetAlbumHeading(ctx, "owner", group, keys, title); err != nil || !ok {
				t.Fatalf("set %v %v", ok, err)
			}
		}
		reorder := func(user, grp string, want bool, titles ...string) {
			t.Helper()
			if ok, err := s.SetAlbumHeadingOrder(ctx, user, grp, titles); err != nil || ok != want {
				t.Fatalf("reorder %v %v %v", titles, ok, err)
			}
		}
		check := func(user string, want ...string) map[string]string {
			t.Helper()
			state, err := s.AlbumCategoryState(ctx, user)
			if err != nil || !slices.Equal(state.HeadingOrders[group], want) || (len(want) == 0 && len(state.HeadingOrders) != 0) {
				t.Fatalf("order %+v want %v, %v", state, want, err)
			}
			return state.Headings
		}
		set("City", a, b)
		set("Lake", c)
		set("Hill", d)
		before := check("owner")
		reorder("owner", group, true, "Lake", "Hill", "City")
		reorder("owner", group, true, "City", "Lake")
		reorder("owner", group, false, "City", "Missing")
		reorder("owner", group, false, "City", "City")
		reorder("owner", "Winter", false, "Lake", "City")
		reorder("other", group, false, "Lake", "City")
		check("other")
		if got := check("owner", "City", "Hill", "Lake"); !maps.Equal(got, before) {
			t.Fatalf("headings changed %+v", got)
		}
		set("Town", a, b)
		check("owner", "Town", "Hill", "Lake")
		set("Town", a, b)
		set("Park", a)
		check("owner", "Town", "Hill", "Lake")
		reorder("owner", group, true, "Park", "Hill")
		check("owner", "Town", "Park", "Lake", "Hill")
		set("Lake", b)
		check("owner", "Park", "Lake", "Hill")
		exec(`UPDATE fork_search_preset SET "folderId"=1 WHERE id='10000000-0000-4000-8000-000000000004'`)
		reorder("owner", group, false, "Hill", "Park")
		check("owner", "Park", "Lake")
		set("", a, b, c)
		check("owner")
	})
}
