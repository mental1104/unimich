-- 删除前单语句快照；保留原 stack 子成员的 timeline/status 条件和文件数组的未指定排序。
-- name: WorkerAssetForDeletion :one
SELECT jsonb_build_object('id',a.id,'ownerId',a."ownerId",'originalPath',a."originalPath",'libraryId',a."libraryId",
 'livePhotoVideoId',a."livePhotoVideoId",'isOffline',a."isOffline",'backup',a."backupChecksum" IS NOT NULL,
 'size',e."fileSizeInByte",'files',COALESCE((SELECT jsonb_agg(jsonb_build_object('type',f.type,'path',f.path,'isEdited',f."isEdited")) FROM asset_file f WHERE f."assetId"=a.id),'[]'::jsonb),
 'stack',(SELECT jsonb_build_object('id',s.id,'primaryAssetId',s."primaryAssetId",'members',COALESCE((SELECT jsonb_agg(m.id) FROM asset m WHERE m."stackId"=s.id AND m.id!=s."primaryAssetId" AND m.visibility='timeline' AND m.status!='deleted'),'[]'::jsonb)) FROM stack s WHERE s.id=a."stackId"))
FROM asset a LEFT JOIN asset_exif e ON e."assetId"=a.id WHERE a.id=sqlc.arg(id)::uuid;

-- name: DeleteWorkerDeletionStack :exec
DELETE FROM stack WHERE id=sqlc.arg(id)::uuid;

-- 保留原 entity 中 id 自赋值，不能省掉 UPDATE OF id 相关触发器的列集合。
-- name: PromoteWorkerDeletionStack :execrows
UPDATE stack SET id=sqlc.arg(stack_id)::uuid,"primaryAssetId"=sqlc.arg(primary_id)::uuid WHERE id=sqlc.arg(stack_id)::uuid;

-- name: RemoveWorkerDeletionAsset :exec
DELETE FROM asset WHERE id=sqlc.arg(id)::uuid;

-- delta 文本先保留原 JS Number 十进制表示，再由数据库按 bigint 校验，避免 Go 整数溢出。
-- name: DecrementWorkerDeletionUsage :exec
UPDATE public."user" SET "quotaUsageInBytes"="quotaUsageInBytes"+sqlc.arg(delta)::text::bigint,"updatedAt"=sqlc.arg(updated_at)::timestamptz
WHERE id=sqlc.arg(owner_id)::uuid AND "deletedAt" IS NULL;

-- name: WorkerDeletionMotionReferences :one
SELECT count(*) FROM asset WHERE "livePhotoVideoId"=sqlc.arg(motion_id)::uuid;

-- name: ClearWorkerDeletionOriginalMoves :exec
DELETE FROM move_history WHERE "entityId"=sqlc.arg(asset_id)::uuid AND "pathType"='original';
