package postgres

import (
	"context"
	"crypto/sha1"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/go-api/internal/adapters/searchunicode"
	"github.com/mental1104/immich/server/go-api/internal/config"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// TestSmartSearchVectorDatabase 在已核验空隔离库使用原维数与真实余弦运算，验证排序、分页和原条件范围。
// 它是数据库适配器测试，不代替公开搜索 DTO、模型编码、游标或客户端完整验收。
func TestSmartSearchVectorDatabase(t *testing.T) {
	dsn, project := os.Getenv("UNIMICH_TEXT_CACHE_TEST_DATABASE_URL"), os.Getenv("UNIMICH_TEXT_CACHE_TEST_PROJECT")
	if dsn == "" {
		t.Skip("owned compatibility database not configured")
	}
	if !regexp.MustCompile(`^immich-contract-[a-f0-9]{10}$`).MatchString(project) {
		t.Fatal("owned project identity required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal("owned database connection failed")
	}
	defer pool.Close()
	var database, application string
	var count, dimension int
	if e = pool.QueryRow(ctx, `SELECT current_database(),current_setting('application_name'),(SELECT count(*)FROM asset)`).Scan(&database, &application, &count); e != nil || database != "immich" || application != project || count != 0 {
		t.Fatal("empty owned database preconditions not established")
	}
	if e = pool.QueryRow(ctx, `SELECT atttypmod FROM pg_attribute WHERE attrelid='smart_search'::regclass AND attname='embedding'`).Scan(&dimension); e != nil {
		t.Fatal(e)
	}
	if dimension == -1 {
		dimension = 512
	}
	if dimension < 2 || dimension > 10000 {
		t.Fatal("unexpected original vector dimension")
	}
	users, groups, ids, albums := []string{}, []string{}, []string{}, []string{}
	// 先精确删除已登记资产，再删本轮用户和组；不执行 worker 文件删除或全表清理。
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		for _, q := range []struct {
			sql string
			ids []string
		}{{`DELETE FROM asset WHERE id=ANY($1::uuid[])`, ids}, {`DELETE FROM album WHERE id=ANY($1::uuid[])`, albums}, {`DELETE FROM "user" WHERE id=ANY($1::uuid[])`, users}, {`DELETE FROM cluster_group WHERE id=ANY($1::uuid[])`, groups}} {
			if _, err := pool.Exec(cleanup, q.sql, q.ids); err != nil {
				t.Errorf("owned vector fixture cleanup failed: %v", err)
			}
		}
	}()
	for n := 0; n < 2; n++ {
		id := domain.NewFutoUUID()
		users = append(users, id)
		var group string
		if e = pool.QueryRow(ctx, `WITH c AS(INSERT INTO cluster_group DEFAULT VALUES RETURNING id) INSERT INTO "user"(id,email,name,"clusterGroupId") SELECT $1,$2,'Vector 1970',id FROM c RETURNING "clusterGroupId"::text`, id, id+"@example.invalid").Scan(&group); e != nil {
			t.Fatal(e)
		}
		groups = append(groups, group)
	}
	// vector 只生成两维非零的固定合成向量，其余维度沿用实际原表，不执行索引或维数迁移。
	vector := func(x, y int) string {
		parts := make([]string, dimension)
		for n := range parts {
			parts[n] = "0"
		}
		parts[0] = fmt.Sprint(x)
		parts[1] = fmt.Sprint(y)
		return "[" + strings.Join(parts, ",") + "]"
	}
	for n := 0; n < 7; n++ {
		id := domain.NewFutoUUID()
		ids = append(ids, id)
		owner := users[0]
		if n >= 5 {
			owner = users[1]
		}
		visibility := "timeline"
		if n == 4 || n == 6 {
			visibility = "locked"
		}
		sum := sha1.Sum([]byte(id))
		var deleted *time.Time
		if n == 3 {
			stamp := time.Date(1970, 1, 3, 0, 0, 0, 0, time.UTC)
			deleted = &stamp
		}
		if _, e = pool.Exec(ctx, `INSERT INTO asset(id,"ownerId",type,"originalPath","originalFileName","fileCreatedAt","fileModifiedAt","localDateTime","createdAt",checksum,"checksumAlgorithm",visibility,"deletedAt")VALUES($1,$2,'IMAGE',$3,'1970.png','1970-01-02T03:04:05Z','1970-01-02T03:04:05Z','1970-01-02T03:04:05Z','1970-01-02T03:04:05Z',$4,'sha1',$5,$6)`, id, owner, "/data/vector1970-"+id+".png", sum[:], visibility, deleted); e != nil {
			t.Fatal(e)
		}
		embedding := vector(1, 0)
		if n == 2 {
			embedding = vector(0, 1)
		}
		if _, e = pool.Exec(ctx, `INSERT INTO smart_search("assetId",embedding)VALUES($1,$2::text::vector)`, id, embedding); e != nil {
			t.Fatal(e)
		}
	}
	store, storeErr := NewMediaStore(ctx, pool, config.IphoneBackup{})
	if storeErr != nil {
		t.Fatal(storeErr)
	}
	defer store.Close()
	query := domain.MetadataSearch{Size: 2, Page: 1}
	page, e := store.SmartSearchLegacy(ctx, users[0], false, query, vector(1, 0))
	want := append([]string{}, ids[:2]...)
	sort.Strings(want)
	got := []string{}
	for _, a := range page.Items {
		got = append(got, a.ID)
	}
	if e != nil || !page.HasNext || !reflect.DeepEqual(got, want) {
		t.Fatalf("nearest tie/page mismatch got %v want %v error %v", got, want, e)
	}
	album := domain.NewFutoUUID()
	albums = append(albums, album)
	if _, e = pool.Exec(ctx, `INSERT INTO album(id,"albumName")VALUES($1,$2)`, album, "vector-scope-1970-"+album); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `INSERT INTO album_user("albumId","userId",role)VALUES($1,$2,'owner')`, album, users[0]); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `INSERT INTO album_asset("albumId","assetId")SELECT $1,unnest($2::uuid[])`, album, []string{ids[0], ids[5]}); e != nil {
		t.Fatal(e)
	}
	albumQuery := domain.MetadataSearch{Size: 100, Page: 1, AlbumIDs: []string{album}}
	albumPage, e := store.SmartSearchLegacy(ctx, users[0], false, albumQuery, vector(1, 0))
	if e != nil || len(albumPage.Items) != 1 || albumPage.Items[0].ID != ids[0] {
		t.Fatal("legacy smart album expanded owner universe")
	}
	query.Page = 2
	page, e = store.SmartSearchLegacy(ctx, users[0], false, query, vector(1, 0))
	if e != nil || page.HasNext || len(page.Items) != 1 || page.Items[0].ID != ids[2] {
		t.Fatal("second ranked page mismatch")
	}
	query.Size = 100
	query.Page = 1
	page, e = store.SmartSearchLegacy(ctx, users[0], true, query, vector(1, 0))
	if e != nil || len(page.Items) != 4 {
		t.Fatal("elevated own locked range mismatch")
	}
	if _, e = pool.Exec(ctx, `INSERT INTO partner("sharedById","sharedWithId","inTimeline")VALUES($1,$2,true)`, users[1], users[0]); e != nil {
		t.Fatal(e)
	}
	page, e = store.SmartSearchLegacy(ctx, users[0], true, query, vector(1, 0))
	if e != nil || len(page.Items) != 5 {
		t.Fatal("timeline partner range mismatch")
	}
	for _, a := range page.Items {
		if a.ID == ids[6] {
			t.Fatal("partner locked asset escaped owner restriction")
		}
	}
	structured := domain.StructuredSearch{Size: 100, Filter: domain.SearchBranch{Conditions: []domain.SearchCondition{{Field: "visibility", Operator: "ne", Value: domain.SearchValue{Kind: domain.SearchText, Text: "locked"}}}}}
	page, e = store.SmartSearchStructured(ctx, users[0], structured, vector(1, 0))
	if e != nil || len(page.Items) != 5 {
		t.Fatal("structured deleted-range or partner policy mismatch")
	}
	own, e := store.SmartSearchEmbedding(ctx, ids[2])
	if e != nil || own == nil || *own != vector(0, 1) {
		t.Fatal("original embedding not returned")
	}
	missing, e := store.SmartSearchEmbedding(ctx, domain.NewFutoUUID())
	if e != nil || missing != nil {
		t.Fatal("missing embedding not distinguished")
	}
	if _, e = store.SmartSearchLegacy(ctx, users[0], false, query, "not-a-vector"); e == nil {
		t.Fatal("invalid vector accepted")
	}
	page, e = store.SmartSearchLegacy(ctx, users[0], false, query, vector(1, 0))
	if e != nil || len(page.Items) != 4 {
		t.Fatal("failed vector transaction contaminated next query")
	}

	// 混合查询复用原 owner/partner 范围，文字可命中未生成图像向量的资产；分页不能重复返回向量尾部。
	t.Run("hybrid-ranking", func(t *testing.T) {
		native := searchunicode.New(os.Getenv("UNIMICH_TEST_SEARCH_UNICODE"))
		ranker := NewHybridRanker(store, native)
		missingVector := domain.NewFutoUUID()
		ids = append(ids, missingVector)
		sum := sha1.Sum([]byte(missingVector))
		if _, e = pool.Exec(ctx, `INSERT INTO asset(id,"ownerId",type,"originalPath","originalFileName","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm")VALUES($1,$2,'IMAGE',$3,'needle1970.png','1970-01-02T03:04:05Z','1970-01-02T03:04:05Z','1970-01-02T03:04:05Z',$4,'sha1')`, missingVector, users[0], "/data/vector1970-"+missingVector+".png", sum[:]); e != nil {
			t.Fatal(e)
		}
		if _, e = pool.Exec(ctx, `UPDATE asset SET "originalFileName"='needle1970-first.png' WHERE id=$1`, ids[0]); e != nil {
			t.Fatal(e)
		}
		if _, e = pool.Exec(ctx, `INSERT INTO asset_exif("assetId",description)VALUES($1,'needle1970')`, ids[1]); e != nil {
			t.Fatal(e)
		}
		if _, e = pool.Exec(ctx, `INSERT INTO ocr_search("assetId",text)VALUES($1,'needle1970')`, ids[0]); e != nil {
			t.Fatal(e)
		}
		plan := domain.HybridSearchPlan{Query: "needle1970", Terms: []domain.HybridSearchTerm{{Text: "needle1970"}}}
		expected := []string{ids[1], ids[0], missingVector, ids[5], ids[2]}
		actual := []string{}
		for pageIndex := int64(1); pageIndex <= 3; pageIndex++ {
			q := domain.MetadataSearch{Size: 2, Page: pageIndex}
			result, err := ranker.HybridSearchLegacy(ctx, users[0], false, q, vector(1, 0), plan)
			if err != nil {
				t.Fatal(err)
			}
			if result.HasNext != (pageIndex < 3) {
				t.Fatal("hybrid surplus page mismatch")
			}
			for _, item := range result.Items {
				actual = append(actual, item.ID)
			}
		}
		if !reflect.DeepEqual(actual, expected) {
			t.Fatalf("hybrid order/pages got %v want %v", actual, expected)
		}
		for _, wildcard := range []string{"needle%970", "needle_970"} {
			q := domain.MetadataSearch{Size: 100, Page: 1}
			result, err := ranker.HybridSearchLegacy(ctx, users[0], false, q, vector(1, 0), domain.HybridSearchPlan{Query: wildcard, Terms: []domain.HybridSearchTerm{{Text: wildcard}}})
			if err != nil || len(result.Items) != 4 {
				t.Fatalf("literal wildcard handling: count %d error %v", len(result.Items), err)
			}
			for _, item := range result.Items {
				if item.ID == missingVector {
					t.Fatal("LIKE wildcard leaked into literal search")
				}
			}
		}
		if _, e = pool.Exec(ctx, `INSERT INTO asset_exif("assetId",country)VALUES($1,'United States')`, ids[2]); e != nil {
			t.Fatal(e)
		}
		countryPlan := domain.HybridSearchPlan{Query: "美国", Terms: []domain.HybridSearchTerm{{Text: "美国", CountryNames: []string{"美国", "united states"}}}}
		result, err := ranker.HybridSearchLegacy(ctx, users[0], false, domain.MetadataSearch{Size: 100, Page: 1}, vector(1, 0), countryPlan)
		if err != nil || len(result.Items) != 4 || result.Items[0].ID != ids[2] {
			t.Fatalf("country bridge order: count %d error %v", len(result.Items), err)
		}
		structuredResult, err := ranker.HybridSearchStructured(ctx, users[0], structured, vector(1, 0), plan)
		if err != nil || len(structuredResult.Items) != 6 {
			t.Fatalf("structured hybrid range: count %d error %v", len(structuredResult.Items), err)
		}
		if structuredResult.Items[0].ID != ids[1] || structuredResult.Items[1].ID != ids[0] || structuredResult.Items[2].ID != missingVector {
			t.Fatal("structured literal priority mismatch")
		}
		t.Log("Verified literal text/OCR/file priority, no-vector hit, deduplicated vector tail, cross-page continuity, literal LIKE wildcards and country bridge")
	})
	t.Logf("Verified actual %d-dimensional cosine ranking, stable ties, pages, owner/partner locks and legacy/structured trash scopes", dimension)
}
