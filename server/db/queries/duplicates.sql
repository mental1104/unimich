-- 原计数不按 visibility/EXIF 过滤；修复原最终 UPDATE 缺失 owner 限定，防止相同 UUID 波及其他账号。
-- name: CleanupOwnedDuplicateSingletons :exec
WITH singletons AS(SELECT "duplicateId" FROM public.asset WHERE "ownerId"=$1 AND "duplicateId" IS NOT NULL AND "deletedAt" IS NULL AND "stackId" IS NULL GROUP BY "duplicateId" HAVING count(id)=1)
UPDATE public.asset AS target SET "duplicateId"=NULL WHERE target."ownerId"=$1 AND target."duplicateId" IN(SELECT "duplicateId" FROM singletons);

-- name: DuplicateGroupIDs :many
SELECT a."duplicateId" FROM public.asset a JOIN public.asset_exif e ON e."assetId"=a.id
WHERE a."ownerId"=$1 AND a."duplicateId" IS NOT NULL AND a."deletedAt" IS NULL AND a."stackId" IS NULL AND a.visibility IN('archive','timeline')
GROUP BY a."duplicateId" HAVING count(*)>1;

-- name: DuplicateMembers :many
SELECT sqlc.embed(a),COALESCE(to_json(a."createdAt")#>>'{}','')::text AS created_text,COALESCE(to_json(a."updatedAt")#>>'{}','')::text AS updated_text,
COALESCE(to_json(a."fileCreatedAt")#>>'{}','')::text AS file_created_text,COALESCE(to_json(a."fileModifiedAt")#>>'{}','')::text AS file_modified_text,
COALESCE(to_json(a."localDateTime")#>>'{}','')::text AS local_text
FROM public.asset a JOIN public.asset_exif e ON e."assetId"=a.id
WHERE a."ownerId"=$1 AND a."duplicateId"=$2 AND a."deletedAt" IS NULL AND a."stackId" IS NULL AND a.visibility IN('archive','timeline') ORDER BY a."localDateTime" ASC;

-- name: OwnedDuplicateIDs :many
SELECT DISTINCT "duplicateId" FROM public.asset WHERE "ownerId"=$1 AND "duplicateId"=ANY($2::uuid[]) AND "deletedAt" IS NULL;

-- name: DismissDuplicateGroups :exec
UPDATE public.asset SET "duplicateId"=NULL WHERE "ownerId"=$1 AND "duplicateId"=ANY($2::uuid[]);

-- 原重复合并仅插入关系，不调用普通相簿修改流程的封面和 updatedAt 修复。
-- name: MergeDuplicateAlbums :exec
INSERT INTO public.album_asset ("albumId","assetId")
SELECT DISTINCT a.id,sqlc.arg(keeper)::uuid FROM public.album a
JOIN public.album_user u ON u."albumId"=a.id
JOIN public.album_asset aa ON aa."albumId"=a.id
WHERE u."userId"=sqlc.arg(user_id)::uuid AND u.role IN('owner','editor') AND a."deletedAt" IS NULL
AND aa."assetId"=ANY(sqlc.arg(members)::uuid[]) ON CONFLICT DO NOTHING;

-- name: ClearDuplicateTags :exec
DELETE FROM public.tag_asset WHERE "assetId"=$1;

-- name: AddDuplicateTags :exec
INSERT INTO public.tag_asset ("assetId","tagId") SELECT sqlc.arg(keeper)::uuid,unnest(sqlc.arg(tags)::uuid[]) ON CONFLICT DO NOTHING;

-- name: WriteDuplicateEXIFTags :exec
UPDATE public.asset_exif SET tags=sqlc.arg(values)::varchar[],
"lockedProperties"=NULLIF(ARRAY(SELECT DISTINCT unnest("lockedProperties"||ARRAY['tags']::varchar[])),'{}'::varchar[]) WHERE "assetId"=sqlc.arg(keeper)::uuid;

-- name: TrashDuplicateAssets :exec
UPDATE public.asset SET "deletedAt"=now(),status=sqlc.arg(status)::public.assets_status_enum,"duplicateId"=NULL
WHERE "ownerId"=sqlc.arg(user_id)::uuid AND id=ANY(sqlc.arg(ids)::uuid[]);
