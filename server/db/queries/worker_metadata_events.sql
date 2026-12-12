-- name: WorkerMetadataStackableImage :one
-- 与照片配对统计使用同一资格范围。视频由实况关联路径处理。
SELECT EXISTS(SELECT 1 FROM asset a WHERE a.id=sqlc.arg(id)::uuid AND a.type='IMAGE'
 AND a.visibility IN ('timeline','archive') AND a."deletedAt" IS NULL AND NOT a."isOffline"
 AND NOT EXISTS(SELECT 1 FROM fork_photo_edit_version v WHERE v.id=a.id AND v.kind='upload'))::boolean;

-- name: WorkerMetadataReferenceCandidate :one
-- 原iPhone事件只做准入；保留指定库/owner、原上传凭据、预览就绪和路径前缀，不读取原片。
SELECT a.id,a."updateId",(s."assetId" IS NOT NULL)::boolean AS has_embedding
FROM asset a JOIN library l ON l.id=a."libraryId" JOIN asset_job_status j ON j."assetId"=a.id
LEFT JOIN smart_search s ON s."assetId"=a.id
WHERE a.id=sqlc.arg(asset_id)::uuid AND a."libraryId"=sqlc.arg(library_id)::uuid AND a."ownerId"=l."ownerId"
AND l."deletedAt" IS NULL AND a."deletedAt" IS NULL AND a."isOffline" IS FALSE AND a."isExternal" IS TRUE
AND a."backupChecksum" IS NULL AND a."contentChecksum" IS NOT NULL AND j."metadataExtractedAt" IS NOT NULL AND a.thumbhash IS NOT NULL
AND EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f.type='preview' AND f."isEdited" IS FALSE)
AND (starts_with(a."originalPath",sqlc.arg(historical_prefix)::text)
 OR(starts_with(a."originalPath",sqlc.arg(upload_prefix)::text)
 AND EXISTS(SELECT 1 FROM fork_iphone_upload_origin o WHERE o."assetId"=a.id AND o."originalPath"=a."originalPath" AND o.checksum=a."contentChecksum")))
AND a."originalPath" ~* '[.](jpe?g|png|heic|heif)$';

-- name: WorkerMetadataNotificationAsset :one
-- 原getByIdsWithAllRelationsButStacks单条快照，无owner/stack/tasks；人物保留可见未删除脸的原顺序和重复。
SELECT sqlc.embed(a),COALESCE(to_jsonb(e),'null'::jsonb)::jsonb AS exif,
COALESCE((SELECT jsonb_agg(to_jsonb(t)) FROM tag t JOIN tag_asset ta ON ta."tagId"=t.id WHERE ta."assetId"=a.id),'[]'::jsonb)::jsonb AS tags,
COALESCE((SELECT jsonb_agg((SELECT to_jsonb(p) FROM person p WHERE p."personGroupId"=f."personGroupId" AND p."ownerId"=sqlc.arg(viewer_id)::uuid))
 FROM asset_face f WHERE f."assetId"=a.id AND f."deletedAt" IS NULL AND f."isVisible" IS TRUE),'[]'::jsonb)::jsonb AS people
FROM asset a LEFT JOIN asset_exif e ON e."assetId"=a.id WHERE a.id=sqlc.arg(asset_id)::uuid;
