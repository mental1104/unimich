package postgres

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/domain"
	"os"
	"testing"
)

func TestTagUsage(t *testing.T) {
	if os.Getenv("UNIMICH_TAG_TEST") != "isolated" {
		t.Skip("requires isolated tag_test")
	}
	ctx := t.Context()
	p, err := pgxpool.New(ctx, "host=/var/run/postgresql user=postgres dbname=tag_test")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	run := func(sql string) {
		t.Helper()
		if _, err := p.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	run(`CREATE TABLE tag_asset("assetId" uuid,"tagId" uuid,primary key("assetId","tagId"));
 CREATE TABLE tag(id uuid,"userId" uuid);
 CREATE TABLE asset(id uuid,"ownerId" uuid,visibility text,"deletedAt" timestamptz,checksum bytea);
 CREATE TABLE fork_semantic_match(asset uuid,source text,term text,formal boolean,epoch int);
 CREATE TABLE fork_semantic_state(asset uuid,image bytea,model text);
 CREATE TABLE fork_semantic_recipe(id text,epoch int);
 CREATE TABLE fork_semantic_feedback(asset uuid,owner uuid,term text);
 INSERT INTO tag VALUES(md5('tag')::uuid,md5('owner')::uuid);
 INSERT INTO asset SELECT md5(n::text)::uuid,md5(case when n=4 then 'other' else 'owner' end)::uuid,case when n=3 then 'locked' else 'timeline' end,null,'x' FROM generate_series(1,4)n;
 INSERT INTO tag_asset SELECT id,md5('tag')::uuid FROM asset WHERE id<>md5('2')::uuid;
 INSERT INTO fork_semantic_recipe VALUES('portrait',1);
 INSERT INTO fork_semantic_match SELECT id,'clip','portrait',true,1 FROM asset;
 INSERT INTO fork_semantic_state SELECT id,checksum,'` + domain.SemanticModel + `' FROM asset;
 INSERT INTO fork_semantic_feedback VALUES(md5('1')::uuid,md5('owner')::uuid,'portrait');`)
	sql, err := os.ReadFile("../../../db/maintenance/tag-source.sql")
	if err != nil {
		t.Fatal(err)
	}
	run(string(sql))
	s := &MediaStore{pool: p}
	var owner, tag, a, b string
	if err = p.QueryRow(ctx, "select md5('owner')::uuid::text,md5('tag')::uuid::text,md5('1')::uuid::text,md5('2')::uuid::text").Scan(&owner, &tag, &a, &b); err != nil {
		t.Fatal(err)
	}
	if s.AddTagAssets(ctx, tag, []string{b}, "invalid") == nil {
		t.Fatal("constraint")
	}
	ids, err := s.BulkTagAssets(ctx, []string{tag}, []string{a, b}, "manual")
	if err != nil || len(ids) != 1 || ids[0] != b {
		t.Fatal(ids, err)
	}
	if s.AddTagAssets(ctx, tag, []string{b}, "api") == nil {
		t.Fatal("duplicate")
	}
	got, err := s.TagUsage(ctx, owner)
	if err != nil || len(got) != 3 {
		t.Fatal(got, err)
	}
	want := map[string]int64{"manual": 1, "unknown": 1, "clip": 1}
	for _, v := range got {
		if (v.Source == "clip" && v.DAGNode != "semantic") || (v.Source != "clip" && v.DAGNode != "") {
			t.Fatal(v)
		}
		if want[v.Source] != v.Count {
			t.Fatal(got)
		}
		delete(want, v.Source)
	}
	if len(want) != 0 {
		t.Fatal(want)
	}
	run("DELETE FROM tag_asset")
	var count int
	if err = p.QueryRow(ctx, "select count(*) from fork_asset_tag_source").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}
