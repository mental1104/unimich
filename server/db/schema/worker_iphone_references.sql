-- 来自原130条迁移内的严格图像索引，仅供sqlc分析；不是新迁移，不对运行数据库执行DDL。
CREATE TABLE public.fork_iphone_image_fingerprint (
 "assetId" uuid PRIMARY KEY NOT NULL,
 "fileChecksum" bytea NOT NULL,
 "imageFingerprint" text NOT NULL,
 signature text NOT NULL,
 format text NOT NULL
);
