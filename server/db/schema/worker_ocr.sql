-- 仅用于 sqlc 分析；线上表及索引继续由原迁移维护。
CREATE TABLE public.ocr_search("assetId" uuid PRIMARY KEY,text text NOT NULL);
