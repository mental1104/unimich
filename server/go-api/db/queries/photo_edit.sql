-- name: PhotoEditProjects :many
-- 已保存版本的项目列表仅包含本人仍可见、未删除的源资产；使用源文件现名和最新版本创建时间。
SELECT v."assetId",a."originalFileName" AS asset_name,max(v."createdAt")::timestamptz AS updated_at
FROM public.fork_photo_edit_version v JOIN public.asset a ON a.id=v."assetId"
WHERE v."ownerId"=sqlc.arg(owner_id) AND a."ownerId"=sqlc.arg(owner_id)
AND a."deletedAt" IS NULL AND a.visibility IN ('timeline','archive')
GROUP BY v."assetId",a."originalFileName" ORDER BY updated_at DESC;

-- name: PhotoEditVersions :many
SELECT * FROM public.fork_photo_edit_version
WHERE "ownerId"=$1 AND "assetId"=$2 ORDER BY "createdAt",id;

-- name: PhotoEditVersion :one
SELECT * FROM public.fork_photo_edit_version WHERE "ownerId"=$1 AND "assetId"=$2 AND id=$3;

-- name: CreatePhotoEditVersion :one
-- 新UUID/身份/源资产由已鉴权应用提供；状态和创建时间继续使用原数据库默认值。
INSERT INTO public.fork_photo_edit_version(id,"ownerId","assetId","assetName","parentId",kind,editor,filename,extension,note)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING *;

-- name: SetPhotoEditVersionState :one
UPDATE public.fork_photo_edit_version SET state=$2 WHERE id=$1 RETURNING *;

-- name: CommitPhotoEditVersion :one
UPDATE public.fork_photo_edit_version SET "committedAt"=$2 WHERE id=$1 RETURNING *;

-- name: CreatePhotoEditMedia :exec
-- 工作台版本UUID固定为资产UUID；派生副本先hidden，不在本阶段加入叠放。
INSERT INTO public.asset(id,"ownerId",type,"originalPath","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm","originalFileName",visibility)
VALUES($1,$2,'IMAGE',$3,$4,$5,$4,$6,'sha1',$7,'hidden');

-- name: EnsurePhotoEditExif :exec
INSERT INTO public.asset_exif("assetId","fileSizeInByte")VALUES($1,$2)
ON CONFLICT("assetId")DO UPDATE SET "fileSizeInByte"=EXCLUDED."fileSizeInByte";

-- name: RollbackPhotoEditMedia :exec
-- 仅撤销本次固定ID/所有者/新随机路径的行，不能误删后来复用ID的其他资产。
DELETE FROM public.asset WHERE id=$1 AND "ownerId"=$2 AND "originalPath"=$3;

-- name: LockPhotoEditStackOwner :exec
SELECT pg_advisory_xact_lock(hashtextextended('raw-pair:'||sqlc.arg(owner_id)::text,0));

-- name: LockPhotoEditStackAssets :many
SELECT id,"stackId",visibility FROM public.asset WHERE "ownerId"=sqlc.arg(owner_id)
AND id=ANY(sqlc.arg(ids)::uuid[])AND type='IMAGE'AND"deletedAt"IS NULL ORDER BY id FOR UPDATE;

-- name: LockPhotoEditStack :one
SELECT id FROM public.stack WHERE id=$1 AND "ownerId"=$2 FOR UPDATE;

-- name: AssignPhotoEditStack :exec
UPDATE public.asset SET "stackId"=sqlc.arg(stack_id),visibility=sqlc.arg(visibility),"updatedAt"=sqlc.arg(updated_at) WHERE id=ANY(sqlc.arg(ids)::uuid[]);
