-- 原getRandomFace没有排序/owner限制；只使用第一张未删除且visible脸，不从人物的owner再筛选。
-- name: WorkerThumbnailRandomFace :one
SELECT id FROM asset_face WHERE "personGroupId"=$1 AND "deletedAt"IS NULL AND "isVisible"IS TRUE LIMIT 1;
-- 原人物UPDATE返回的sharing对象未被使用，此处仅落实引用变更，不改其他字段。
-- name: SetWorkerThumbnailPersonFace :exec
UPDATE person SET "faceAssetId"=sqlc.arg(face_id)::uuid WHERE "ownerId"=sqlc.arg(owner_id)::uuid AND "personGroupId"=sqlc.arg(person_group_id)::uuid;
-- 只有普通缩略图作业写本阶段；编辑和人物任务不应重置此账本。
-- name: QueueWorkerThumbnailTasks :exec
INSERT INTO fork_asset_task_status("assetId","taskName",status,"queuedAt")SELECT DISTINCT unnest(sqlc.arg(ids)::uuid[]),'thumbnail-generation','queued',sqlc.arg(now)::timestamptz ON CONFLICT("assetId","taskName")DO UPDATE SET status='queued',generation=fork_asset_task_status.generation+1,"queuedAt"=excluded."queuedAt","startedAt"=NULL,"completedAt"=NULL,"failedAt"=NULL,"errorMessage"=NULL,"updatedAt"=excluded."queuedAt";

-- 原人物查询只排除脸deletedAt，preview是未编辑版本；资产删除/visibility不额外筛除。
-- name: WorkerPersonThumbnailData :one
SELECT jsonb_build_object('X1',f."boundingBoxX1",'Y1',f."boundingBoxY1",'X2',f."boundingBoxX2",'Y2',f."boundingBoxY2",'OldWidth',f."imageWidth",'OldHeight',f."imageHeight",'Type',a.type,'OriginalPath',a."originalPath",'ExifOrientation',e.orientation,'PreviewPath',(SELECT path FROM asset_file WHERE "assetId"=a.id AND type='preview' AND "isEdited"=false))FROM person p JOIN asset_face f ON f.id=p."faceAssetId" JOIN asset a ON a.id=f."assetId" LEFT JOIN asset_exif e ON e."assetId"=a.id WHERE p."ownerId"=sqlc.arg(owner_id)::uuid AND p."personGroupId"=sqlc.arg(person_group_id)::uuid AND f."deletedAt" IS NULL;
-- 保留原person UPDATE携带身份字段的同值赋值，路径提交与文件生成分开，不包装新事务。
-- name: SaveWorkerPersonThumbnail :exec
UPDATE person SET "ownerId"=sqlc.arg(owner_id)::uuid,"personGroupId"=sqlc.arg(person_group_id)::uuid,"thumbnailPath"=sqlc.arg(path)::text WHERE "ownerId"=sqlc.arg(owner_id)::uuid AND "personGroupId"=sqlc.arg(person_group_id)::uuid;
