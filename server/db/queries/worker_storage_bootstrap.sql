-- 原system metadata读取；没有键时由业务选择mountChecks默认，不改其它配置。
-- name: WorkerStorageBootstrapMetadata :one
SELECT value FROM system_metadata WHERE key=$1;
-- 原set替换单个完整JSON对象；保留system-flags所有非mountChecks字段。
-- name: SetWorkerStorageBootstrapMetadata :exec
INSERT INTO system_metadata(key,value)VALUES($1,$2)ON CONFLICT(key)DO UPDATE SET value=EXCLUDED.value;
-- 原getFileSamples从asset_file无排序取3条；仅首个样本决定历史root，不扫描原片。
-- name: WorkerStorageBootstrapSamples :many
SELECT path FROM asset_file LIMIT 3;
-- 原路径迁移四表在单一事务无WHERE更新，保留未命中行也触发原updateId更新的语义。
-- name: MigrateWorkerStorageBootstrapAssets :exec
UPDATE asset SET "originalPath"=regexp_replace("originalPath",sqlc.arg(source_regex)::text,sqlc.arg(target)::text);
-- 原asset_file派生路径迁移，不改isEdited或实际文件。
-- name: MigrateWorkerStorageBootstrapFiles :exec
UPDATE asset_file SET path=regexp_replace(path,sqlc.arg(source_regex)::text,sqlc.arg(target)::text);
-- 原person头像路径迁移，不改人脸/用户归属。
-- name: MigrateWorkerStorageBootstrapPeople :exec
UPDATE person SET "thumbnailPath"=regexp_replace("thumbnailPath",sqlc.arg(source_regex)::text,sqlc.arg(target)::text);
-- 原user头像路径迁移，不改其它用户字段或任何磁盘文件。
-- name: MigrateWorkerStorageBootstrapUsers :exec
UPDATE "user" SET "profileImagePath"=regexp_replace("profileImagePath",sqlc.arg(source_regex)::text,sqlc.arg(target)::text);
