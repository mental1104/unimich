-- name: AssetMutationState :one
SELECT id,"ownerId",type,visibility,"originalPath","livePhotoVideoId" FROM public.asset WHERE id=$1;

-- name: PatchAssetFields :execrows
UPDATE public.asset SET
"isFavorite"=COALESCE(sqlc.narg(favorite)::boolean,"isFavorite"),
visibility=COALESCE(sqlc.narg(visibility)::public.asset_visibility_enum,visibility),
"livePhotoVideoId"=CASE WHEN sqlc.arg(set_motion)::boolean THEN sqlc.narg(motion_id)::uuid ELSE "livePhotoVideoId" END,
"duplicateId"=CASE WHEN sqlc.arg(set_duplicate)::boolean THEN sqlc.narg(duplicate_id)::text::uuid ELSE "duplicateId" END
WHERE "ownerId"=sqlc.arg(user_id)::uuid AND id=ANY(sqlc.arg(ids)::uuid[]);

-- name: UpsertAssetEditEXIF :exec
INSERT INTO public.asset_exif ("assetId",description,latitude,longitude,rating,"lockedProperties")
SELECT a.id,COALESCE(sqlc.narg(description)::text,''),
sqlc.narg(latitude)::float8,sqlc.narg(longitude)::float8,sqlc.narg(rating)::int,sqlc.arg(properties)::varchar[]
FROM public.asset a WHERE a.id=sqlc.arg(id)::uuid AND a."ownerId"=sqlc.arg(user_id)::uuid
ON CONFLICT ("assetId") DO UPDATE SET
 description=COALESCE(sqlc.narg(description)::text,asset_exif.description),
 latitude=COALESCE(sqlc.narg(latitude)::float8,asset_exif.latitude),longitude=COALESCE(sqlc.narg(longitude)::float8,asset_exif.longitude),
 rating=CASE WHEN sqlc.arg(set_rating)::boolean THEN EXCLUDED.rating ELSE asset_exif.rating END,
 "lockedProperties"=NULLIF(ARRAY(SELECT DISTINCT unnest(asset_exif."lockedProperties"||sqlc.arg(properties)::varchar[])),'{}'::varchar[]);

-- name: PatchAssetEditEXIF :exec
UPDATE public.asset_exif e SET
 description=COALESCE(sqlc.narg(description)::text,e.description),
 latitude=COALESCE(sqlc.narg(latitude)::float8,e.latitude),longitude=COALESCE(sqlc.narg(longitude)::float8,e.longitude),
 rating=CASE WHEN sqlc.arg(set_rating)::boolean THEN sqlc.narg(rating)::int ELSE e.rating END,
 "lockedProperties"=NULLIF(ARRAY(SELECT DISTINCT unnest(e."lockedProperties"||sqlc.arg(properties)::varchar[])),'{}'::varchar[])
WHERE e."assetId"=ANY(sqlc.arg(ids)::uuid[]) AND EXISTS(SELECT 1 FROM public.asset a WHERE a.id=e."assetId" AND a."ownerId"=sqlc.arg(user_id)::uuid);

-- 在读取旧日期之前按主键排序加锁，等待并发编辑后下一条语句能看到其提交值。
-- name: LockAssetCapture :many
SELECT id FROM public.asset
WHERE "ownerId"=sqlc.arg(user_id)::uuid AND id=ANY(sqlc.arg(ids)::uuid[])
ORDER BY id FOR UPDATE;

-- name: AssetCaptureEdits :many
SELECT a.id, a."fileCreatedAt", a."localDateTime", e."timeZone",
 (coalesce(sqlc.narg(original_date)::text::timestamptz,
   CASE WHEN isfinite(e."dateTimeOriginal") THEN e."dateTimeOriginal" ELSE a."fileCreatedAt" END)
   + (sqlc.arg(delta)::bigint::text||' minute')::interval)::timestamptz AS instant
FROM public.asset a LEFT JOIN public.asset_exif e ON e."assetId"=a.id
WHERE a."ownerId"=sqlc.arg(user_id)::uuid AND a.id=ANY(sqlc.arg(ids)::uuid[]);

-- 两张表使用同一组时刻，已有位置和其它手动编辑锁原样保留。
-- name: SaveAssetCapture :execrows
WITH input AS (
 SELECT unnest(sqlc.arg(ids)::uuid[]) AS id, unnest(sqlc.arg(instants)::timestamptz[]) AS instant,
        unnest(sqlc.arg(zones)::varchar[]) AS zone, unnest(sqlc.arg(walls)::timestamptz[]) AS wall
), saved AS (
 INSERT INTO public.asset_exif ("assetId","dateTimeOriginal","timeZone","lockedProperties")
 SELECT a.id, i.instant, i.zone, ARRAY['dateTimeOriginal','timeZone']::varchar[]
 FROM public.asset a JOIN input i ON a.id=i.id WHERE a."ownerId"=sqlc.arg(user_id)::uuid
 ON CONFLICT ("assetId") DO UPDATE SET
  "dateTimeOriginal"=excluded."dateTimeOriginal", "timeZone"=excluded."timeZone",
  "lockedProperties"=ARRAY(SELECT DISTINCT unnest(asset_exif."lockedProperties"||excluded."lockedProperties"))
 RETURNING "assetId"
)
UPDATE public.asset a SET "fileCreatedAt"=i.instant,"localDateTime"=i.wall
FROM input i JOIN saved s ON s."assetId"=i.id WHERE a.id=i.id AND a."ownerId"=sqlc.arg(user_id)::uuid;

-- name: RemoveMutableAssetAlbums :exec
DELETE FROM public.album_asset aa WHERE aa."assetId"=ANY(sqlc.arg(ids)::uuid[])
AND EXISTS(SELECT 1 FROM public.asset a WHERE a.id=aa."assetId" AND a."ownerId"=sqlc.arg(user_id)::uuid);
