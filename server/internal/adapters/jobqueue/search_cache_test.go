package jobqueue

import (
	"context"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/redis/go-redis/v9"
	"os"
	"sort"
	"strings"
	"testing"
	"time"
)

func isolatedSearchCache(t *testing.T) *SearchCache {
	t.Helper()
	addr := os.Getenv("UNIMICH_SEARCH_TEST_REDIS")
	if addr == "" {
		t.Skip("dedicated Valkey fixture not configured")
	}
	if !strings.HasPrefix(addr, "127.0.0.1:") {
		t.Fatal("loopback dedicated fixture required")
	}
	c := NewSearchCache(addr, "", "", 0)
	c.prefix = "unimich-search-test:" + domain.NewFutoUUID() + ":"
	if e := c.client.Ping(context.Background()).Err(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		keys, e := c.client.Keys(ctx, c.prefix+"*").Result()
		if e == nil && len(keys) > 0 {
			_ = c.client.Unlink(ctx, keys...).Err()
		}
		_ = c.Close()
	})
	return c
}
func searchCacheSession() domain.UnifiedSession {
	text := "synthetic query"
	return domain.UnifiedSession{ID: domain.NewFutoUUID(), Owner: "fixture-owner", Status: "pending", Fingerprint: "fingerprint", Key: []byte("private cursor key"), Query: domain.SmartSearchRequest{Query: &text}}
}
func TestUnifiedCacheTTLIdempotentAppendAndPages(t *testing.T) {
	c := isolatedSearchCache(t)
	ctx := context.Background()
	j := searchCacheSession()
	if e := c.Create(ctx, j); e != nil {
		t.Fatal(e)
	}
	if e := c.Create(ctx, j); e != nil {
		t.Fatal("create replay failed", e)
	}
	saved, e := c.Load(ctx, j.ID)
	if e != nil || saved.Owner != j.Owner || string(saved.Key) != string(j.Key) {
		t.Fatal(saved, e)
	}
	ok, e := c.Claim(ctx, j.ID, "lease", 0)
	if e != nil || !ok {
		t.Fatal(ok, e)
	}
	if ok, _ = c.Claim(ctx, j.ID, "other", 0); ok {
		t.Fatal("two workers claimed same snapshot")
	}
	if ok, e := c.Claim(ctx, j.ID, "lease", 0); e != nil || !ok {
		t.Fatal("claim replay failed", ok, e)
	}
	ids := []string{domain.NewFutoUUID(), domain.NewFutoUUID(), domain.NewFutoUUID()}
	if e = c.Append(ctx, j.ID, "lease", ids); e != nil {
		t.Fatal(e)
	}
	if e = c.Append(ctx, j.ID, "lease", ids); e != nil {
		t.Fatal("network replay not idempotent", e)
	}
	if n := c.client.LLen(ctx, c.keys(j.ID)[1]).Val(); n != 3 {
		t.Fatal("append replay duplicated results", n)
	}
	if e = c.Append(ctx, j.ID, "other", ids); e == nil {
		t.Fatal("foreign lease wrote")
	}
	ttl := c.client.PTTL(ctx, c.keys(j.ID)[1]).Val()
	metaTTL := c.client.PTTL(ctx, c.keys(j.ID)[0]).Val()
	if ttl <= 0 || ttl > 600*time.Second || ttl-metaTTL > 20*time.Millisecond {
		t.Fatal(ttl, metaTTL)
	}
	if e = c.Finish(ctx, j.ID, "lease", "ready"); e != nil {
		t.Fatal(e)
	}
	page, e := c.Read(ctx, j.ID, 1, 2)
	if e != nil || len(page) != 2 || page[0] != ids[1] || page[1] != ids[2] {
		t.Fatal(page, e)
	}
	saved, e = c.Load(ctx, j.ID)
	if e != nil || saved.Status != "ready" {
		t.Fatal(saved, e)
	}
}
func TestUnifiedCacheExpiryAndLostLeaseDoNotResurrect(t *testing.T) {
	c := isolatedSearchCache(t)
	ctx := context.Background()
	j := searchCacheSession()
	if e := c.Create(ctx, j); e != nil {
		t.Fatal(e)
	}
	if ok, e := c.Claim(ctx, j.ID, "old", 0); e != nil || !ok {
		t.Fatal(ok, e)
	}
	_ = c.client.Del(ctx, c.keys(j.ID)[2]).Err()
	if ok, e := c.Claim(ctx, j.ID, "new", 0); e != nil || !ok {
		t.Fatal(ok, e)
	}
	if e := c.Finish(ctx, j.ID, "old", "ready"); e != nil {
		t.Fatal(e)
	}
	saved, _ := c.Load(ctx, j.ID)
	if saved.Status != "pending" {
		t.Fatal("stale worker published")
	}
	_ = c.client.Del(ctx, c.keys(j.ID)[0]).Err()
	if e := c.Append(ctx, j.ID, "new", []string{domain.NewFutoUUID()}); e == nil {
		t.Fatal("expired session resurrected")
	}
	if _, e := c.Read(ctx, j.ID, 0, 100); e == nil {
		t.Fatal("expiry reported as empty result")
	}
	if saved, e := c.Load(ctx, j.ID); e != nil || saved != nil {
		t.Fatal(saved, e)
	}
}
func TestUnifiedCacheFailureAndOwnerEviction(t *testing.T) {
	c := isolatedSearchCache(t)
	ctx := context.Background()
	first := searchCacheSession()
	if e := c.Create(ctx, first); e != nil {
		t.Fatal(e)
	}
	ok, e := c.Claim(ctx, first.ID, "lease", 0)
	if e != nil || !ok {
		t.Fatal(ok, e)
	}
	if e = c.Append(ctx, first.ID, "lease", []string{domain.NewFutoUUID()}); e != nil {
		t.Fatal(e)
	}
	if e = c.Finish(ctx, first.ID, "lease", "failed"); e != nil {
		t.Fatal(e)
	}
	if n := c.client.LLen(ctx, c.keys(first.ID)[1]).Val(); n != 1 {
		t.Fatal("failed extension lost cached results", n)
	}
	if ok, e = c.Claim(ctx, first.ID, "retry", 0); e != nil || !ok {
		t.Fatal("explicit retry could not claim", ok, e)
	}
	// 固定更早的score，避免同秒创建时UUID排序影响选出的最旧会话。
	_ = c.client.ZAddArgs(ctx, c.prefix+"owner:"+first.Owner, redis.ZAddArgs{Members: []redis.Z{{Score: float64(time.Now().Unix() + 599), Member: first.ID}}}).Err()
	for i := 0; i < 4; i++ {
		j := searchCacheSession()
		if e = c.Create(ctx, j); e != nil {
			t.Fatal(e)
		}
	}
	saved, e := c.Load(ctx, first.ID)
	if e != nil || saved != nil {
		t.Fatal("owner cache capacity not bounded", saved, e)
	}
}

func TestUnifiedCacheMillionIDs(t *testing.T) {
	if os.Getenv("UNIMICH_SEARCH_TEST_MILLION") != "1" {
		t.Skip("million-ID isolated fixture disabled")
	}
	c := isolatedSearchCache(t)
	ctx := context.Background()
	j := searchCacheSession()
	if e := c.Create(ctx, j); e != nil {
		t.Fatal(e)
	}
	if ok, e := c.Claim(ctx, j.ID, "million", 0); e != nil || !ok {
		t.Fatal(ok, e)
	}
	start := time.Now()
	for offset := int64(0); offset < 1000000; {
		batch := make([]string, 0, 256)
		for len(batch) < 256 && offset+int64(len(batch)) < 1000000 {
			batch = append(batch, fmt.Sprintf("00000000-0000-4000-8000-%012d", offset+int64(len(batch))))
		}
		if e := c.Append(ctx, j.ID, "million", batch); e != nil {
			t.Fatal(e)
		}
		offset += int64(len(batch))
		if offset%65536 == 0 {
			if ok, e := c.Renew(ctx, j.ID, "million"); e != nil || !ok {
				t.Fatal(ok, e)
			}
		}
	}
	if e := c.Finish(ctx, j.ID, "million", "ready"); e != nil {
		t.Fatal(e)
	}
	samples := []time.Duration{}
	for i := 0; i < 30; i++ {
		before := time.Now()
		ids, e := c.Read(ctx, j.ID, 900000, 100)
		samples = append(samples, time.Since(before))
		if e != nil || len(ids) != 100 || ids[0] != "00000000-0000-4000-8000-000000900000" || ids[99] != "00000000-0000-4000-8000-000000900099" {
			t.Fatal(ids, e)
		}
	}
	sort.Slice(samples, func(i, k int) bool { return samples[i] < samples[k] })
	bytes, e := c.client.MemoryUsage(ctx, c.keys(j.ID)[1]).Result()
	if e != nil {
		t.Fatal(e)
	}
	t.Logf("million_ids=1000000 list_memory_bytes=%d total_write_time=%s deep_page_100_p95=%s", bytes, time.Since(start), samples[28])
}

func TestUnifiedCacheExpansionKeepsPrefixDeduplicatesAndRejectsStaleWork(t *testing.T) {
	c := isolatedSearchCache(t)
	ctx := context.Background()
	j := searchCacheSession()
	if e := c.Create(ctx, j); e != nil {
		t.Fatal(e)
	}
	ids := []string{domain.NewFutoUUID(), domain.NewFutoUUID(), domain.NewFutoUUID()}
	if ok, e := c.Claim(ctx, j.ID, "first", 0); e != nil || !ok {
		t.Fatal(ok, e)
	}
	if e := c.Append(ctx, j.ID, "first", ids[:2]); e != nil {
		t.Fatal(e)
	}
	if e := c.Advance(ctx, j.ID, "first", 512, false); e != nil {
		t.Fatal(e)
	}
	if ok, e := c.Claim(ctx, j.ID, "stale", 0); e != nil || ok {
		t.Fatal("stale work expanded cache", ok, e)
	}
	if ok, e := c.Claim(ctx, j.ID, "second", 512); e != nil || !ok {
		t.Fatal(ok, e)
	}
	for i := 0; i < 2; i++ {
		if e := c.Append(ctx, j.ID, "second", []string{ids[1], ids[2], ids[0]}); e != nil {
			t.Fatal(e)
		}
	}
	if saved, e := c.Load(ctx, j.ID); e != nil || saved.Published != 2 {
		t.Fatal("unpublished extension leaked", saved, e)
	}
	if e := c.Advance(ctx, j.ID, "second", 1024, true); e != nil {
		t.Fatal(e)
	}
	if saved, e := c.Load(ctx, j.ID); e != nil || saved.Published != 3 || !saved.Complete {
		t.Fatal("publication incomplete", saved, e)
	}
	page, e := c.Read(ctx, j.ID, 0, 100)
	if e != nil || fmt.Sprint(page) != fmt.Sprint(ids) {
		t.Fatal(page, e)
	}
	if ok, e := c.Claim(ctx, j.ID, "done", 1024); e != nil || ok {
		t.Fatal("completed cache restarted", ok, e)
	}
	if e := c.Delete(ctx, j.ID); e != nil {
		t.Fatal(e)
	}
	if c.client.Exists(ctx, c.prefix+j.ID+":seen").Val() != 0 {
		t.Fatal("dedup set leaked")
	}
}
