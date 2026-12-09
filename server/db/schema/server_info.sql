-- 仅供 sqlc 描述既有 worker 管理的表，不执行迁移。
CREATE TABLE version_history (id uuid NOT NULL, "createdAt" timestamptz NOT NULL, version varchar NOT NULL);
CREATE TABLE system_metadata (key varchar PRIMARY KEY, value jsonb NOT NULL);
