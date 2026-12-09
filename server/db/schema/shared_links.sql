-- 从同一冻结参照 schema 提取，仅供 sqlc 分析，不由 Go 执行 DDL。
CREATE TABLE public.shared_link_asset (
 "assetId" uuid NOT NULL,
 "sharedLinkId" uuid NOT NULL
);
