package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestEditorResultMembership(t *testing.T) {
	url := os.Getenv("UNIMICH_COLLECTION_TEST_URL")
	if url == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := context.Background()
	db, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	_, err = db.Exec(ctx, `
 CREATE TEMP TABLE asset(id int,type text,"ownerId" int);
 CREATE TEMP TABLE fork_photo_edit_version(id int,"assetId" int,"ownerId" int,kind text,editor text,note text,"committedAt" timestamp);
 INSERT INTO asset SELECT i,case when i=6 then 'VIDEO' else 'IMAGE' end,1 FROM generate_series(1,8) i;
 INSERT INTO fork_photo_edit_version VALUES
 (2,1,1,'upload','other','Affinity',now()),
 (3,1,1,'upload','other','Lightroom Classic',now()),
 (4,1,1,'upload','other','Affinity',null),
 (5,1,2,'upload','other','Affinity',now()),
 (6,1,1,'upload','other','Affinity',now()),
 (7,1,1,'upload','other','Affinity test',now()),
 (8,1,1,'original','other','Lightroom Classic',now());`)
	if err != nil {
		t.Fatal(err)
	}
	for field, want := range map[string]int{"forkAffinityResult": 2, "forkLightroomResult": 3} {
		p, ok := mediaSearchPredicate(field, "")
		if !ok {
			t.Fatal(field)
		}
		var got int
		if err := db.QueryRow(ctx, "SELECT sum(id) FROM asset WHERE "+p).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d, err %v", field, got, err)
		}
	}
}
