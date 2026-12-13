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
}
