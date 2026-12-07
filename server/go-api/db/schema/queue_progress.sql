-- 只供 sqlc 解析：来自本任务隔离库的原 worker 迁移结果，不执行或改变生产 DDL。
CREATE TABLE public.asset_job_status (
 "assetId" uuid NOT NULL,
 "facesRecognizedAt" timestamp with time zone,
 "metadataExtractedAt" timestamp with time zone,
 "duplicatesDetectedAt" timestamp with time zone,
 "ocrAt" timestamp with time zone
);

-- smart_search 来自原迁移；embedding 由原数据库 vector 扩展和既有维数约束拥有，不执行迁移。
CREATE TABLE public.smart_search ("assetId" uuid NOT NULL, embedding vector NOT NULL);
