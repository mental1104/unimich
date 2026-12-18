package postgres

import (
	"crypto/sha256"
	"fmt"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/domain"
)

func TestResolveScope(t *testing.T) {
	in := domain.MediaCreate{PersonalUpload: true, Visibility: "timeline", File: domain.StagedMedia{Type: "VIDEO"}, Metadata: []domain.Metadata{{Key: "unimich.editor", Value: []byte(`{"editor":"Resolve","resolve":{"project":"00000000-0000-4000-8000-000000000001","timeline":"00000000-0000-4000-8000-000000000002"}}`)}}}
	if _, ok := resolveUpload(in); !ok {
		t.Fatal("missing reference")
	}
	in.PersonalUpload = false
	if _, ok := resolveUpload(in); ok {
		t.Fatal("shared upload")
	}
	in.PersonalUpload = true
	in.File.Type = "IMAGE"
	if _, ok := resolveUpload(in); ok {
		t.Fatal("image")
	}
}

func TestResolveLineage(t *testing.T) {
	url := os.Getenv("UNIMICH_RESOLVE_TEST_URL")
	if url == "" {
		t.Skip("isolated postgres only")
	}
	ctx := t.Context()
	db, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	fixture, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer fixture.Rollback(ctx)
	_, err = fixture.Exec(ctx, `create table asset(id uuid primary key,"ownerId" uuid,type text default 'VIDEO',visibility text default 'timeline',"libraryId" uuid,"stackId" uuid,"deletedAt" timestamp,"updatedAt" timestamp);
 create table asset_metadata("assetId" uuid,key text,value jsonb,"updatedAt" timestamp default clock_timestamp(),primary key("assetId",key));
 create table stack(id uuid primary key default gen_random_uuid(),"ownerId" uuid,"primaryAssetId" uuid);`)
	if err != nil {
		t.Fatal(err)
	}
	id := func(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }
	for i, row := range [][4]int{{9, 10, 11, 0}, {9, 10, 12, 1}, {9, 10, 13, 2}, {9, 10, 11, 1}, {8, 10, 11, 0}, {9, 20, 12, 0}, {9, 10, 11, 4}} {
		tx, e := fixture.Begin(ctx)
		if e != nil {
			t.Fatal(e)
		}
		owner, child := id(row[0]), id(i+1)
		if _, e = tx.Exec(ctx, `insert into asset(id,"ownerId") values($1,$2)`, child, owner); e != nil {
			t.Fatal(e)
		}
		if e = appendResolveVersion(ctx, tx, owner, child, resolveReference{id(row[1]), id(row[2])}); e != nil {
			t.Fatal(e)
		}
		var group, edge string
		if e = tx.QueryRow(ctx, `select coalesce("stackId"::text,''),coalesce(m.value->'parents'->>0,'') from asset a left join asset_metadata m on m."assetId"=a.id and m.key='fork.version-lineage' where a.id=$1`, child).Scan(&group, &edge); e != nil {
			t.Fatal(e)
		}
		if row[3] == 0 {
			if group != "" || edge != "" {
				t.Fatal("unexpected group")
			}
		} else if group == "" || edge != fmt.Sprintf("%x", sha256.Sum256([]byte(group+":"+id(row[3])))) {
			t.Fatalf("wrong parent for %s", child)
		}
		if e = tx.Commit(ctx); e != nil {
			t.Fatal(e)
		}
	}
}
