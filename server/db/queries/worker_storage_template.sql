-- 原420长期会话锁，每个moveAsset单独持有，不把整个批量或原片/sidecar改成数据库事务。
-- name: LockWorkerStorageTemplate :exec
SELECT pg_advisory_lock(420);
-- name: UnlockWorkerStorageTemplate :exec
SELECT pg_advisory_unlock(420);

-- name: WorkerStorageTemplateUserLabel :one
SELECT "storageLabel" FROM "user" WHERE id=sqlc.arg(id)::uuid AND "deletedAt" IS NULL;

-- name: WorkerStorageTemplateUserLabels :many
SELECT id,"storageLabel" FROM "user" WHERE "deletedAt" IS NULL ORDER BY "createdAt" DESC;

-- 原用户可访问且未删除的最新相簿，不擅自限定相簿owner；日期仍在需要时单独查询。
-- name: WorkerStorageTemplateAlbum :one
SELECT a.id,a."albumName" FROM album a JOIN album_asset aa ON aa."albumId"=a.id
WHERE aa."assetId"=sqlc.arg(asset_id)::uuid AND a."deletedAt" IS NULL AND EXISTS(SELECT 1 FROM album_user u WHERE u."albumId"=a.id AND u."userId"=sqlc.arg(owner_id)::uuid)
ORDER BY a."createdAt" DESC LIMIT 1;

-- name: WorkerStorageTemplateAlbumDates :one
SELECT min((a."localDateTime" AT TIME ZONE 'UTC')::date)::timestamptz AS start_date,max((a."localDateTime" AT TIME ZONE 'UTC')::date)::timestamptz AS end_date
FROM asset a JOIN album_asset aa ON aa."assetId"=a.id WHERE aa."albumId"=sqlc.arg(album_id)::uuid AND a.visibility IN('timeline','archive') AND a."deletedAt" IS NULL GROUP BY aa."albumId";

-- 只清理无资产的original历史，其他类型和有效原片恢复资料保留。
-- name: CleanWorkerStorageTemplateHistory :exec
DELETE FROM move_history m WHERE m."pathType"='original' AND m."entityId" NOT IN(SELECT a.id FROM asset a WHERE a.id=m."entityId");

-- name: CleanWorkerStorageTemplateHistorySingle :exec
DELETE FROM move_history WHERE "pathType"='original' AND "entityId"=sqlc.arg(asset_id)::uuid;

-- 原AssetRepository.update仅变路径，原触发器拥有updatedAt/updateId；没有行沿executeTakeFirstOrThrow失败。
-- name: SaveWorkerStorageTemplateOriginal :one
UPDATE asset SET "originalPath"=sqlc.arg(path)::varchar WHERE id=sqlc.arg(id)::uuid RETURNING id;
