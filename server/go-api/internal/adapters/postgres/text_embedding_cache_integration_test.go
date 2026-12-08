package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/go-api/internal/config"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestTextEmbeddingCacheDatabase 只在独立入口核验的空隔离库运行，测试原向量类型、冲突规则、整批回滚及全局一万条上限。
// 默认无连接参数时明确跳过；不得把普通 go test 的跳过记录报告为数据库验收通过。
func TestTextEmbeddingCacheDatabase(t *testing.T) {
	dsn := os.Getenv("UNIMICH_TEXT_CACHE_TEST_DATABASE_URL")
	project := os.Getenv("UNIMICH_TEXT_CACHE_TEST_PROJECT")
	if dsn == "" {
		t.Skip("owned compatibility database not configured")
	}
	if !regexp.MustCompile(`^immich-contract-[a-f0-9]{10}$`).MatchString(project) {
		t.Fatal("owned project identity required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal("owned database connection failed")
	}
	defer pool.Close()
	var db, application string
	var assets, libraries, cacheCount int64
	if e = pool.QueryRow(ctx, `SELECT current_database(),current_setting('application_name'),(SELECT count(*)FROM asset),(SELECT count(*)FROM library),(SELECT count(*)FROM fork_query_embedding_cache)`).Scan(&db, &application, &assets, &libraries, &cacheCount); e != nil {
		t.Fatal(e)
	}
	if db != "immich" || application != project || assets != 0 || libraries != 0 || cacheCount != 0 {
		t.Fatal("empty owned database preconditions not established")
	}
	revision := "fixture1970-" + domain.NewFutoUUID()
	keys := make([]string, 0, 10200)
	// 清理只限本轮已登记 key，独立短时 context 不因主断言超时失去回收能力。
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if _, err := pool.Exec(cleanup, `DELETE FROM fork_query_embedding_cache WHERE "cacheKey"=ANY($1::text[])`, keys); err != nil {
			t.Errorf("owned cache cleanup failed: %v", err)
		}
	}()
	// entry 登记唯一合成 key，向量为固定二维样本，访问时间位于 1970 年。
	entry := func(n int) domain.TextEmbeddingCacheEntry {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s-%d", revision, n)))
		key := hex.EncodeToString(sum[:])
		keys = append(keys, key)
		return domain.TextEmbeddingCacheEntry{CacheKey: key, CacheRevision: revision, ModelName: "fixture1970", Embedding: "[1,0]", LastUsedAt: time.UnixMilli(100000 + int64(n)).UTC()}
	}
	store, storeErr := NewMediaStore(ctx, pool, config.IphoneBackup{})
	if storeErr != nil {
		t.Fatal(storeErr)
	}
	defer store.Close()
	rows := make([]domain.TextEmbeddingCacheEntry, 101)
	language := "zh"
	for n := range rows {
		rows[n] = entry(n)
		rows[n].Language = &language
	}
	if e = store.SaveTextEmbeddingCache(ctx, rows); e != nil {
		t.Fatal(e)
	}
	got, e := store.TextEmbeddingCache(ctx, revision, 100)
	if e != nil || len(got) != 100 || got[0].CacheKey != rows[100].CacheKey || got[99].CacheKey != rows[1].CacheKey {
		t.Fatalf("restore order/count mismatch: count %d error %v", len(got), e)
	}
	stale := rows[100]
	other := "en"
	stale.CacheRevision = revision + "-wrong"
	stale.ModelName = "wrong"
	stale.Language = &other
	stale.Embedding = "[0,1]"
	stale.LastUsedAt = rows[0].LastUsedAt
	if e = store.SaveTextEmbeddingCache(ctx, []domain.TextEmbeddingCacheEntry{stale}); e != nil {
		t.Fatal(e)
	}
	got, e = store.TextEmbeddingCache(ctx, revision, 1)
	if e != nil || len(got) != 1 || got[0].CacheKey != stale.CacheKey || got[0].Embedding != "[0,1]" || !got[0].LastUsedAt.Equal(rows[100].LastUsedAt) || got[0].ModelName != "fixture1970" || got[0].Language == nil || *got[0].Language != "zh" {
		t.Fatal("original stale-upsert semantics changed")
	}
	good, bad := entry(200), entry(201)
	bad.Embedding = "not-a-vector"
	if e = store.SaveTextEmbeddingCache(ctx, []domain.TextEmbeddingCacheEntry{good, bad}); e == nil {
		t.Fatal("invalid vector accepted")
	}
	var count int
	if e = pool.QueryRow(ctx, `SELECT count(*)FROM fork_query_embedding_cache WHERE "cacheKey"=ANY($1::text[])`, []string{good.CacheKey, bad.CacheKey}).Scan(&count); e != nil || count != 0 {
		t.Fatal("failed batch did not roll back")
	}
	// 使用多于一万条本轮缓存验证实际删除边界；首次写入前已证明全表为空，不涉及任何其他缓存或资产。
	many := make([]domain.TextEmbeddingCacheEntry, 10050)
	for n := range many {
		many[n] = entry(1000 + n)
	}
	if e = store.SaveTextEmbeddingCache(ctx, many); e != nil {
		t.Fatal(e)
	}
	if e = pool.QueryRow(ctx, `SELECT count(*)FROM fork_query_embedding_cache`).Scan(&count); e != nil || count != 10000 {
		t.Fatalf("prune count %d error %v", count, e)
	}
	var min time.Time
	if e = pool.QueryRow(ctx, `SELECT min("lastUsedAt")FROM fork_query_embedding_cache`).Scan(&min); e != nil || !min.Equal(many[50].LastUsedAt) {
		t.Fatal("prune retained wrong boundary")
	}
	if e = pool.QueryRow(ctx, `SELECT count(*)FROM asset`).Scan(&count); e != nil || count != 0 {
		t.Fatal("cache affected media assets")
	}
	if e = store.SaveTextEmbeddingCache(ctx, nil); e != nil {
		t.Fatal(e)
	}
	t.Logf("Verified actual vector storage, 100-row restore, stale conflict, rollback and 10000-row retention for %s", strings.TrimPrefix(project, "immich-contract-"))
}
