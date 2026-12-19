package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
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
 INSERT INTO asset SELECT i,case when i=6 then 'VIDEO' else 'IMAGE' end,1 FROM generate_series(1,14) i;
 INSERT INTO fork_photo_edit_version VALUES
 (2,1,1,'upload','other','Affinity',now()),
 (3,1,1,'upload','other','Lightroom Classic',now()),
 (4,1,1,'upload','other','Affinity',null),
 (5,1,2,'upload','other','Affinity',now()),
 (6,1,1,'upload','other','Affinity',now()),
 (7,1,1,'upload','other','Affinity test',now()),
 (8,1,1,'original','other','Lightroom Classic',now());
 INSERT INTO fork_photo_edit_version
 SELECT i,1,CASE WHEN i=12 THEN 2 ELSE 1 END,CASE WHEN i=13 THEN 'original' ELSE 'upload' END,
 CASE WHEN i=14 THEN 'other' ELSE 'lightroom' END,
 'LR 11111111-2222-4333-8444-555555555555 ' || repeat('a',CASE WHEN i=11 THEN 63 ELSE 64 END),
 CASE WHEN i=10 THEN null ELSE now() END FROM generate_series(9,14) i;`)
	if err != nil {
		t.Fatal(err)
	}
	for field, want := range map[string]int{"forkAffinityResult": 2, "forkLightroomResult": 12} {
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

func TestPhotoVersionsOverThree(t *testing.T) {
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
 CREATE TEMP TABLE asset(id int, "stackId" int, "ownerId" int, visibility text, type text, "deletedAt" timestamp);
 INSERT INTO asset SELECT i,1,1,'timeline','IMAGE',null FROM generate_series(1,3) i;
 INSERT INTO asset VALUES (4,1,1,'timeline','IMAGE',now()),(5,1,1,'timeline','VIDEO',null),
 (6,1,2,'timeline','IMAGE',null),(7,1,1,'locked','IMAGE',null),(8,1,1,'archive','IMAGE',null);
 INSERT INTO asset SELECT i,null,1,'timeline','IMAGE',null FROM generate_series(9,13) i;`)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := mediaSearchPredicate("forkPhotoVersionsOverThree", "")
	if !ok {
		t.Fatal("missing version predicate")
	}
	check := func(extra string, want int) {
		t.Helper()
		var got int
		if err := db.QueryRow(ctx, "SELECT count(*) FROM asset WHERE "+p+extra).Scan(&got); err != nil || got != want {
			t.Fatalf("got %d, want %d, err %v", got, want, err)
		}
	}
	check("", 0)
	if _, err = db.Exec(ctx, `UPDATE asset SET "deletedAt"=null WHERE id=4`); err != nil {
		t.Fatal(err)
	}
	check("", 4)
	check(" AND id=1", 1)
	for threshold, want := range map[int]int{0: 11, 1: 4, 3: 4, 4: 0, 5: 0} {
		b := searchSQL{}
		pred, err := b.structuredCondition(domain.SearchCondition{Field: "forkVersionCount", Operator: "gt", Value: domain.SearchValue{Kind: domain.SearchNumber, Number: float64(threshold)}})
		if err != nil || !b.versionFilter {
			t.Fatal("missing stack metadata", err)
		}
		var got int
		if err = db.QueryRow(ctx, "SELECT count(*) FROM asset WHERE "+pred, b.args...).Scan(&got); err != nil || got != want {
			t.Fatalf("threshold %d: got %d, want %d, err %v", threshold, got, want, err)
		}
	}
}
