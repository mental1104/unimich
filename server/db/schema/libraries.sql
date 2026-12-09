-- 原 library 表的只读 schema 声明，仅供 sqlc 分析；Go 不执行 DDL 或迁移。
CREATE TABLE public.library (
 id uuid NOT NULL PRIMARY KEY, name varchar NOT NULL, "ownerId" uuid NOT NULL,
 "importPaths" text[] NOT NULL,"exclusionPatterns" text[] NOT NULL,
 "createdAt" timestamptz NOT NULL,"updatedAt" timestamptz NOT NULL,
 "deletedAt" timestamptz,"refreshedAt" timestamptz,"updateId" uuid NOT NULL
);
