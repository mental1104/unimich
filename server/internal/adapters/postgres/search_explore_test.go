package postgres

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/domain"
)

// 专用库单连接，所有图库表都是临时表。无 pgvector 的环境仍验证分页、权限和快照回退。
func TestExploreDatabase(t *testing.T) {
	if os.Getenv("UNIMICH_EXPLORE_TEST") != "isolated" {
		t.Skip("requires isolated explore_test PostgreSQL")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, "host=/var/run/postgresql user=postgres dbname=explore_test pool_max_conns=1")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s := &MediaStore{pool: pool}
	exec := func(t *testing.T, query string) {
		t.Helper()
		if _, err := pool.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	var vector bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_available_extensions WHERE name='vector')`).Scan(&vector); err != nil {
		t.Fatal(err)
	}
	if vector {
		exec(t, `CREATE EXTENSION IF NOT EXISTS vector; CREATE TEMP TABLE smart_search("assetId" uuid PRIMARY KEY, embedding vector(21))`)
	} else {
		exec(t, `CREATE TEMP TABLE smart_search("assetId" uuid PRIMARY KEY, embedding text)`)
	}
	id := func(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }
	owner := id(500)
	exec(t, fmt.Sprintf(`
CREATE TEMP TABLE user_metadata("userId" uuid, key text, value jsonb, PRIMARY KEY("userId",key));
CREATE TEMP TABLE asset_face("assetId" uuid, "personGroupId" uuid, "deletedAt" timestamptz, "isVisible" bool);
CREATE TEMP TABLE asset(n int, id uuid PRIMARY KEY, "ownerId" uuid, visibility text DEFAULT 'timeline',
 type text DEFAULT 'IMAGE', "deletedAt" timestamptz, status text DEFAULT 'active', "isOffline" bool DEFAULT false);
INSERT INTO asset(n,id,"ownerId")
 SELECT i,('00000000-0000-4000-8000-'||lpad(i::text,12,'0'))::uuid,'%[1]s' FROM generate_series(1,264)i;
UPDATE asset SET "ownerId"='%[2]s' WHERE n=258;
UPDATE asset SET type='VIDEO' WHERE n=259;
UPDATE asset SET visibility='archive' WHERE n=260;
UPDATE asset SET visibility='locked' WHERE n=261;
UPDATE asset SET "deletedAt"=now() WHERE n=262;
UPDATE asset SET status='trashed' WHERE n=263;
UPDATE asset SET "isOffline"=true WHERE n=264;
CREATE TEMP TABLE album(n int,id uuid PRIMARY KEY,"albumName" text,description text,"customGroupName" text DEFAULT '内容主题',"deletedAt" timestamptz);
CREATE TEMP TABLE album_user("albumId" uuid,"userId" uuid,role text);
CREATE TEMP TABLE album_asset("albumId" uuid,"assetId" uuid);
INSERT INTO album(n,id,"albumName",description) SELECT i,gen_random_uuid(),'人像照片','2026-11-22 按画面主题自动归类。 本次快照不会自动更新。'
 FROM generate_series(1,5)i;
UPDATE album SET description='私人相簿' WHERE n=2;
UPDATE album SET "deletedAt"=now() WHERE n=3;
INSERT INTO album_user SELECT id,CASE WHEN n=4 THEN '%[2]s'::uuid ELSE '%[1]s'::uuid END,
 CASE WHEN n=5 THEN 'editor' ELSE 'owner' END FROM album;
INSERT INTO album_asset SELECT b.id,a.id FROM album b JOIN asset a
 ON (b.n=1 AND (a.n<=213 OR a.n>257)) OR (b.n>1 AND a.n=b.n+212);
`, owner, id(501)))

	// 校验同一批数据的完整集合，重复、越权、漏项或暗中截断都不能通过。
	checkIDs := func(t *testing.T, got []string, count int) {
		t.Helper()
		sorted := slices.Clone(got)
		slices.Sort(sorted)
		if len(sorted) != count {
			t.Fatalf("got %d IDs, want %d", len(sorted), count)
		}
		for i, v := range sorted {
			if v != id(i+1) {
				t.Fatalf("unexpected ID at %d: %s", i, v)
			}
		}
	}
	pages := func(seed uint32, anchor string, ids []string, count int) []string {
		t.Helper()
		q := &domain.ExploreQuery{Mode: "page", Theme: "all", Seed: seed, Anchor: anchor}
		if ids != nil {
			q.Theme = "portrait"
		}
		var got []string
		for {
			rows, total, err := s.explorePageIDs(ctx, owner, q, ids)
			if err != nil || total != int64(count) || len(rows) != min(101, count-len(got)) {
				t.Fatalf("page after %q: rows=%d total=%d err=%v", q.After, len(rows), total, err)
			}
			got = append(got, rows[:min(100, len(rows))]...)
			if len(rows) <= 100 {
				break
			}
			q.After = rows[99]
		}
		checkIDs(t, got, count)
		return got
	}
	all := pages(0, "", nil, 257)
	t.Run("semantic topics", func(t *testing.T) {
		exec(t, fmt.Sprintf(`alter table asset add column checksum bytea default 'x';
 create temp table fork_semantic_recipe(id text,epoch int);
 create temp table fork_semantic_state(asset uuid,image bytea,model text);
 create temp table fork_semantic_match(term text,asset uuid,epoch int,formal boolean);
 create temp table fork_semantic_feedback(owner uuid,asset uuid,term text,confirmed boolean);
 insert into fork_semantic_recipe values('dog',2),('portrait',1);
 insert into fork_semantic_state select id,checksum,'%s' from asset;
 insert into fork_semantic_match select 'dog',id,2,n<>256 from asset;
 insert into fork_semantic_match select 'portrait',id,1,true from asset;
 update fork_semantic_match set epoch=1 where asset='%s';
 update fork_semantic_state set image='stale' where asset='%s';
 insert into fork_semantic_feedback values('%s','%s','dog',false),('%s','%s','dog',true);`, domain.SemanticModel, id(254), id(255), owner, id(257), owner, id(256)))
		home, _, err := s.semanticCovers(ctx, owner, 12)
		dogs := home.ExploreThemes["semantic:dog"]
		if err != nil || len(home.ExploreThemes) != 1 || dogs.Total != 254 || len(dogs.IDs) != 8 || dogs.ZH != "狗" {
			t.Fatal(err, home)
		}
		other, _, err := s.semanticCovers(ctx, id(501), 12)
		if err != nil || other.ExploreThemes["semantic:dog"].Total != 1 {
			t.Fatal(err, other)
		}
		empty, n, err := s.searchExplore(ctx, owner, &domain.ExploreQuery{Mode: "page", Theme: "semantic:cat"})
		if err != nil || n != 0 || len(empty.Items) != 0 {
			t.Fatal("empty theme", err, n)
		}
	})
	if !slices.Equal(all, pages(0, "", nil, 257)) || slices.Equal(all, pages(4294967295, "", nil, 257)) {
		t.Fatal("unexpected seed behavior")
	}
	if anchored := pages(0, all[171], nil, 257); anchored[0] != all[171] {
		t.Fatal("selected cover must be first")
	}
	if !slices.Equal(all, pages(0, id(258), nil, 257)) {
		t.Fatal("foreign cover affected order")
	}
	pages(42, "", []string{}, 0)
	collection := func(t *testing.T, q domain.ExploreQuery) (domain.SearchPage, int64) {
		t.Helper()
		p, total, err := s.SearchCollection(ctx, owner, domain.CollectionSearch{Explore: &q})
		if err != nil {
			t.Fatal(err)
		}
		return p, total
	}
	degraded, _ := collection(t, domain.ExploreQuery{Mode: "covers", Theme: "all", Seed: 7})
	if degraded.ExploreThemes["all"].Total != 257 || len(degraded.ExploreThemes) != 1 {
		t.Fatal("unexpected partial themes")
	}
	home, _ := collection(t, domain.ExploreQuery{Mode: "covers", Seed: 7})
	for theme, count := range map[string]int{"all": 257, "portrait": 213} {
		cover := home.ExploreThemes[theme]
		if cover.Total != count || len(cover.IDs) == 0 {
			t.Fatalf("%s covers: %+v", theme, cover)
		}
		for _, v := range cover.IDs {
			if v < id(1) || v > id(count) {
				t.Fatalf("%s cover outside visible scope: %s", theme, v)
			}
		}
	}
	portrait, total := collection(t, domain.ExploreQuery{Mode: "ids", Theme: "portrait", Seed: 7})
	if total != 213 {
		t.Fatalf("portrait total=%d", total)
	}
	checkIDs(t, portrait.ExploreIDs, 213)
	if !slices.Equal(portrait.ExploreIDs, pages(7, "", portrait.ExploreIDs, 213)) {
		t.Fatal("IDs and pages use different order")
	}
	if empty, count := collection(t, domain.ExploreQuery{Mode: "page", Theme: "food"}); count != 0 || len(empty.Items) > 0 || empty.HasNext {
		t.Fatal("empty theme exposed other photos")
	}
	// 专题缓存中的旧 ID 不能绕过本次读取权限。
	pages(7, "", append(slices.Clone(portrait.ExploreIDs), id(258), id(260), id(262)), 213)

	t.Run("person exclusions after catalog warmup", func(t *testing.T) {
		before, _, err := s.semanticCovers(ctx, owner, 12)
		if err != nil {
			t.Fatal(err)
		}
		cover := before.ExploreThemes["semantic:dog"].IDs[0]
		exec(t, fmt.Sprintf(`INSERT INTO user_metadata VALUES
 ('%[1]s','fork-browse:people-timeline','{"%[2]s":"true","%[3]s":"false"}'),
 ('%[4]s','fork-browse:people-timeline','{"%[3]s":"true"}');
 INSERT INTO asset_face SELECT id,'%[2]s',NULL,true FROM asset WHERE n IN(213,256) OR id='%[5]s';
 INSERT INTO asset_face SELECT id,'%[3]s',NULL,true FROM asset;
 INSERT INTO asset_face SELECT id,'%[2]s',now(),true FROM asset WHERE n=1;
 INSERT INTO asset_face SELECT id,'%[2]s',NULL,false FROM asset WHERE n=2;`, owner, id(600), id(601), id(501), cover))
		defer exec(t, "TRUNCATE pg_temp.asset_face,pg_temp.user_metadata")
		topics, _ := collection(t, domain.ExploreQuery{Mode: "topics", Seed: 12})
		dog := topics.ExploreThemes["semantic:dog"]
		if dog.Total != 251 || len(dog.IDs) != 8 || slices.Contains(dog.IDs, cover) {
			t.Fatal(dog)
		}
		visible, _ := collection(t, domain.ExploreQuery{Mode: "covers", Seed: 7})
		if visible.ExploreThemes["all"].Total != 254 {
			t.Fatal(visible)
		}
		ids, n := collection(t, domain.ExploreQuery{Mode: "ids", Theme: "portrait", Seed: 7})
		if n != int64(visible.ExploreThemes["portrait"].Total) || slices.Contains(ids.ExploreIDs, id(213)) {
			t.Fatal(n)
		}
		rows, total, err := s.explorePageIDs(ctx, owner, &domain.ExploreQuery{Mode: "page", Anchor: cover}, nil)
		if err != nil || total != 254 || len(rows) != 101 || slices.Contains(rows, cover) {
			t.Fatal(total, err)
		}
		exec(t, fmt.Sprintf(`UPDATE user_metadata SET value='{"%s":"false"}' WHERE "userId"='%s'`, id(600), owner))
		checkIDs(t, pages(7, cover, nil, 257), 257)
		restored, _ := collection(t, domain.ExploreQuery{Mode: "topics", Seed: 12})
		if !slices.Equal(restored.ExploreThemes["semantic:dog"].IDs, before.ExploreThemes["semantic:dog"].IDs) {
			t.Fatal("stale covers")
		}
	})

	t.Run("vector", func(t *testing.T) {
		if !vector {
			t.Skip("pgvector unavailable")
		}
		// 前 213 张同时命中快照和向量，其余照片只靠向量召回。
		vectors := make([]string, 21)
		for i := range vectors {
			vectors[i] = "[" + strings.Repeat("0,", i) + "1" + strings.Repeat(",0", len(vectors)-1-i) + "]"
		}
		exec(t, fmt.Sprintf(`INSERT INTO smart_search SELECT id,
 CASE WHEN n=257 THEN '%s'::vector ELSE '%s'::vector END FROM asset`, vectors[0], vectors[1]))
		exec(t, `CREATE TEMP TABLE asset_exif("assetId" uuid PRIMARY KEY, model text);
INSERT INTO asset_exif SELECT id,'Camera' FROM asset WHERE n%2=0;
ALTER TABLE asset ADD COLUMN "isFavorite" boolean DEFAULT false,ADD COLUMN "updatedAt" timestamptz default now(), ADD COLUMN "localDateTime" timestamp, ADD COLUMN "stackId" uuid;
UPDATE asset SET "localDateTime"=date '2019-01-01'+n*10;`)
		for n := 2; n <= 256; n++ {
			exec(t, fmt.Sprintf(`UPDATE smart_search SET embedding=embedding+'%s'::vector WHERE "assetId"='%s'`, strings.Replace(vectors[2+(n-2)%16], "1", "0.4", 1), id(n)))
		}
		for _, n := range []int{258, 259, 260, 261, 262, 263, 264} {
			hidden, _ := collection(t, domain.ExploreQuery{Mode: "stories", Anchor: id(n)})
			if len(hidden.ExploreStories) != 0 {
				t.Fatal("hidden anchor", n)
			}
		}
		walk, _ := collection(t, domain.ExploreQuery{Mode: "stories", Anchor: id(1)})
		if len(walk.ExploreStories) != 1 || walk.ExploreStories[0].Photos[0].ID != id(1) {
			t.Fatal(walk)
		}
		homeStories, _ := collection(t, domain.ExploreQuery{Mode: "stories", Seed: 42})
		if len(homeStories.ExploreStories) == 0 {
			t.Fatal("empty home")
		}
		var recorded int
		exec(t, fmt.Sprintf(`INSERT INTO fork_semantic_recipe VALUES ('video_game',1);
INSERT INTO fork_semantic_match VALUES('video_game','%s',1,false)`, id(1)))
		blocked, _ := collection(t, domain.ExploreQuery{Mode: "stories", Anchor: id(1), Personalize: true})
		if len(blocked.ExploreStories) != 0 {
			t.Fatal("screen candidate used as anchor")
		}
		exec(t, fmt.Sprintf(`INSERT INTO fork_semantic_feedback VALUES ('%s','%s','video_game',false)`, owner, id(1)))
		restored, _ := collection(t, domain.ExploreQuery{Mode: "stories", Anchor: id(1)})
		if len(restored.ExploreStories) != 1 {
			t.Fatal("negative feedback did not restore anchor")
		}
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM user_metadata`).Scan(&recorded); err != nil || recorded != 0 {
			t.Fatal("untracked request wrote history", err, recorded)
		}
		collection(t, domain.ExploreQuery{Mode: "stories", Personalize: true, Anchor: id(258)})
		for n := range 14 {
			collection(t, domain.ExploreQuery{Mode: "stories", Personalize: true, Anchor: id(1 + n%2)})
		}
		var sent, opened int
		var last string
		if err := pool.QueryRow(ctx, `SELECT jsonb_array_length(value->'sent'),jsonb_array_length(value->'opened'),value->'opened'->>0 FROM user_metadata WHERE "userId"=$1 AND key=$2`, owner, storyHistoryKey).Scan(&sent, &opened, &last); err != nil || sent != 10 || opened != 12 || last != id(2) {
			t.Fatal("history", err, sent, opened, last)
		}
		collection(t, domain.ExploreQuery{Mode: "stories", Personalize: true, Seed: 3})
		exec(t, fmt.Sprintf(`UPDATE smart_search SET embedding='%s'::vector WHERE "assetId" IN(SELECT id FROM asset WHERE n BETWEEN 2 AND 256)`, vectors[1]))
		q := domain.ExploreQuery{Mode: "covers", Model: "test", Vectors: vectors, Seed: 17}
		home, _ := collection(t, q)
		night := home.ExploreThemes["night"]
		if night.Total != 1 || !slices.Equal(night.IDs, []string{id(257)}) || home.ExploreThemes["portrait"].Total != 256 {
			t.Fatalf("vector covers: %+v", home.ExploreThemes)
		}
		q.Mode, q.Theme = "ids", "portrait"
		hits, total := collection(t, q)
		if total != 256 {
			t.Fatalf("vector total=%d", total)
		}
		checkIDs(t, hits.ExploreIDs, 256)
		// 修改两行的 xmin，复用其余判断。负例仍在全部照片中，不命中原来的专题。
		exec(t, fmt.Sprintf(`UPDATE smart_search SET embedding='%s' WHERE "assetId"='%s';
UPDATE smart_search SET embedding='%s' WHERE "assetId"='%s'`, vectors[9], id(257), vectors[3], id(256)))
		// 旧山川快照中的雪山应仅出现在雪山，普通山川继续独立展示。
		exec(t, `UPDATE album SET "albumName"='山川与雪山', description='2026-11-22 按画面主题自动归类。 本次快照不会自动更新。' WHERE n=2;
        DELETE FROM album_asset WHERE "albumId"=(SELECT id FROM album WHERE n=2);
        INSERT INTO album_asset SELECT b.id,a.id FROM album b JOIN asset a ON a.n IN (255,256) WHERE b.n=2`)
		q.Mode, q.Theme = "covers", ""
		home, _ = collection(t, q)
		if home.ExploreThemes["all"].Total != 257 || home.ExploreThemes["portrait"].Total != 255 ||
			!slices.Equal(home.ExploreThemes["mountains"].IDs, []string{id(255)}) || home.ExploreThemes["night"].Total != 0 || !slices.Equal(home.ExploreThemes["snow"].IDs, []string{id(256)}) {
			t.Fatalf("refreshed covers: %+v", home.ExploreThemes)
		}
	})
}
