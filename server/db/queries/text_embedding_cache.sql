-- name: TextEmbeddingCache :many
SELECT "cacheKey","cacheRevision","modelName",language,embedding::text AS embedding,"lastUsedAt"
FROM fork_query_embedding_cache WHERE "cacheRevision"=$1 ORDER BY "lastUsedAt" DESC,"cacheKey" ASC LIMIT $2;

-- name: SaveTextEmbeddingCacheEntry :exec
-- 原冲突规则只替换向量和最大访问时间；旧快照不能倒退新记录时间，不重写首次登记的模型/语言。
INSERT INTO fork_query_embedding_cache("cacheKey","cacheRevision","modelName",language,embedding,"lastUsedAt")
VALUES(sqlc.arg(cache_key),sqlc.arg(cache_revision),sqlc.arg(model_name),sqlc.narg(language)::text,sqlc.arg(embedding)::text::vector,sqlc.arg(last_used_at)::timestamptz)
ON CONFLICT("cacheKey") DO UPDATE SET embedding=EXCLUDED.embedding,"lastUsedAt"=GREATEST(fork_query_embedding_cache."lastUsedAt",EXCLUDED."lastUsedAt");

-- name: PruneTextEmbeddingCache :exec
-- 只清理可重算文字缓存，保留全表最近一万条；不删除照片及 smart_search 图像向量。
DELETE FROM fork_query_embedding_cache WHERE "cacheKey" IN (
 SELECT "cacheKey" FROM fork_query_embedding_cache ORDER BY "lastUsedAt" DESC,"cacheKey" ASC OFFSET 10000
);
