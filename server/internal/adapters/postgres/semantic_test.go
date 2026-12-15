package postgres

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"os"
	"testing"
)

// 仅构造临时表，所有测试 SQL 和查询在同一隔离连接执行。
func TestSemanticOfflineDatabase(t *testing.T) {
	url := os.Getenv("UNIMICH_SEMANTIC_TEST_DSN")
	if url == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := t.Context()
	cfg, e := pgxpool.ParseConfig(url)
	if e != nil {
		t.Fatal(e)
	}
	cfg.MaxConns = 1
	p, e := pgxpool.NewWithConfig(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	_, e = p.Exec(ctx, `create temp table asset(id uuid primary key,checksum bytea,"ownerId" uuid,visibility text,"deletedAt" timestamptz,"originalPath" text,"originalFileName" text);
 create temp table asset_exif("assetId" uuid,description text,city text,state text,country text,rating int,model text,"lensModel" text);
 create temp table "user"(id uuid,"deletedAt" timestamptz);
 create temp table partner("sharedById" uuid,"sharedWithId" uuid,"inTimeline" boolean);
 create temp table ocr_search("assetId" uuid,text text);
 create temp table tag(id uuid,"userId" uuid,value text);
 create temp table tag_asset("tagId" uuid,"assetId" uuid);
 create temp table fork_semantic_match(asset uuid,term text,epoch int,formal boolean);
 create temp table fork_semantic_recipe(id text,epoch int);
 create temp table fork_semantic_state(asset uuid,image bytea,model text);
 create temp table fork_semantic_feedback(asset uuid,owner uuid,term text,confirmed boolean,updated timestamptz,primary key(owner,term,asset));`)
	if e != nil {
		t.Fatal(e)
	}
	a, b := domain.NewFutoUUID(), domain.NewFutoUUID()
	for i := 1; i <= 6; i++ {
		id := domain.NewFutoUUID()
		owner := a
		if i == 4 {
			owner = b
		}
		_, e = p.Exec(ctx, `insert into asset values($1,'x',$2,'timeline',null,'','')`, id, owner)
		if e != nil {
			t.Fatal(e)
		}
		if i == 5 {
			_, e = p.Exec(ctx, `insert into tag values($1,$2,'猫')`, id, a)
			if e != nil {
				t.Fatal(e)
			}
			_, e = p.Exec(ctx, `insert into tag_asset values($1,$1)`, id)
			if e != nil {
				t.Fatal(e)
			}
			continue
		}
		_, e = p.Exec(ctx, `insert into asset_exif values($1,'','testcity','','',$2,'camera','lens')`, id, i)
		if e != nil {
			t.Fatal(e)
		}
		_, e = p.Exec(ctx, "insert into fork_semantic_match values($1,'cat',1,$2)", id, i != 3)
		if e != nil {
			t.Fatal(e)
		}
		_, e = p.Exec(ctx, "insert into fork_semantic_state values($1,$2,$3)", id, []byte(map[bool]string{true: "stale", false: "x"}[i == 6]), domain.SemanticModel)
		if e != nil {
			t.Fatal(e)
		}
	}
	if _, e = p.Exec(ctx, "insert into fork_semantic_recipe values('cat',1)"); e != nil {
		t.Fatal(e)
	}
	store := NewWorkerMediaStore(p, config.IphoneBackup{})
	q := domain.SmartSearchRequest{}
	get := func(text, after string, n int) []string {
		t.Helper()
		q.Query = &text
		ids, e := store.SemanticIDs(ctx, a, false, q, after, 0, 20, false)
		if e != nil || len(ids) != n {
			t.Fatalf("%s: got %d want %d %v", text, len(ids), n, e)
		}
		return ids
	}
	first := get("猫咪", "", 3)
	// 正式与候选使用不同代际的词条也能按中英文组合，旧代际不能混入。
	if _, e = p.Exec(ctx, `insert into fork_semantic_recipe values ('starry_sky',2),('milky_way',3);
	insert into fork_semantic_match select asset,'starry_sky',2,formal from fork_semantic_match where term='cat';
	insert into fork_semantic_match select asset,'milky_way',3,formal from fork_semantic_match where term='cat';
	insert into fork_semantic_match select asset,'milky_way',2,not formal from fork_semantic_match where term='cat'`); e != nil {
		t.Fatal(e)
	}
	get("星空 milky way", "", 2)
	q.Candidates = true
	get("stars 银河", "", 1)
	q.Candidates = false
	next := get("CAT", first[0], 2)
	if first[1] != next[0] {
		t.Fatal("unstable pagination")
	}
	get("猫 testcity", "", 2)
	get("unknown-xyz", "", 0)
	q.Legacy.Terms = []domain.SearchTerm{{Field: "rating", Number: 1}, {Field: "model", Text: "camera"}, {Field: "lensModel", Text: "lens"}}
	get("cat", "", 1)
	q.Legacy.Terms = nil
	q.Candidates = true
	id := get("cat", "", 1)[0]
	v := true
	if ok, e := store.SemanticFeedback(ctx, b, id, "cat", &v, false); ok || e != nil {
		t.Fatal("cross-owner", ok, e)
	}
	if ok, e := store.SemanticFeedback(ctx, a, id, "cat", &v, false); !ok || e != nil {
		t.Fatal(e)
	}
	get("cat", "", 0)
	q.Candidates = false
	get("cat", "", 4)
	v = false
	if ok, e := store.SemanticFeedback(ctx, a, id, "cat", &v, false); !ok || e != nil {
		t.Fatal(e)
	}
	get("cat", "", 3)
	if ok, e := store.SemanticFeedback(ctx, a, id, "cat", nil, false); !ok || e != nil {
		t.Fatal(e)
	}
	q.Candidates = true
	get("cat", "", 1)
}
