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
INSERT INTO public.asset_exif ("assetId",description,"dateTimeOriginal","timeZone",latitude,longitude,rating,"lockedProperties")
SELECT a.id,COALESCE(sqlc.narg(description)::text,''),sqlc.narg(original_date)::text::timestamptz,sqlc.narg(zone)::varchar,
sqlc.narg(latitude)::float8,sqlc.narg(longitude)::float8,sqlc.narg(rating)::int,sqlc.arg(properties)::varchar[]
FROM public.asset a WHERE a.id=sqlc.arg(id)::uuid AND a."ownerId"=sqlc.arg(user_id)::uuid
ON CONFLICT ("assetId") DO UPDATE SET
 description=COALESCE(sqlc.narg(description)::text,asset_exif.description),
 "dateTimeOriginal"=CASE WHEN sqlc.arg(set_date)::boolean THEN EXCLUDED."dateTimeOriginal" ELSE asset_exif."dateTimeOriginal" END,
 "timeZone"=COALESCE(sqlc.narg(zone)::varchar,asset_exif."timeZone"),
 latitude=COALESCE(sqlc.narg(latitude)::float8,asset_exif.latitude),longitude=COALESCE(sqlc.narg(longitude)::float8,asset_exif.longitude),
 rating=CASE WHEN sqlc.arg(set_rating)::boolean THEN EXCLUDED.rating ELSE asset_exif.rating END,
 "lockedProperties"=NULLIF(ARRAY(SELECT DISTINCT unnest(asset_exif."lockedProperties"||sqlc.arg(properties)::varchar[])),'{}'::varchar[]);

-- name: PatchAssetEditEXIF :exec
UPDATE public.asset_exif e SET
 description=COALESCE(sqlc.narg(description)::text,e.description),
 "dateTimeOriginal"=CASE WHEN sqlc.arg(set_date)::boolean THEN sqlc.narg(original_date)::text::timestamptz ELSE e."dateTimeOriginal" END,
 "timeZone"=COALESCE(sqlc.narg(zone)::varchar,e."timeZone"),
 latitude=COALESCE(sqlc.narg(latitude)::float8,e.latitude),longitude=COALESCE(sqlc.narg(longitude)::float8,e.longitude),
 rating=CASE WHEN sqlc.arg(set_rating)::boolean THEN sqlc.narg(rating)::int ELSE e.rating END,
 "lockedProperties"=NULLIF(ARRAY(SELECT DISTINCT unnest(e."lockedProperties"||sqlc.arg(properties)::varchar[])),'{}'::varchar[])
WHERE e."assetId"=ANY(sqlc.arg(ids)::uuid[]) AND EXISTS(SELECT 1 FROM public.asset a WHERE a.id=e."assetId" AND a."ownerId"=sqlc.arg(user_id)::uuid);

-- name: ShiftAssetEditEXIF :exec
UPDATE public.asset_exif e SET
 "dateTimeOriginal"=e."dateTimeOriginal"+(sqlc.arg(delta)::bigint::text||' minute')::interval,
 "timeZone"=COALESCE(sqlc.narg(zone)::varchar,e."timeZone"),
 "lockedProperties"=NULLIF(ARRAY(SELECT DISTINCT unnest(e."lockedProperties"||ARRAY['dateTimeOriginal','timeZone']::varchar[])),'{}'::varchar[])
WHERE e."assetId"=ANY(sqlc.arg(ids)::uuid[]) AND EXISTS(SELECT 1 FROM public.asset a WHERE a.id=e."assetId" AND a."ownerId"=sqlc.arg(user_id)::uuid);

-- name: RemoveMutableAssetAlbums :exec
DELETE FROM public.album_asset aa WHERE aa."assetId"=ANY(sqlc.arg(ids)::uuid[])
AND EXISTS(SELECT 1 FROM public.asset a WHERE a.id=aa."assetId" AND a."ownerId"=sqlc.arg(user_id)::uuid);
