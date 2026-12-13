-- 本人原片按主键判定，锁定资产仍需有效的 PIN 解锁状态。
-- name: MediaReadableOwner :one
SELECT EXISTS(SELECT 1 FROM public.asset WHERE id=$1 AND "ownerId"=$2 AND (visibility!='locked' OR sqlc.arg(elevated)::boolean));

-- name: AssetDetail :one
SELECT * FROM public.asset WHERE id=$1;

-- 单张详情才读取白平衡。保留批量检索、同步和内部读取原有投影。
-- name: PhotoDetailWithBalance :one
SELECT sqlc.embed(a),w.value AS white_balance
FROM public.asset a
LEFT JOIN public.asset_metadata w ON w."assetId"=a.id AND w.key='fork.white-balance' AND a.type='IMAGE'
WHERE a.id=$1;

-- name: AssetOwner :one
SELECT id,email,name,"profileImagePath","avatarColor","profileChangedAt",COALESCE(to_json("profileChangedAt")#>>'{}','')::text AS profile_changed_text FROM public."user" WHERE id=$1;

-- name: AssetEXIF :one
SELECT e.*,COALESCE(to_json(e."dateTimeOriginal") #>> '{}','')::text AS original_datetime_text,
COALESCE(to_json(e."modifyDate") #>> '{}','')::text AS modified_datetime_text
FROM public.asset_exif e WHERE e."assetId"=$1;

-- name: AssetTags :many
SELECT t.* FROM public.tag t JOIN public.tag_asset ta ON ta."tagId"=t.id WHERE ta."assetId"=$1;

-- name: AssetPeople :many
SELECT p.* FROM public.asset_face f JOIN public.person p ON p."personGroupId"=f."personGroupId" AND p."ownerId"=$2
WHERE f."assetId"=$1 AND f."deletedAt" IS NULL AND f."isVisible"=true;

-- name: AssetStack :one
SELECT s.id,s."primaryAssetId",(count(a.id)+1)::bigint AS count FROM public.asset current
JOIN public.stack s ON s.id=current."stackId" JOIN public.asset a ON a."stackId"=s.id
AND a.id!=s."primaryAssetId" AND a."deletedAt" IS NULL AND a.visibility='timeline' WHERE current.id=$1 GROUP BY s.id,s."primaryAssetId";

-- name: AssetTasks :many
SELECT * FROM public.fork_asset_task_status WHERE "assetId"=$1 AND "taskName" NOT LIKE 'facial-recognition:%' ORDER BY "taskName";

-- name: AssetOriginal :one
SELECT a."originalFileName",a.type,
COALESCE((SELECT path FROM public.fork_iphone_source_snapshot WHERE "sourceId"=COALESCE(a."backupSourceId",a.id) AND checksum=a."contentChecksum"),a."originalPath")::varchar AS original_path,
f.path,a."backupMetadata",
(a."backupMetadata" IS NOT NULL)::boolean AS restore_required
FROM public.asset a LEFT JOIN public.asset_file f ON f."assetId"=a.id AND f.type='fullsize' AND f."isEdited"=true AND sqlc.arg(edited)::boolean WHERE a.id=sqlc.arg(id)::uuid AND (a."backupChecksum" IS NULL OR a."isOffline"=false);

-- name: AssetThumbnail :one
SELECT a."originalPath",a."originalFileName",a.type,f.path FROM public.asset a
LEFT JOIN public.asset_file f ON f."assetId"=a.id AND f.type=sqlc.arg(kind)::varchar
WHERE a.id=sqlc.arg(id)::uuid ORDER BY CASE WHEN sqlc.arg(edited)::boolean THEN f."isEdited" END DESC,CASE WHEN NOT sqlc.arg(edited)::boolean THEN f."isEdited" END ASC LIMIT 1;

-- name: AssetVideo :one
SELECT a."originalPath",a."originalFileName",a.type,f.path FROM public.asset a LEFT JOIN public.asset_file f ON f."assetId"=a.id AND f.type='encoded_video' WHERE a.id=$1 AND a.type='VIDEO' ORDER BY f."isEdited" ASC LIMIT 1;
