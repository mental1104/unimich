-- name: UnifiedAssetDetails :many
SELECT * FROM public.asset WHERE id=ANY($1::uuid[]);

-- name: UnifiedAssetEXIF :many
SELECT e.*,COALESCE(to_json(e."dateTimeOriginal") #>> '{}','')::text AS original_datetime_text,
COALESCE(to_json(e."modifyDate") #>> '{}','')::text AS modified_datetime_text
FROM public.asset_exif e WHERE e."assetId"=ANY($1::uuid[]);

-- name: UnifiedAssetStacks :many
SELECT s.id,s."primaryAssetId",(SELECT count(*) FROM public.asset a WHERE a."stackId"=s.id AND a."deletedAt" IS NULL)::bigint AS count
FROM public.stack s WHERE s.id=ANY($1::uuid[]);
