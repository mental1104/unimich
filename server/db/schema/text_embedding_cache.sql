-- 仅供 sqlc 解析原迁移已有表，不执行 DDL；vector 运算/存储继续由原 PostgreSQL 扩展负责。
CREATE TABLE public.fork_query_embedding_cache (
 "cacheKey" varchar(64) NOT NULL PRIMARY KEY,
 "cacheRevision" text NOT NULL,
 "modelName" text NOT NULL,
 language text,
 embedding vector NOT NULL,
 "lastUsedAt" timestamptz NOT NULL
);
