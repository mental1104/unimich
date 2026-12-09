-- 仅补充原插件真实表的执行列供 sqlc 分析；不是迁移，不对运行数据库执行。
ALTER TABLE public.plugin ADD COLUMN "wasmBytes" bytea NOT NULL;
ALTER TABLE public.plugin ADD COLUMN "sha256hash" bytea NOT NULL;
