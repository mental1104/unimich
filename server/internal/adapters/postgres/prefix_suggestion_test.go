package postgres

import (
	"math"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSuggestPrefixes(t *testing.T) {
	url := os.Getenv("UNIMICH_COLLECTION_TEST_URL")
	if url == "" {
		t.Skip("requires isolated PostgreSQL with vector and f_unaccent")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var ready bool
	if err = pool.QueryRow(ctx, `SELECT to_regtype('vector') IS NOT NULL AND to_regprocedure('f_unaccent(text)') IS NOT NULL`).Scan(&ready); err != nil {
		t.Fatal(err)
	}
	if !ready {
		t.Skip("requires isolated PostgreSQL with vector and f_unaccent")
	}
	_, err = pool.Exec(ctx, `
 CREATE TEMP TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid, "deletedAt" timestamptz, visibility text, type text,"originalPath" text, "originalFileName" text);
 CREATE TEMP TABLE fork_search_preset(id uuid PRIMARY KEY,"userId" uuid,conditions jsonb);
 CREATE TEMP TABLE smart_search("assetId" uuid PRIMARY KEY,embedding vector(2));
 CREATE FUNCTION pg_temp.id(i int) RETURNS uuid LANGUAGE sql AS $$ SELECT lpad(i::text,32,'0')::uuid $$;
 INSERT INTO fork_search_preset SELECT pg_temp.id(i),pg_temp.id(CASE i WHEN 3 THEN 99 ELSE 88 END),
   jsonb_build_object('directory',jsonb_build_object('path',CASE i WHEN 4 THEN '/test2' ELSE '/test' END,'recursive',true),
     'fileName',jsonb_build_object('operator','startsWith','values',jsonb_build_array(i||'_')))
   || CASE i WHEN 5 THEN '{"rating":4}'::jsonb ELSE '{}'::jsonb END
 FROM generate_series(1,5)i;
 INSERT INTO asset SELECT pg_temp.id(i),pg_temp.id(CASE i WHEN 7 THEN 99 ELSE 88 END),
   CASE i WHEN 8 THEN now() END,CASE i WHEN 9 THEN 'locked' ELSE 'timeline' END,
   CASE i WHEN 10 THEN 'VIDEO' ELSE 'IMAGE' END,
   CASE i WHEN 11 THEN '/test2/a' WHEN 12 THEN '/test/nested/b' ELSE '/test/a' END,
   CASE i WHEN 1 THEN '1_a' WHEN 2 THEN '1_b' WHEN 3 THEN '2_a'
   WHEN 4 THEN '1Xa' WHEN 5 THEN '3_a' WHEN 6 THEN '5_a' ELSE 'sample' END
 FROM generate_series(1,14)i;
 INSERT INTO smart_search SELECT pg_temp.id(i),CASE i WHEN 1 THEN '[1,1]'::vector WHEN 2 THEN '[1,-1]'::vector
   WHEN 3 THEN '[0,1]'::vector WHEN 5 THEN '[0,1]'::vector WHEN 13 THEN '[0,0]'::vector ELSE '[4,3]'::vector END
 FROM generate_series(1,13)i;
 `)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	if err = pool.QueryRow(ctx, "SELECT array_agg(id::text ORDER BY id) FROM asset").Scan(&ids); err != nil {
		t.Fatal(err)
	}
	const owner = "00000000-0000-0000-0000-000000000088"
	s := MediaStore{pool: pool}
	items, err := s.SuggestPrefixes(ctx, owner, ids[0], ids)
	if err != nil || len(items) != 3 {
		t.Fatal(items, err)
	}
	// 1_ 只匹配下划线，不能把 1Xa 当成样本。第三个规则属于别人，第五个还有额外筛选。
	if items[0].ID != ids[3] || items[0].PresetID != ids[0] || math.Abs(items[0].Score-.8) > 1e-6 || math.Abs(items[0].Margin-.2) > 1e-6 ||
		items[1].ID != ids[4] || items[1].PresetID != ids[1] || items[2].ID != ids[5] {
		t.Fatal(items)
	}
	for _, seed := range []string{ids[2], ids[3], ids[4]} {
		items, err = s.SuggestPrefixes(ctx, owner, seed, ids)
		if err != nil || len(items) != 0 {
			t.Fatal(seed, items, err)
		}
	}
	// 同一本里 1_a 同时命中两个前缀，3_a 通过第三个前缀成为样本。两种 seed 的结果必须相同。
	if _, err = pool.Exec(ctx, `UPDATE fork_search_preset SET conditions=jsonb_set(conditions,'{fileName,values}','["1_","1_a","3_"]') WHERE id=pg_temp.id(1)`); err != nil {
		t.Fatal(err)
	}
	for _, seed := range ids[:2] {
		items, err = s.SuggestPrefixes(ctx, owner, seed, ids)
		if err != nil || len(items) != 2 {
			t.Fatal(items, err)
		}
		// 三张图的向量和应为 [2,1]，与 [4,3] 的余弦相似度为 11/(5√5)。
		expected := 11 / (5 * math.Sqrt(5))
		for i, item := range items {
			if item.ID != ids[3+2*i] || item.PresetID != ids[0] || math.Abs(item.Score-expected) > 1e-6 || math.Abs(item.Margin-(expected-.6)) > 1e-6 {
				t.Fatal(seed, items)
			}
		}
	}
	if _, err = pool.Exec(ctx, `DELETE FROM smart_search WHERE "assetId"=pg_temp.id(3)`); err != nil {
		t.Fatal(err)
	}
	if items, err = s.SuggestPrefixes(ctx, owner, ids[0], ids); err != nil || len(items) > 0 {
		t.Fatal("one center is insufficient", items, err)
	}
}
