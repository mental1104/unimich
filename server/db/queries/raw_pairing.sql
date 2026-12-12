-- name: PhotoPairRows :many
-- 只投影判断所需信息。仅管理员主动预览时读取本人历史，不返回原片路径。
SELECT a.id,a."originalFileName",a."originalPath",a."libraryId",a."isExternal",a.visibility,a."stackId",
 a."fileCreatedAt",a."livePhotoVideoId",a."updatedAt",a.thumbhash,e.model,e.make,e."dateTimeOriginal",e."lensModel",
 e."fNumber",e."focalLength",e.iso,e."exposureTime",e."livePhotoCID",ci."fileSHA256"
FROM public.asset a JOIN public.asset_exif e ON e."assetId"=a.id
LEFT JOIN public.fork_content_index ci ON ci."assetId"=a.id AND ci.status='ready' AND ci."fingerprintVersion"=1
WHERE a."ownerId"=sqlc.arg(owner_id) AND a.type='IMAGE' AND a."deletedAt" IS NULL AND NOT a."isOffline"
 AND a.visibility IN ('timeline','archive') AND (sqlc.arg(history)::boolean OR a.id=ANY(sqlc.arg(ids)::uuid[]))
 AND NOT EXISTS(SELECT 1 FROM public.fork_photo_edit_version v WHERE v.id=a.id AND v.kind='upload')
ORDER BY a.id;

-- name: PhotoPairNearby :many
-- 拍摄时间用于缩小搜索范围，最终仍比较实际 EXIF。文件名通道兼容运动相机时间偏差。
SELECT a.id FROM public.asset a
WHERE a."ownerId"=sqlc.arg(owner_id) AND a."libraryId" IS NOT DISTINCT FROM sqlc.narg(library_id)::uuid
 AND a."isExternal"=sqlc.arg(is_external) AND a.type='IMAGE' AND a.visibility=sqlc.arg(visibility)
 AND a."deletedAt" IS NULL AND NOT a."isOffline"
 AND (a."fileCreatedAt" BETWEEN sqlc.arg(start_at)::timestamptz AND sqlc.arg(end_at)::timestamptz
 OR a."originalFileName" ILIKE sqlc.arg(pattern)::text ESCAPE '!')
ORDER BY a.id LIMIT 129;

-- name: PhotoPairNearbyIndexed :many
-- 仅用于简单 ASCII 前缀。利用现有文件名三元组索引预筛，保持原 ILIKE 复核和统一截断。
SELECT a.id FROM public.asset a
WHERE a."ownerId"=sqlc.arg(owner_id) AND a."libraryId" IS NOT DISTINCT FROM sqlc.narg(library_id)::uuid
 AND a."isExternal"=sqlc.arg(is_external) AND a.type='IMAGE' AND a.visibility=sqlc.arg(visibility)
 AND a."deletedAt" IS NULL AND NOT a."isOffline"
 AND (a."fileCreatedAt" BETWEEN sqlc.arg(start_at)::timestamptz AND sqlc.arg(end_at)::timestamptz
 OR f_unaccent(a."originalFileName") ILIKE sqlc.arg(pattern)::text ESCAPE '!'
    AND a."originalFileName" ILIKE sqlc.arg(pattern)::text ESCAPE '!')
ORDER BY a.id LIMIT 129;

-- name: PhotoPairPreviews :many
SELECT "assetId",path FROM public.asset_file WHERE "assetId"=ANY(sqlc.arg(ids)::uuid[]) AND type='preview' AND NOT "isEdited";

-- name: LockPhotoPair :many
SELECT id FROM public.asset WHERE id=ANY(sqlc.arg(ids)::uuid[]) AND "ownerId"=sqlc.arg(owner_id) ORDER BY id FOR UPDATE;

-- name: LockRawPairOwner :exec
SELECT pg_advisory_xact_lock(hashtextextended('raw-pair:'||sqlc.arg(owner_id)::text,0));

-- name: RawPairExistingStacks :many
SELECT id,"primaryAssetId","ownerId" FROM public.stack
WHERE id=ANY(sqlc.arg(stack_ids)::uuid[]) OR "primaryAssetId"=ANY(sqlc.arg(asset_ids)::uuid[])
ORDER BY id FOR UPDATE;

-- name: CreateRawPairStack :one
INSERT INTO public.stack("ownerId","primaryAssetId") VALUES(sqlc.arg(owner_id),sqlc.arg(primary_id))
ON CONFLICT("primaryAssetId") DO NOTHING RETURNING id;

-- name: AssignRawPairUnstacked :execrows
UPDATE public.asset SET "stackId"=sqlc.arg(target_id),"updatedAt"=sqlc.arg(changed_at)::timestamptz
WHERE id=ANY(sqlc.arg(asset_ids)::uuid[]) AND "stackId" IS NULL;
