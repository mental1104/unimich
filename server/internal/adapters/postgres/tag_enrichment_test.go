package postgres

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/transport/httpapi"
	"os"
	"testing"
)

// 仅在临时容器的空库中显式运行。
func TestTagEnrichment(t *testing.T) {
	if os.Getenv("UNIMICH_ENRICH_TEST") != "isolated" {
		t.Skip("requires isolated enrich_test")
	}
	ctx := context.Background()
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	p, e := pgxpool.New(ctx, "host=/var/run/postgresql user=postgres dbname=enrich_test")
	check(e)
	defer p.Close()
	exec := func(q string) { t.Helper(); _, e := p.Exec(ctx, q); check(e) }
	exec(`CREATE TABLE "user"(id uuid primary key,"deletedAt" timestamptz);
 CREATE TABLE partner("sharedById" uuid,"sharedWithId" uuid,"inTimeline" boolean);
 CREATE TABLE tag(id uuid primary key,"userId" uuid);
 CREATE TABLE asset(id uuid primary key,"ownerId" uuid,visibility text,type text,"createdAt" timestamptz default now(),"updatedAt" timestamptz default now(),"fileCreatedAt" timestamptz,"deletedAt" timestamptz,"isFavorite" bool);
 CREATE TABLE asset_job_status("assetId" uuid,"metadataExtractedAt" timestamptz);
 CREATE TABLE asset_exif("assetId" uuid,"updatedAt" timestamptz);
 CREATE TABLE tag_asset("assetId" uuid,"tagId" uuid);
 INSERT INTO "user" VALUES(md5('1')::uuid),(md5('2')::uuid);
 INSERT INTO tag VALUES(md5('3')::uuid,md5('1')::uuid);
 INSERT INTO asset(id,"ownerId",visibility,type,"isFavorite") SELECT md5(n::text)::uuid,md5(case when n=2 then '2' else '1' end)::uuid,case when n=3 then 'locked' else 'timeline' end,'IMAGE',true FROM generate_series(1,4)n;
 INSERT INTO asset_job_status SELECT id,now() FROM asset WHERE id<>md5('4')::uuid;
 INSERT INTO tag_asset VALUES(md5('1')::uuid,md5('3')::uuid)`)
	sql, e := os.ReadFile("../../../db/maintenance/tag-enrichment.sql")
	check(e)
	exec(string(sql))
	s := &MediaStore{pool: p}
	s.smartFilter = func(raw []byte) (domain.StructuredSearch, error) { return httpapi.SmartShareFilter(raw) }
	const owner = "c4ca4238-a0b9-2382-0dcc-509a6f75849b"
	d := domain.TagRuleDraft{TagID: "eccbc87e-4b5c-e2fe-2830-8fd9f2a7baf3", Name: "A", Conditions: []byte(`{"mediaType":"image","isFavorite":true}`), History: true}
	v, e := s.PreviewTagRule(ctx, owner, d, false)
	check(e)
	if v.Count != 1 || v.Existing != 1 || len(v.Samples) != 1 || v.Samples[0] != owner {
		t.Fatal(v)
	}
	if _, e = s.PreviewTagRule(ctx, owner, d, true); e == nil {
		t.Fatal("stale preview")
	}
	save := func() {
		v, e := s.PreviewTagRule(ctx, owner, d, false)
		check(e)
		d.Preview = v.Revision
		_, e = s.PreviewTagRule(ctx, owner, d, true)
		check(e)
	}
	save()
	run := func() {
		t.Helper()
		ran, e := s.enrichNext(ctx)
		check(e)
		if !ran {
			t.Fatal("expected due rule")
		}
	}
	run()
	list := func() domain.TagRule { r, e := s.ListTagRules(ctx, owner); check(e); return r[0] }
	r := list()
	if r.Matches != 1 || r.DAGNode != "enrichment" {
		t.Fatal(r)
	}
	other := "c81e728d-9d4c-2f63-af06-7f89cc14862c"
	ids, e := s.TagRuleResults(ctx, other, r.ID, "", false)
	check(e)
	if len(ids) != 0 || s.ChangeTagRule(ctx, other, r.ID, "delete") == nil {
		t.Fatal("owner isolation")
	}
	change := func(cmd string) { check(s.ChangeTagRule(ctx, owner, r.ID, cmd)) }
	change("pause")
	ran, e := s.enrichNext(ctx)
	check(e)
	if ran {
		t.Fatal("paused")
	}
	exec(`UPDATE asset SET "isFavorite"=false,"updatedAt"=now() WHERE id=md5('1')::uuid`)
	change("resume")
	run()
	if empty := list(); empty.Matches != 0 || empty.DAGNode != "" {
		t.Fatal("withdraw")
	}
	change("delete")
	d.History = false
	save()
	exec(`INSERT INTO asset_job_status VALUES(md5('4')::uuid,now());INSERT INTO asset(id,"ownerId",visibility,type,"isFavorite") VALUES(md5('5')::uuid,md5('1')::uuid,'timeline','IMAGE',true);INSERT INTO asset_job_status VALUES(md5('5')::uuid,now())`)
	run()
	r = list()
	change("retry")
	run()
	if list().Matches != 1 {
		t.Fatal("future only")
	}
	change("delete")
	var n int
	check(p.QueryRow(ctx, "SELECT (SELECT count(*) FROM tag_asset)-(SELECT count(*) FROM fork_tag_match)").Scan(&n))
	if n != 1 {
		t.Fatal(n)
	}
	exec(`ALTER TABLE tag_asset ADD PRIMARY KEY ("assetId","tagId");
 CREATE TABLE fork_asset_tag_source("assetId" uuid,"tagId" uuid,source text,FOREIGN KEY("assetId","tagId") REFERENCES tag_asset ON DELETE CASCADE);
 INSERT INTO tag VALUES(md5('6')::uuid,md5('1')::uuid)`)
	d.AutoTag = true
	d.Exclusive = true
	d.Conditions = []byte(`{"anyOf":[{"mediaType":"image"},{"mediaType":"video"}]}`)
	save()
	first := list()
	d.TagID = "1679091c-5a88-0faf-6fb5-e6087eb1b2dc"
	d.Name = "B"
	d.Conditions = []byte(`{"isFavorite":true}`)
	save()
	exec(`INSERT INTO asset(id,"ownerId",visibility,type,"isFavorite") SELECT md5(n::text)::uuid,md5(case when n=10 then '2' else '1' end)::uuid,case when n=11 then 'locked' else 'timeline' end,case when n=7 then 'VIDEO' else 'IMAGE' end,n=8 FROM generate_series(7,11)n;
 INSERT INTO asset_job_status SELECT id,now() FROM asset WHERE id<>md5('9')::uuid AND id NOT IN (SELECT "assetId" FROM asset_job_status);
 UPDATE asset_job_status SET "metadataExtractedAt"=now()`)
	run()
	count := func(want int) {
		t.Helper()
		check(p.QueryRow(ctx, `SELECT count(*) FROM fork_asset_tag_source WHERE source='rule'`).Scan(&n))
		if n != want {
			t.Fatalf("got %d links, expected %d", n, want)
		}
	}
	count(1)
	review, e := s.TagRuleResults(ctx, owner, first.ID, "", true)
	check(e)
	if len(review) != 1 || review[0] != "c9f0f895-fb98-ab91-59f5-1fd0297e236d" {
		t.Fatal(review)
	}
	exec(`INSERT INTO asset_job_status VALUES(md5('9')::uuid,now());UPDATE fork_tag_rule SET due=now()`)
	run()
	count(2)
	exec(`DELETE FROM tag_asset WHERE "assetId"=md5('7')::uuid;UPDATE fork_tag_rule SET due=now(),sweep=NULL`)
	run()
	count(1)
	check(s.ChangeTagRule(ctx, owner, first.ID, "delete"))
	count(1)
}
