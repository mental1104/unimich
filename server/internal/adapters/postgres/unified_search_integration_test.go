package postgres

import (
	"context"
	"crypto/sha1"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"os"
	"strings"
	"testing"
	"time"
)

// TestUnifiedDatabase 仅在空的专用数据库中验证真实查询，拒绝连接现有图库。
func TestUnifiedDatabase(t *testing.T) {
	dsn := os.Getenv("UNIMICH_UNIFIED_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("dedicated unified database not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	var name string
	var count int
	if e = pool.QueryRow(ctx, `SELECT current_database(),(SELECT count(*)FROM asset)`).Scan(&name, &count); e != nil || (name != "unimich_search_test" && name != "unimich_search_test_small") || count != 0 {
		t.Fatal("empty owned database required", e)
	}
	store := NewWorkerMediaStore(pool, config.IphoneBackup{})
	users := []string{domain.NewFutoUUID(), domain.NewFutoUUID()}
	groups := []string{}
	ids := []string{}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), time.Second*10)
		defer stop()
		_, _ = pool.Exec(cleanup, `DELETE FROM asset WHERE id=ANY($1::uuid[])`, ids)
		_, _ = pool.Exec(cleanup, `DELETE FROM partner WHERE "sharedById"=ANY($1::uuid[]) OR "sharedWithId"=ANY($1::uuid[])`, users)
		_, _ = pool.Exec(cleanup, `DELETE FROM "user" WHERE id=ANY($1::uuid[])`, users)
		_, _ = pool.Exec(cleanup, `DELETE FROM cluster_group WHERE id=ANY($1::uuid[])`, groups)
	}()
	for _, user := range users {
		var group string
		if e = pool.QueryRow(ctx, `WITH c AS(INSERT INTO cluster_group DEFAULT VALUES RETURNING id)INSERT INTO "user"(id,email,name,"clusterGroupId")SELECT $1,$2,'Unified fixture',id FROM c RETURNING "clusterGroupId"::text`, user, user+"@example.invalid").Scan(&group); e != nil {
			t.Fatal(e)
		}
		groups = append(groups, group)
	}
	var dimension int
	if e = pool.QueryRow(ctx, `SELECT atttypmod FROM pg_attribute WHERE attrelid='smart_search'::regclass AND attname='embedding'`).Scan(&dimension); e != nil {
		t.Fatal(e)
	}
	if dimension < 2 {
		dimension = 512
	}
	vector := make([]string, dimension)
	for i := range vector {
		vector[i] = "0"
	}
	vector[0] = "1"
	embedding := "[" + strings.Join(vector, ",") + "]"
	for i := 0; i < 13; i++ {
		id := fmt.Sprintf("f0000000-0000-4000-8000-%012d", i)
		ids = append(ids, id)
		owner := users[0]
		if i == 9 || i == 10 {
			owner = users[1]
		}
		name, path, description := "sample.jpg", "/sample/fixture.jpg", ""
		switch i {
		case 0, 4, 5, 7, 8, 9, 10:
			description = "needle"
		case 1, 12:
			name = "needle.jpg"
		case 2:
			path = "/needle/fixture.jpg"
		}
		if i == 4 {
			name = "needle.jpg"
		}
		checksum := sha1.Sum([]byte(id))
		visibility := "timeline"
		if i == 7 {
			visibility = "locked"
		}
		_, e = pool.Exec(ctx, `INSERT INTO asset(id,"ownerId",type,"originalPath","originalFileName","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm",visibility)VALUES($1,$2,'IMAGE',$3,$4,now(),now(),now(),$5,'sha1',$6::asset_visibility_enum)`, id, owner, path, name, checksum[:], visibility)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = pool.Exec(ctx, `INSERT INTO asset_exif("assetId",description,city)VALUES($1,$2,'Fixture')`, id, description); e != nil {
			t.Fatal(e)
		}
		if i == 8 {
			_, e = pool.Exec(ctx, `UPDATE asset SET "deletedAt"=now() WHERE id=$1`, id)
			if e != nil {
				t.Fatal(e)
			}
		}
		if i == 3 {
			_, e = pool.Exec(ctx, `INSERT INTO ocr_search("assetId",text)VALUES($1,$2)`, id, domain.OCRSearchTokens("needle"))
			if e != nil {
				t.Fatal(e)
			}
		}
		if i != 5 {
			_, e = pool.Exec(ctx, `INSERT INTO smart_search("assetId",embedding)VALUES($1,$2::vector)`, id, embedding)
			if e != nil {
				t.Fatal(e)
			}
		}
	}
	if _, e = pool.Exec(ctx, `DELETE FROM asset_exif WHERE "assetId"=$1`, ids[12]); e != nil {
		t.Fatal(e)
	}
	text := "needle"
	q := domain.SmartSearchRequest{Query: &text, Legacy: domain.MetadataSearch{Page: 1, Size: 2, WithEXIF: true}}
	position := domain.UnifiedPosition{Rank: 4}
	found := []string{}
	for {
		page, err := store.UnifiedText(ctx, users[0], false, q, position)
		if err != nil {
			t.Fatal(err)
		}
		found = append(found, page.IDs...)
		if !page.HasNext {
			break
		}
		position = page.Last
	}
	expected := []string{ids[0], ids[4], ids[5], ids[1], ids[12], ids[2], ids[3]}
	if strings.Join(found, ",") != strings.Join(expected, ",") {
		t.Fatal("priority/dedup/pages", found, expected)
	}
	base, err := store.UnifiedShuffleBase(ctx, users[0], false, q, "")
	if err != nil || len(base) != len(expected) {
		t.Fatal("shuffle text", base, err)
	}
	image := q
	image.Query = nil
	image.AssetID = &ids[0]
	ranked, err := store.UnifiedShuffleBase(ctx, users[0], false, image, embedding)
	if err != nil || len(ranked) != 8 {
		t.Fatal("shuffle by image", ranked, err)
	}
	items, e := store.UnifiedItems(ctx, users[0], false, q, found, false)
	if e != nil || len(items) != len(expected) || items[0].EXIF == nil || items[0].EXIF.Description != "needle" {
		t.Fatal("batch details", len(items), e)
	}
	batch, e := store.UnifiedCandidates(ctx, users[0], false, q, embedding, 512)
	snapshot := batch.IDs
	if e != nil {
		t.Fatal(e)
	}
	if strings.Join(snapshot, ",") != strings.Join([]string{ids[6], ids[11]}, ",") {
		t.Fatal("semantic snapshot did not exclude all text or private assets", snapshot)
	}
	if _, e = pool.Exec(ctx, `UPDATE asset_exif SET iso=CASE WHEN "assetId"=$1::uuid THEN 800 WHEN "assetId"=$2::uuid THEN 1600 WHEN "assetId"=$3::uuid THEN 900 ELSE 100 END WHERE "assetId"=ANY($4::uuid[])`, ids[0], ids[4], ids[6], []string{ids[0], ids[4], ids[6], ids[11]}); e != nil {
		t.Fatal(e)
	}
	structured := domain.SmartSearchRequest{Query: &text, IsStructured: true, Structured: domain.StructuredSearch{Size: 100, WithEXIF: true, Filter: domain.SearchBranch{Conditions: []domain.SearchCondition{
		{Field: "visibility", Operator: "eq", Value: domain.SearchValue{Kind: domain.SearchText, Text: "timeline"}},
		{Field: "trashedAt", Operator: "eq", Value: domain.SearchValue{Kind: domain.SearchDate, Null: true}},
		{Field: "iso", Operator: "gte", Value: domain.SearchValue{Kind: domain.SearchNumber, Number: 800}},
		{Field: "iso", Operator: "lte", Value: domain.SearchValue{Kind: domain.SearchNumber, Number: 1000}},
	}}}}
	constrained, err := store.UnifiedText(ctx, users[0], false, structured, domain.UnifiedPosition{Rank: 4})
	if err != nil || len(constrained.IDs) != 1 || constrained.IDs[0] != ids[0] {
		t.Fatal("text OR escaped exposure AND bounds", constrained, err)
	}
	constrainedBatch, err := store.UnifiedCandidates(ctx, users[0], false, structured, embedding, 512)
	constrainedSnapshot := constrainedBatch.IDs
	if err != nil || len(constrainedSnapshot) != 1 || constrainedSnapshot[0] != ids[6] {
		t.Fatal("semantic escaped exposure AND bounds", constrainedSnapshot, err)
	}
	ordinaryQuery := structured.Structured
	ordinaryQuery.OrderField = "fileCreatedAt"
	ordinary, err := store.SearchStructured(ctx, users[0], ordinaryQuery)
	if err != nil || len(ordinary.Items) != 2 {
		t.Fatal("filter-only search unexpectedly required text", len(ordinary.Items), err)
	}
	// 两张命中 ISO 区间，第三张仅因同组进入智能相簿。
	stackID := domain.NewFutoUUID()
	if _, e = pool.Exec(ctx, `INSERT INTO stack(id,"ownerId","primaryAssetId") VALUES($1,$2,$3)`, stackID, users[0], ids[0]); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, `UPDATE asset SET "stackId"=$1 WHERE id=ANY($2::uuid[])`, stackID, []string{ids[0], ids[4], ids[6]}); e != nil {
		t.Fatal(e)
	}
	ordinaryQuery.Browse.Order = "latest"
	ordinaryQuery.Size = 1
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		ordinaryQuery.Offset = int64(i)
		page, err := store.SearchStructured(ctx, users[0], ordinaryQuery)
		if err != nil || len(page.Items) != 1 || seen[page.Items[0].ID] || page.HasNext != (i < 2) {
			t.Fatal("smart album membership or pagination changed", i, err)
		}
		seen[page.Items[0].ID] = true
		if stack := page.Items[0].Stack; stack == nil || stack.ID != stackID || stack.PrimaryID != ids[0] || stack.Count != 3 {
			t.Fatal("missing smart album stack", i, stack)
		}
	}

	if !seen[ids[0]] || !seen[ids[4]] || !seen[ids[6]] {
		t.Fatal("wrong versions", seen)
	}
	if _, e = pool.Exec(ctx, `UPDATE asset SET "originalFileName"='test.DNG' WHERE id=$1`, ids[0]); e != nil {
		t.Fatal(e)
	}
	ordinaryQuery.Size, ordinaryQuery.Offset = 100, 0
	format := domain.SearchCondition{Field: "originalFileName", Operator: "endsWith", Value: domain.SearchValue{Kind: domain.SearchText, Text: ".dng"}}
	ordinaryQuery.Or = []domain.SearchBranch{{Conditions: []domain.SearchCondition{format}}}
	filtered, err := store.SearchStructured(ctx, users[0], ordinaryQuery)
	if err != nil || len(filtered.Items) != 1 || filtered.Items[0].ID != ids[0] {
		t.Fatal("format escaped", len(filtered.Items), err)
	}
	// 混合条件逐分支判断。只有格式分支命中时，不能由另一条空结果分支放开限制。
	other := domain.SearchCondition{Field: "originalFileName", Operator: "startsWith", Value: domain.SearchValue{Kind: domain.SearchText, Text: "absent"}}
	mixed := ordinaryQuery
	mixed.Or = nil
	group := domain.SearchCondition{Field: "forkGroups", Operator: "any", Value: domain.SearchValue{Kind: domain.SearchGroups, Groups: []domain.SearchBranch{ordinaryQuery.Or[0], {Conditions: []domain.SearchCondition{other}}}}}
	mixed.Filter.Conditions = append(append([]domain.SearchCondition{}, mixed.Filter.Conditions...), group)
	if n, err := store.SearchStructuredCount(ctx, users[0], mixed); err != nil || n != 1 {
		t.Fatal("mixed format", n, err)
	}
	group.Value.Groups[1].Conditions[0].Value.Text = "sample"
	if n, err := store.SearchStructuredCount(ctx, users[0], mixed); err != nil || n != 3 {
		t.Fatal("mixed ordinary", n, err)
	}
	legacy := domain.MetadataSearch{Browse: domain.AlbumBrowse{Active: true}, Visibility: "timeline", Terms: []domain.SearchTerm{{Field: "originalFileName", Text: "test.DNG"}}}
	if n, err := store.SearchLegacyCount(ctx, users[0], false, legacy); err != nil || n != 3 {
		t.Fatal("legacy versions", n, err)
	}
	legacy.Terms[0].Text = ".DNG"
	if n, err := store.SearchLegacyCount(ctx, users[0], false, legacy); err != nil || n != 1 {
		t.Fatal("legacy extension", n, err)
	}
	ordinaryQuery.Or = nil
	cover := ordinaryQuery
	cover.Filter.Conditions = append(append([]domain.SearchCondition{}, cover.Filter.Conditions...), domain.SearchCondition{Field: "id", Operator: "eq", Value: domain.SearchValue{Kind: domain.SearchText, Text: ids[4]}})
	if p, err := store.SearchStructured(ctx, users[0], cover); err != nil || len(p.Items) != 1 || p.Items[0].ID != ids[4] {
		t.Fatal("cover", len(p.Items), err)
	}
	if _, err = pool.Exec(ctx, `UPDATE asset SET "stackId"=$1 WHERE id=ANY($2::uuid[])`, stackID, []string{ids[7], ids[8], ids[9]}); err != nil {
		t.Fatal(err)
	}
	if n, err := store.SearchStructuredCount(ctx, users[0], ordinaryQuery); err != nil || n != 3 {
		t.Fatal("locked, trashed or other owner", n, err)
	}
	if _, err = pool.Exec(ctx, `UPDATE asset SET "stackId"=NULL WHERE id=ANY($1::uuid[])`, []string{ids[7], ids[8], ids[9]}); err != nil {
		t.Fatal(err)
	}
	ordinaryQuery.Browse = domain.AlbumBrowse{}
	if n, err := store.SearchStructuredCount(ctx, users[0], ordinaryQuery); err != nil || n != 2 {
		t.Fatal("ordinary search expanded", n, err)
	}
	// 当前授权必须在读取缓存ID时再次执行；不能靠会话创建时的权限续命。
	if _, e = pool.Exec(ctx, `INSERT INTO partner("sharedById","sharedWithId","inTimeline")VALUES($1,$2,true)`, users[1], users[0]); e != nil {
		t.Fatal(e)
	}
	shared, e := store.UnifiedItems(ctx, users[0], false, q, []string{ids[10]}, false)
	if e != nil || len(shared) != 1 {
		t.Fatal("partner fixture", shared, e)
	}
	_, e = pool.Exec(ctx, `UPDATE partner SET "inTimeline"=false WHERE "sharedById"=$1 AND "sharedWithId"=$2`, users[1], users[0])
	if e != nil {
		t.Fatal(e)
	}
	revoked, e := store.UnifiedItems(ctx, users[0], false, q, []string{ids[10], ids[7], ids[8]}, false)
	if e != nil || len(revoked) != 0 {
		t.Fatal("revoked/locked/deleted leaked", revoked, e)
	}
	if e = store.ConfigureUnifiedSearch(ctx); e != nil || !store.unifiedIndexed {
		t.Fatal("optional index probe failed", e)
	}
	short := "ne"
	q.Query = &short
	position = domain.UnifiedPosition{Rank: 4}
	indexed := []string{}
	for {
		page, err := store.UnifiedText(ctx, users[0], false, q, position)
		if err != nil {
			t.Fatal(err)
		}
		indexed = append(indexed, page.IDs...)
		if !page.HasNext {
			break
		}
		position = page.Last
	}
	if strings.Join(indexed, ",") != strings.Join(expected, ",") {
		t.Fatal("short-index changed matches", indexed, expected)
	}
	if _, e = pool.Exec(ctx, `UPDATE asset_exif SET description='旅行 aeae' WHERE "assetId"=$1`, ids[0]); e != nil {
		t.Fatal(e)
	}
	for _, term := range []string{"旅行", "ææ"} {
		q.Query = &term
		page, err := store.UnifiedText(ctx, users[0], false, q, domain.UnifiedPosition{Rank: 4})
		if err != nil || len(page.IDs) != 1 || page.IDs[0] != ids[0] {
			t.Fatal("normalized text mismatch", term, page, err)
		}
	}

	// LIKE特殊字符按字面搜索，不扩大为任意文件名。
	wildcard := "%_"
	q.Query = &wildcard
	page, e := store.UnifiedText(ctx, users[0], false, q, domain.UnifiedPosition{Rank: 4})
	if e != nil || len(page.IDs) != 0 {
		t.Fatal("literal wildcard", page, e)
	}
}

// TestUnifiedMillionPages 独立百万合成库中对照全量参考SQL；只读验证探测阈值不是召回截断。
func TestUnifiedMillionPages(t *testing.T) {
	dsn := os.Getenv("UNIMICH_UNIFIED_TEST_DATABASE_URL")
	owner := os.Getenv("UNIMICH_UNIFIED_MILLION_OWNER")
	if dsn == "" || owner == "" {
		t.Skip("owned million-row fixture not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	var name string
	var count int
	if e = pool.QueryRow(ctx, `SELECT current_database(),(SELECT count(*)FROM asset WHERE "ownerId"=$1::uuid)`, owner).Scan(&name, &count); e != nil || name != "unimich_search_test" || count != 1000000 {
		t.Fatal("owned million-row fixture required", e)
	}
	store := NewWorkerMediaStore(pool, config.IphoneBackup{})
	if e = store.ConfigureUnifiedSearch(ctx); e != nil || !store.unifiedIndexed {
		t.Fatal(e)
	}
	for _, term := range []string{"2026", "旅行", "图", "tr"} {
		pattern := "%" + term + "%"
		// 参考查询不使用被测渠道探测/游标实现，完整计算最高命中渠道后排序。
		rows, e := pool.Query(ctx, `SELECT asset.id::text FROM asset LEFT JOIN asset_exif x ON x."assetId"=asset.id WHERE asset."ownerId"=$1::uuid AND asset.visibility='timeline' AND asset."deletedAt" IS NULL AND (
    f_unaccent(x.description) ILIKE f_unaccent($2) OR f_unaccent(asset."originalFileName") ILIKE f_unaccent($2) OR f_unaccent(asset."originalPath") ILIKE f_unaccent($2) OR EXISTS(SELECT 1 FROM ocr_search o WHERE o."assetId"=asset.id AND f_unaccent(o.text) ILIKE f_unaccent($2)))
    ORDER BY CASE WHEN f_unaccent(x.description) ILIKE f_unaccent($2) THEN 4 WHEN f_unaccent(asset."originalFileName") ILIKE f_unaccent($2) THEN 3 WHEN f_unaccent(asset."originalPath") ILIKE f_unaccent($2) THEN 2 ELSE 1 END DESC,asset.id LIMIT 300`, owner, pattern)
		if e != nil {
			t.Fatal(e)
		}
		expected, e := pgx.CollectRows(rows, pgx.RowTo[string])
		if e != nil {
			t.Fatal(e)
		}
		q := domain.SmartSearchRequest{Query: &term, Legacy: domain.MetadataSearch{Page: 1, Size: 100, Visibility: "timeline"}}
		actual := []string{}
		position := domain.UnifiedPosition{Rank: 4}
		for len(actual) < 300 {
			page, err := store.UnifiedText(ctx, owner, false, q, position)
			if err != nil {
				t.Fatal(err)
			}
			actual = append(actual, page.IDs...)
			position = page.Last
			if !page.HasNext {
				break
			}
		}
		if strings.Join(actual, ",") != strings.Join(expected, ",") {
			t.Fatalf("million-row pages differ for %q: actual=%d expected=%d", term, len(actual), len(expected))
		}
		t.Logf("query=%q verified_items=%d", term, len(actual))
	}
}
