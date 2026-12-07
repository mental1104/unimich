-- 仅供sqlc分析原Fork表，不执行DDL、不新增或改写生产迁移。
CREATE TABLE public.fork_iphone_upload_origin(
 "assetId"uuid PRIMARY KEY,"originalPath"varchar NOT NULL,checksum bytea NOT NULL,recovery bytea,snapshot jsonb NOT NULL,"recoveredAssetId"uuid
);
