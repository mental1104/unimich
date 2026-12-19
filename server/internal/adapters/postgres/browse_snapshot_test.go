package postgres

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"testing"
)

func TestBrowseSnapshotJSONB(t *testing.T) {
	if os.Getenv("UNIMICH_BROWSE_TEST") != "isolated" {
		t.Skip("requires isolated postgres")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, "host=/var/run/postgresql user=postgres dbname=browse_test")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err = pool.Exec(ctx, `CREATE TABLE public.user_metadata ("userId" text,key text,value jsonb,PRIMARY KEY ("userId",key))`); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, "DROP TABLE public.user_metadata")
	s := NewIdentityStore(pool)
	const a = "album:a"
	save := func(scope, k, v string, initial bool) {
		if err := s.MergeBrowseSnapshot(ctx, "u", scope, map[string]string{k: v}, initial); err != nil {
			t.Fatal(err)
		}
	}
	save("map", "cityMinimum", "20", true)
	save("map", "cityMinimum", "100", false)
	save("map", "cityMinimum", "50", true)
	if got, err := s.BrowseSnapshot(ctx, "u", "map"); err != nil || got["cityMinimum"] != "100" {
		t.Fatal(got, err)
	}
	if got, err := s.BrowseSnapshot(ctx, "other", "map"); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	const org = "album-organization"
	if _, err = pool.Exec(ctx, `INSERT INTO user_metadata VALUES('u','fork-keep-pending:old','true')`); err != nil {
		t.Fatal(err)
	}
	save(org, "group:Camera", "false", false)
	gotOrg, err := s.BrowseSnapshot(ctx, "u", org)
	if err != nil || gotOrg["smart:old"] != "false" || gotOrg["group:Camera"] != "false" {
		t.Fatal(gotOrg, err)
	}
	save(org, "smart:old", "inherit", false)
	gotOrg, err = s.BrowseSnapshot(ctx, "u", org)
	if err != nil || gotOrg["smart:old"] != "inherit" || gotOrg["group:Camera"] != "false" {
		t.Fatal(gotOrg, err)
	}
	if other, err := s.BrowseSnapshot(ctx, "other", org); err != nil || len(other) != 0 {
		t.Fatal(other, err)
	}
	save(a, "sort", "random", false)
	save(a, "ratings", "5,0", false)
	save(a, "sort", "oldest", true)
	save("person:a", "sort", "oldest", false)
	save("album:smart:a", "sort", "latest", true)
	for scope, want := range map[string]string{a: "random", "person:a": "oldest", "album:smart:a": "latest", "album:b": ""} {
		got, err := s.BrowseSnapshot(ctx, "u", scope)
		if err != nil || got["sort"] != want || (scope == a && got["ratings"] != "5,0") {
			t.Fatal(got, err)
		}
	}
	if got, err := s.BrowseSnapshot(ctx, "other", a); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	for _, v := range []string{"true", "true", "false"} {
		save("people-ignored", "p", v, false)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT jsonb_array_length(value->'events') FROM user_metadata WHERE key='fork-browse:people-ignore-history' AND "userId"='u'`).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
	if got, err := s.BrowseSnapshot(ctx, "u", "people-ignored"); err != nil || got["p"] != "false" {
		t.Fatal(got, err)
	}
	if got, err := s.BrowseSnapshot(ctx, "other", "people-ignored"); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}
