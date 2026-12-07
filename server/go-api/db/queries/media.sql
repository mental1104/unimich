-- name: UploadDuplicate :one
SELECT a.id FROM public.asset a WHERE a."ownerId"=sqlc.arg(owner_id)::uuid AND
((a.checksum=sqlc.arg(checksum)::bytea AND a."libraryId" IS NULL)OR
(a."libraryId"=sqlc.narg(backup_library)::uuid AND coalesce(a."backupChecksum",a."contentChecksum")=sqlc.arg(checksum)::bytea AND NOT a."isOffline" AND a."deletedAt" IS NULL AND EXISTS(SELECT 1 FROM library l WHERE l.id=a."libraryId"AND l."deletedAt"IS NULL)))
ORDER BY(a."libraryId"IS NOT NULL)ASC,(a."clientChecksum"IS NOT NULL)DESC LIMIT 1;

-- name: AttachUploadSharedAsset :exec
-- 上传接收后判重也追加分享；重复关联保留原ON CONFLICT DO NOTHING语义。
INSERT INTO public.shared_link_asset("sharedLinkId","assetId")VALUES($1,$2)ON CONFLICT DO NOTHING;

-- name: CreateMedia :one
INSERT INTO public.asset ("ownerId",type,"originalPath","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm","originalFileName","isFavorite",visibility,duration,"livePhotoVideoId","libraryId","isExternal","contentChecksum")
VALUES ($1,$2,$3,$4,$5,$4,$6,(CASE WHEN sqlc.narg(library_id)::uuid IS NULL THEN 'sha1' ELSE 'sha1-path' END)::public.asset_checksum_algorithm_enum,$7,$8,$9,$10,sqlc.narg(motion_id)::uuid,sqlc.narg(library_id)::uuid,sqlc.narg(library_id)::uuid IS NOT NULL,sqlc.narg(content_checksum)::bytea) RETURNING id;

-- name: CreateMediaExif :exec
INSERT INTO public.asset_exif ("assetId","fileSizeInByte") VALUES ($1,$2);

-- name: CreateMediaSidecar :exec
INSERT INTO public.asset_file ("assetId",path,type) VALUES ($1,$2,'sidecar');

-- name: CreateMediaMetadata :exec
INSERT INTO public.asset_metadata ("assetId",key,value) VALUES ($1,$2,$3) ON CONFLICT ("assetId",key) DO UPDATE SET value=EXCLUDED.value;

-- name: CreateMediaTask :exec
INSERT INTO public.fork_asset_task_status ("assetId","taskName",status,"queuedAt") VALUES ($1,'metadata-extraction','queued',now());

-- name: AddMediaUsage :exec
UPDATE public."user" SET "quotaUsageInBytes"="quotaUsageInBytes"+$2 WHERE id=$1;

-- name: FailMediaDispatch :exec
UPDATE public.fork_asset_task_status SET status='failed',"failedAt"=now(),"errorMessage"='metadata queue dispatch failed',"updatedAt"=now() WHERE "assetId"=$1 AND "taskName"='metadata-extraction' AND status='queued';
