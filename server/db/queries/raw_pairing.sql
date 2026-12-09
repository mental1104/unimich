-- name: RawPairAnchor :one
SELECT a."originalFileName",a."originalPath",a."libraryId",a."isExternal",a.visibility,a."stackId",e.model,e."dateTimeOriginal"
FROM public.asset a LEFT JOIN public.asset_exif e ON e."assetId"=a.id
WHERE a.id=sqlc.arg(asset_id) AND a."ownerId"=sqlc.arg(owner_id) AND a.type='IMAGE' AND a."deletedAt" IS NULL
 AND NOT EXISTS(SELECT 1 FROM public.fork_photo_edit_version v WHERE v.id=a.id AND v.kind='upload');

-- name: LockRawPairOwner :exec
SELECT pg_advisory_xact_lock(hashtextextended('raw-pair:'||sqlc.arg(owner_id)::text,0));

-- name: RawPairCandidates :many
SELECT a.id,a."originalFileName",a."originalPath",a."stackId",e.model,e."dateTimeOriginal"
FROM public.asset a LEFT JOIN public.asset_exif e ON e."assetId"=a.id
WHERE a."ownerId"=sqlc.arg(owner_id) AND a."libraryId" IS NOT DISTINCT FROM sqlc.narg(library_id)::uuid
 AND a."isExternal"=sqlc.arg(is_external) AND a.type='IMAGE' AND a.visibility=sqlc.arg(visibility) AND a."deletedAt" IS NULL
 AND NOT EXISTS(SELECT 1 FROM public.fork_photo_edit_version v WHERE v.id=a.id AND v.kind='upload')
 AND (lower(a."originalPath")=ANY(sqlc.arg(candidate_paths)::text[])
 OR (sqlc.arg(match_camera)::boolean AND e.model=sqlc.narg(model)::varchar AND e."dateTimeOriginal"=sqlc.narg(captured_at)::timestamptz))
ORDER BY a.id FOR UPDATE OF a;

-- name: RawPairExistingStacks :many
SELECT id,"primaryAssetId","ownerId" FROM public.stack
WHERE id=ANY(sqlc.arg(stack_ids)::uuid[]) OR "primaryAssetId"=ANY(sqlc.arg(asset_ids)::uuid[])
ORDER BY id FOR UPDATE;

-- name: CreateRawPairStack :one
INSERT INTO public.stack("ownerId","primaryAssetId") VALUES(sqlc.arg(owner_id),sqlc.arg(primary_id))
ON CONFLICT("primaryAssetId") DO NOTHING RETURNING id;

-- name: RawPairConflictingStack :one
SELECT id,"ownerId" FROM public.stack WHERE "primaryAssetId"=sqlc.arg(primary_id) FOR UPDATE;

-- name: MoveRawPairStackMembers :exec
UPDATE public.asset SET "stackId"=sqlc.arg(target_id),"updatedAt"=sqlc.arg(changed_at)::timestamptz
WHERE "stackId"=ANY(sqlc.arg(source_ids)::uuid[]);

-- name: AssignRawPairUnstacked :exec
UPDATE public.asset SET "stackId"=sqlc.arg(target_id),"updatedAt"=sqlc.arg(changed_at)::timestamptz
WHERE id=ANY(sqlc.arg(asset_ids)::uuid[]) AND "stackId" IS NULL;
