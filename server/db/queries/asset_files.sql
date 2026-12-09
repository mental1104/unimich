-- 原查询不按文件类型排序；false 是有效筛选值，不能当成缺失。
-- name: SearchAssetFiles :many
SELECT * FROM asset_file WHERE "assetId"=sqlc.arg(asset_id)
AND (sqlc.narg(file_type)::varchar IS NULL OR type=sqlc.narg(file_type)::varchar)
AND (sqlc.narg(is_edited)::boolean IS NULL OR "isEdited"=sqlc.narg(is_edited)::boolean)
AND (sqlc.narg(is_progressive)::boolean IS NULL OR "isProgressive"=sqlc.narg(is_progressive)::boolean)
AND (sqlc.narg(is_transparent)::boolean IS NULL OR "isTransparent"=sqlc.narg(is_transparent)::boolean);

-- name: AssetFileByID :one
SELECT * FROM asset_file WHERE id=$1;

-- 与原 AssetFileAccess 相同：管理员不能越权，不额外排除软删除资产；PIN 解锁只影响本人。
-- name: OwnsAssetFile :one
SELECT EXISTS(SELECT 1 FROM asset_file f JOIN asset a ON a.id=f."assetId"
WHERE f.id=sqlc.arg(file_id) AND a."ownerId"=sqlc.arg(user_id)
AND (sqlc.arg(elevated)::boolean OR a.visibility!='locked'));

-- name: DeleteAssetFileRecord :exec
DELETE FROM asset_file WHERE id=$1;
