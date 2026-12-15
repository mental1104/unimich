package app

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/domain"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSemanticRecipeIdentity(t *testing.T) {
	c := domain.Concepts[0]
	sig := signature(c)
	c.ZH = "changed"
	c.Aliases = "other"
	if signature(c) != sig {
		t.Fatal("alias invalidated images")
	}
	c.Candidate += .001
	if signature(c) == sig {
		t.Fatal("threshold not invalidated")
	}
	if _, e := unit(make([]float32, 768)); e == nil {
		t.Fatal("zero vector accepted")
	}
}

// 用专用空 schema 模拟上游写入，覆盖失效、恢复、人工反馈及定向重算。
func TestSemanticIncremental(t *testing.T) {
	url := os.Getenv("UNIMICH_SEMANTIC_TEST_DSN")
	if url == "" {
		t.Skip("requires isolated vector database")
	}
	ctx := t.Context()
	cfg, e := pgxpool.ParseConfig(url)
	if e != nil {
		t.Fatal(e)
	}
	schema := "semantic_test_" + strings.ReplaceAll(domain.NewFutoUUID(), "-", "")
	cfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	cfg.MaxConns = 1
	p, e := pgxpool.NewWithConfig(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, e := p.Exec(ctx, sql, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec("create schema " + schema)
	defer exec("drop schema " + schema + " cascade")

	exec(`create table asset(id uuid primary key,checksum bytea,"originalFileName" text,"fileCreatedAt" timestamptz not null default now());
 create table smart_search("assetId" uuid primary key,embedding vector(768));
 create table asset_exif("assetId" uuid primary key,"fNumber" float8,"exposureTime" text,"timeZone" text)`)
	raw, e := os.ReadFile("../../db/maintenance/semantic-v1.sql")
	if e != nil {
		t.Fatal(e)
	}
	exec(string(raw))
	scan := semanticScan{}
	v := make([]float32, 768)
	v[0] = 1
	c := domain.Concept{ID: "test", Candidate: .1, Formal: .5, Version: 1}
	scan.rules = []semanticRule{{Concept: c, positive: v}}
	publish := func() {
		var err error
		scan.epoch, err = publishRules(ctx, p, scan.rules)
		if err != nil {
			t.Fatal(err)
		}
	}
	publish()
	id := domain.NewFutoUUID()
	exec("insert into asset values($1,'x','a.jpg')", id)
	exec("insert into asset_exif values($1,2,'1/100')", id)
	batch := func(want int) {
		t.Helper()
		n, e := scan.batch(ctx, p)
		if e != nil || n != want {
			t.Fatal(n, e)
		}
	}
	batch(0)
	exec("insert into smart_search values($1,$2::real[]::vector)", id, make([]float32, 768))
	if _, err := scan.batch(ctx, p); err == nil || scan.after != "" {
		t.Fatal("failed batch advanced cursor")
	}
	exec("delete from smart_search where \"assetId\"=$1", id)
	exec("insert into smart_search values($1,$2::real[]::vector)", id, v)
	batch(1)
	batch(0)
	exec("insert into fork_semantic_feedback values($1,$2,'test',false)", id, domain.NewFutoUUID())
	exec("update smart_search set embedding=embedding")
	batch(1)
	batch(0)
	scan.rules[0].Aliases = "alias"
	publish()
	batch(0)
	c.ID = "another"
	scan.rules = append(scan.rules, semanticRule{Concept: c, positive: v})
	publish()
	batch(1)
	batch(0)
	if scan.rules[0].epoch != 1 || scan.rules[1].epoch != 2 {
		t.Fatal("unrelated recipe changed")
	}
	scan.rules[1].Formal = 1
	publish()
	batch(1)
	var confirmed, candidates, feedback int
	if e = p.QueryRow(ctx, "select count(*) filter(where formal),count(*) filter(where not formal),(select count(*) from fork_semantic_feedback where not confirmed) from fork_semantic_match").Scan(&confirmed, &candidates, &feedback); e != nil || confirmed != 1 || candidates != 1 || feedback != 1 {
		t.Fatal(e, confirmed, candidates, feedback)
	}
}

func TestSemanticFormalEvidence(t *testing.T) {
	captured := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	sunset := semanticRule{Concept: domain.Concept{ID: "sunset"}}
	for zone, want := range map[string]bool{"UTC+8": true, "UTC": false, "": false, "invalid": false, "+12:00": false, "+06:00": true} {
		if sunset.accepts(nil, captured, zone) != want {
			t.Errorf("unexpected sunset for %q", zone)
		}
	}
	for _, tc := range []struct {
		id                 string
		accepted, rejected float32
	}{
		{"dog", -.06, .01}, {"golden_sunlit_snow_peaks", .098, .089}, {"starry_sky", .07, .05},
	} {
		r := semanticRule{Concept: domain.Concept{ID: tc.id}, support: &semanticRule{positive: []float32{1}}}
		if !r.accepts([]float32{tc.accepted}, captured, "") || r.accepts([]float32{tc.rejected}, captured, "") {
			t.Error(tc.id)
		}
	}
}
