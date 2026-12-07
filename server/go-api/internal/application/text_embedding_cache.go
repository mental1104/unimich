package application

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"sort"
	"sync"
	"time"
)

const textEmbeddingCapacity = 100

// TextEmbeddingCache 保留原 100 项 LRU 和请求作用域；只保存摘要与向量，不保存查询明文。
// mu 保护查找、访问时间与淘汰顺序；数据库快照由搜索服务生命周期负责。
type TextEmbeddingCache struct {
	mu       sync.Mutex
	revision string
	items    map[string]*list.Element
	newest   *list.List
}

// NewTextEmbeddingCache 为 revision 创建固定容量的内存缓存，不读取环境、模型或数据库。
func NewTextEmbeddingCache(revision string) *TextEmbeddingCache {
	return &TextEmbeddingCache{revision: revision, items: make(map[string]*list.Element), newest: list.New()}
}

// textEmbeddingKey 按原 JSON.stringify([revision,model,language??null,query]) 计算 SHA-256，不归一化语言或原文。
func textEmbeddingKey(revision string, request domain.TextEncodingRequest) string {
	value, _ := domain.FutoJSON([]any{revision, request.ModelName, request.Language, request.Query})
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

// copyTextEmbedding 克隆 row 的可空语言指针；Go time.Time 是值，快照修改不会改变内部时间。
func copyTextEmbedding(row domain.TextEmbeddingCacheEntry) domain.TextEmbeddingCacheEntry {
	if row.Language != nil {
		value := *row.Language
		row.Language = &value
	}
	return row
}

// Get 返回 request 命中向量与存在标志；命中更新毫秒访问时间和 LRU，但不访问数据库。
// 空向量字符串仍可存在，调用方按原服务的 falsy 规则决定是否重新编码。
func (c *TextEmbeddingCache) Get(request domain.TextEncodingRequest) (string, bool) {
	key := textEmbeddingKey(c.revision, request)
	c.mu.Lock()
	defer c.mu.Unlock()
	item, ok := c.items[key]
	if !ok {
		return "", false
	}
	row := item.Value.(domain.TextEmbeddingCacheEntry)
	row.LastUsedAt = time.Now().UTC().Truncate(time.Millisecond)
	item.Value = row
	c.newest.MoveToFront(item)
	return row.Embedding, true
}

// Set 为 request 保存真实 embedding；允许空字符串但不负责判断模型输出是否可供数据库解析。
func (c *TextEmbeddingCache) Set(request domain.TextEncodingRequest, embedding string) {
	row := domain.TextEmbeddingCacheEntry{CacheKey: textEmbeddingKey(c.revision, request), CacheRevision: c.revision, ModelName: request.ModelName, Language: request.Language, Embedding: embedding, LastUsedAt: time.Now().UTC().Truncate(time.Millisecond)}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.put(row)
}

// put 由持有 mu 的调用方更新或插入 row，并淘汰最久未使用项；不把内部指针借给调用方。
func (c *TextEmbeddingCache) put(row domain.TextEmbeddingCacheEntry) {
	row = copyTextEmbedding(row)
	if item, ok := c.items[row.CacheKey]; ok {
		item.Value = row
		c.newest.MoveToFront(item)
		return
	}
	item := c.newest.PushFront(row)
	c.items[row.CacheKey] = item
	if c.newest.Len() > textEmbeddingCapacity {
		oldest := c.newest.Back()
		delete(c.items, oldest.Value.(domain.TextEmbeddingCacheEntry).CacheKey)
		c.newest.Remove(oldest)
	}
}

// Restore 稳定按访问时间从旧到新恢复 rows，仅接受当前世代，不覆盖本代已计算的新值。
// 输入行和语言指针均复制，数据库微秒时间按原 JavaScript Date 截至毫秒。
func (c *TextEmbeddingCache) Restore(rows []domain.TextEmbeddingCacheEntry) {
	ordered := append([]domain.TextEmbeddingCacheEntry{}, rows...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].LastUsedAt.UnixMilli() < ordered[j].LastUsedAt.UnixMilli() })
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, row := range ordered {
		if _, exists := c.items[row.CacheKey]; row.CacheRevision == c.revision && !exists {
			row.LastUsedAt = row.LastUsedAt.UTC().Truncate(time.Millisecond)
			c.put(row)
		}
	}
}

// Snapshot 返回从最近访问到最旧的独立记录，与原 LRUMap.forEach 一致；不包括查询明文。
func (c *TextEmbeddingCache) Snapshot() []domain.TextEmbeddingCacheEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	rows := make([]domain.TextEmbeddingCacheEntry, 0, c.newest.Len())
	for item := c.newest.Front(); item != nil; item = item.Next() {
		rows = append(rows, copyTextEmbedding(item.Value.(domain.TextEmbeddingCacheEntry)))
	}
	return rows
}
