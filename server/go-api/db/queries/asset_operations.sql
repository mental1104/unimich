-- 判重包括已回收资产；已配置备份库时按合成内容指纹返回，客户端代表最后覆盖同一指纹。
-- name: BulkUploadChecks :many
SELECT a.id,a."deletedAt",CASE WHEN sqlc.narg(backup_library)::uuid IS NULL THEN a.checksum ELSE COALESCE(a."backupChecksum",a."contentChecksum",a.checksum) END::bytea AS matched_checksum
FROM asset a WHERE a."ownerId"=sqlc.arg(owner_id)::uuid AND
(a.checksum=ANY(sqlc.arg(checksums)::bytea[]) OR (a."libraryId"=sqlc.narg(backup_library)::uuid AND NOT a."isOffline"
AND COALESCE(a."backupChecksum",a."contentChecksum")=ANY(sqlc.arg(checksums)::bytea[])
AND EXISTS(SELECT 1 FROM library l WHERE l.id=a."libraryId" AND l."deletedAt" IS NULL)))
ORDER BY (a."clientChecksum" IS NOT NULL) ASC;

-- name: AssetTaskTypes :many
SELECT id,type FROM asset WHERE id=ANY(sqlc.arg(ids)::uuid[]);

-- 使用一个原阶段批量 upsert；metadata force 才重置 attempts，其余阶段保留累计次数。
-- name: QueueRequestedAssetTasks :exec
INSERT INTO fork_asset_task_status("assetId","taskName",status,"queuedAt")
SELECT DISTINCT unnest(sqlc.arg(ids)::uuid[]),sqlc.arg(task)::varchar,'queued',now()
ON CONFLICT("assetId","taskName") DO UPDATE SET status='queued',attempts=CASE WHEN sqlc.arg(reset_attempts)::boolean THEN 0 ELSE fork_asset_task_status.attempts END,
generation=fork_asset_task_status.generation+1,"queuedAt"=excluded."queuedAt","startedAt"=NULL,"completedAt"=NULL,"failedAt"=NULL,"errorMessage"=NULL,"updatedAt"=excluded."queuedAt";

-- name: FailRequestedAssetTasks :exec
UPDATE fork_asset_task_status SET status='failed',"failedAt"=now(),"updatedAt"=now(),"errorMessage"=sqlc.arg(message)::varchar
WHERE "assetId"=ANY(sqlc.arg(ids)::uuid[]) AND "taskName"=sqlc.arg(task)::varchar;
