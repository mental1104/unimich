-- name: DownloadAssets :many
SELECT a.id,a."livePhotoVideoId",COALESCE(e."fileSizeInByte",0)::bigint AS size,a."originalPath"
FROM public.asset a JOIN public.asset_exif e ON e."assetId"=a.id
WHERE a."deletedAt" IS NULL AND (
(sqlc.narg(ids)::uuid[] IS NOT NULL AND a.id=ANY(sqlc.narg(ids)::uuid[])) OR
(sqlc.narg(ids)::uuid[] IS NULL AND sqlc.narg(album_id)::uuid IS NOT NULL AND EXISTS(SELECT 1 FROM public.album_asset aa WHERE aa."albumId"=sqlc.narg(album_id)::uuid AND aa."assetId"=a.id)) OR
(sqlc.narg(ids)::uuid[] IS NULL AND sqlc.narg(album_id)::uuid IS NULL AND a."ownerId"=sqlc.narg(user_id)::uuid AND a.visibility!='hidden'));

-- name: DownloadMotion :many
SELECT a.id,a."livePhotoVideoId",COALESCE(e."fileSizeInByte",0)::bigint AS size,a."originalPath"
FROM public.asset a JOIN public.asset_exif e ON e."assetId"=a.id WHERE a."deletedAt" IS NULL AND a.id=ANY($1::uuid[]);

-- name: IncludeEmbeddedVideos :one
SELECT COALESCE((SELECT (value->'download'->>'includeEmbeddedVideos')::boolean FROM public.user_metadata WHERE "userId"=$1 AND key='preferences'),false)::boolean;
