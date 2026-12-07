package postgres

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TextEmbeddingCache 在 ctx 下恢复 revision 的最近 limit 条记录，保留原排序及数据库向量格式。
func (s *MediaStore) TextEmbeddingCache(ctx context.Context, revision string, limit int32) ([]domain.TextEmbeddingCacheEntry, error) {
	rows, e := s.q.TextEmbeddingCache(ctx, sqlcgen.TextEmbeddingCacheParams{CacheRevision: revision, Limit: limit})
	if e != nil {
		return nil, e
	}
	out := make([]domain.TextEmbeddingCacheEntry, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.TextEmbeddingCacheEntry{CacheKey: row.CacheKey, CacheRevision: row.CacheRevision, ModelName: row.ModelName, Language: row.Language, Embedding: row.Embedding, LastUsedAt: row.LastUsedAt})
	}
	return out, nil
}

// SaveTextEmbeddingCache 在 ctx 下原子保存唯一 key 的 rows 并清理一万条以外的派生缓存；空输入不访问数据库。
// 冲突时只改 embedding/最大访问时间；任一向量写入失败会回滚整批和清理，不触及照片或图像向量。
func (s *MediaStore) SaveTextEmbeddingCache(ctx context.Context, rows []domain.TextEmbeddingCacheEntry) error {
	if len(rows) == 0 {
		return nil
	}
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	for _, row := range rows {
		if e = q.SaveTextEmbeddingCacheEntry(ctx, sqlcgen.SaveTextEmbeddingCacheEntryParams{CacheKey: row.CacheKey, CacheRevision: row.CacheRevision, ModelName: row.ModelName, Language: row.Language, Embedding: row.Embedding, LastUsedAt: row.LastUsedAt}); e != nil {
			return e
		}
	}
	if e = q.PruneTextEmbeddingCache(ctx); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
