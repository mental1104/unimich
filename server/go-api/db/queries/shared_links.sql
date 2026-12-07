-- name: SharedLinkOwner :one
SELECT s.* FROM shared_link s LEFT JOIN album a ON a.id=s."albumId" AND a."deletedAt" IS NULL
WHERE s."userId"=sqlc.arg(user_id) AND s.id=sqlc.arg(id) AND (s.type='INDIVIDUAL' OR a.id IS NOT NULL);

-- name: SharedLinkIDs :many
SELECT s.id FROM shared_link s LEFT JOIN album a ON a.id=s."albumId" AND a."deletedAt" IS NULL
WHERE s."userId"=sqlc.arg(user_id) AND (s.type='INDIVIDUAL' OR a.id IS NOT NULL)
AND (NOT sqlc.arg(by_id)::boolean OR s.id=sqlc.narg(id)::uuid)
AND (NOT sqlc.arg(by_album)::boolean OR s."albumId"=sqlc.narg(album_id)::uuid) ORDER BY s."createdAt" DESC;

-- mutation 原查询包含回收站成员但仍 inner join EXIF，且不加载 EXIF 到响应；detail 排除回收站并按时间排序。
-- name: SharedAssets :many
SELECT sqlc.embed(a),COALESCE(to_json(a."createdAt")#>>'{}','')::text AS created_text,COALESCE(to_json(a."updatedAt")#>>'{}','')::text AS updated_text,
COALESCE(to_json(a."fileCreatedAt")#>>'{}','')::text AS file_created_text,COALESCE(to_json(a."fileModifiedAt")#>>'{}','')::text AS file_modified_text,
COALESCE(to_json(a."localDateTime")#>>'{}','')::text AS local_text
FROM shared_link_asset sa JOIN asset a ON a.id=sa."assetId"
WHERE sa."sharedLinkId"=sqlc.arg(id)
AND (sqlc.arg(mutation)::boolean OR a."deletedAt" IS NULL)
AND (sqlc.arg(list)::boolean OR EXISTS(SELECT 1 FROM asset_exif e WHERE e."assetId"=a.id))
ORDER BY CASE WHEN NOT sqlc.arg(mutation)::boolean THEN a."fileCreatedAt" END ASC;

-- name: CreateSharedLink :one
INSERT INTO shared_link ("userId",key,type,"albumId",description,password,slug,"expiresAt","allowUpload","allowDownload","showExif")
VALUES (sqlc.arg(user_id),sqlc.arg(key),sqlc.arg(type),sqlc.narg(album_id),sqlc.narg(description),sqlc.narg(password),sqlc.narg(slug),sqlc.narg(expires_at),sqlc.arg(allow_upload),sqlc.arg(allow_download),sqlc.arg(show_metadata)) RETURNING id;

-- name: PatchSharedLink :exec
UPDATE shared_link SET description=CASE WHEN sqlc.arg(set_description)::boolean THEN sqlc.narg(description)::varchar ELSE description END,
password=CASE WHEN sqlc.arg(set_password)::boolean THEN sqlc.narg(password)::varchar ELSE password END,
"expiresAt"=CASE WHEN sqlc.arg(set_expires)::boolean THEN sqlc.narg(expires_at)::timestamptz ELSE "expiresAt" END,
slug=sqlc.narg(slug)::varchar,"allowUpload"=COALESCE(sqlc.narg(allow_upload)::boolean,"allowUpload"),
"allowDownload"=COALESCE(sqlc.narg(allow_download)::boolean,"allowDownload"),"showExif"=COALESCE(sqlc.narg(show_metadata)::boolean,"showExif") WHERE id=sqlc.arg(id);

-- name: InsertSharedAssets :exec
INSERT INTO shared_link_asset ("sharedLinkId","assetId") SELECT sqlc.arg(id)::uuid,unnest(sqlc.arg(asset_ids)::uuid[]);

-- name: DeleteSharedLink :exec
DELETE FROM shared_link WHERE id=$1;

-- name: DeleteSharedAssets :many
DELETE FROM shared_link_asset WHERE "sharedLinkId"=sqlc.arg(id) AND "assetId"=ANY(sqlc.arg(asset_ids)::uuid[]) RETURNING "assetId";

-- 原认证按用户存在而非 deletedAt 过滤，链接有效期另由应用判断；不能用 session 的 owner 访问代替分享身份。
-- name: SharedIdentityLink :one
SELECT s.* FROM shared_link s LEFT JOIN album a ON a.id=s."albumId"
WHERE a."deletedAt" IS NULL AND (s.type='INDIVIDUAL' OR a.id IS NOT NULL)
AND CASE WHEN sqlc.arg(by_slug)::boolean THEN s.slug=sqlc.narg(slug)::varchar ELSE s.key=sqlc.arg(key)::bytea END;

-- name: SharedOwner :one
SELECT * FROM public."user" WHERE id=$1;

-- 每个请求 UUID 与实际关联或 motion 引用精确匹配；分享范围不按 owner 全库放行。
-- name: SharedAssetAccess :many
SELECT DISTINCT target.id::uuid AS id FROM unnest(sqlc.arg(ids)::uuid[]) target(id)
JOIN asset a ON (a.id=target.id OR a."livePhotoVideoId"=target.id) AND a."deletedAt" IS NULL
JOIN shared_link s ON s.id=sqlc.arg(link_id)
WHERE EXISTS(SELECT 1 FROM shared_link_asset sa WHERE sa."sharedLinkId"=s.id AND sa."assetId"=a.id)
OR EXISTS(SELECT 1 FROM album al JOIN album_asset aa ON aa."albumId"=al.id WHERE al.id=s."albumId" AND al."deletedAt" IS NULL AND aa."assetId"=a.id);

-- name: SharedAlbumDates :one
SELECT COALESCE(to_json("createdAt")#>>'{}','')::text AS created_text,COALESCE(to_json("updatedAt")#>>'{}','')::text AS updated_text FROM album WHERE id=$1;

-- name: SharedOwnerProfile :one
SELECT COALESCE(to_json("profileChangedAt")#>>'{}','')::text FROM public."user" WHERE id=$1;

-- name: SharedAlbumAccess :one
SELECT "albumId" FROM shared_link WHERE id=sqlc.arg(link_id) AND "albumId"=sqlc.arg(album_id)::uuid;
