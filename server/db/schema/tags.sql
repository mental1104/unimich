-- 固定隔离参照 schema 的标签闭包，仅供 sqlc 分析，不由 Go 执行 DDL。
CREATE TABLE public.tag_closure (
 id_ancestor uuid NOT NULL,
 id_descendant uuid NOT NULL
);
