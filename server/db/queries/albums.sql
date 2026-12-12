-- name: AlbumRole :one
SELECT au.role::varchar FROM public.album_user au JOIN public.album a ON a.id=au."albumId" AND a."deletedAt" IS NULL
JOIN public."user" u ON u.id=au."userId" AND u."deletedAt" IS NULL WHERE au."albumId"=$1 AND au."userId"=$2;

-- name: GetAlbum :one
SELECT * FROM public.album WHERE id=$1 AND "deletedAt" IS NULL;

-- name: AlbumMembers :many
SELECT u.id,u.email,u.name,u."profileImagePath",u."avatarColor",u."profileChangedAt",COALESCE(to_json(u."profileChangedAt")#>>'{}','')::text AS profile_changed_text,au.role::varchar AS role
FROM public.album_user au JOIN public."user" u ON u.id=au."userId" WHERE au."albumId"=sqlc.arg(album_id)::uuid
ORDER BY au.role,(au."userId"=sqlc.arg(actor_id)::uuid) DESC,u.name ASC;

-- name: AlbumHasSharedLink :one
SELECT EXISTS(SELECT 1 FROM public.shared_link WHERE "albumId"=$1);

-- name: AlbumMetadata :one
SELECT count(a.id)::bigint AS count,((min(a."localDateTime" AT TIME ZONE 'UTC'))::date)::timestamptz AS start_date,
((max(a."localDateTime" AT TIME ZONE 'UTC'))::date)::timestamptz AS end_date,max(a."updatedAt")::timestamptz AS last_modified
FROM public.album_asset aa JOIN public.asset a ON a.id=aa."assetId"
WHERE aa."albumId"=$1 AND a."deletedAt" IS NULL AND a.visibility IN ('timeline','archive') GROUP BY aa."albumId";

-- name: ActiveAlbumUsers :many
SELECT id FROM public."user" WHERE id=ANY($1::uuid[]) AND "deletedAt" IS NULL;

-- name: AlbumDefaultOrder :one
SELECT COALESCE((SELECT value->'albums'->>'defaultAssetOrder' FROM public.user_metadata WHERE "userId"=$1 AND key='preferences'),'desc')::varchar;

-- name: AlbumContributors :many
SELECT a."ownerId",count(*)::bigint AS count FROM public.album_asset aa JOIN public.asset a ON a.id=aa."assetId"
WHERE aa."albumId"=$1 AND a."deletedAt" IS NULL GROUP BY a."ownerId" ORDER BY count DESC;

-- name: AlbumTags :many
SELECT t.* FROM public.album_tag at JOIN public.tag t ON t.id=at."tagId" WHERE at."albumId"=$1 ORDER BY t.value;

-- assetId 存在时严格沿用原行为：其他过滤都忽略。
-- name: ListAlbums :many
SELECT a.* FROM public.album a JOIN public.album_user au ON au."albumId"=a.id AND au."userId"=sqlc.arg(user_id)::uuid
WHERE a."deletedAt" IS NULL AND (
 (sqlc.narg(asset_id)::uuid IS NOT NULL AND EXISTS(SELECT 1 FROM public.album_asset aa WHERE aa."albumId"=a.id AND aa."assetId"=sqlc.narg(asset_id)::uuid)) OR
 (sqlc.narg(asset_id)::uuid IS NULL
 AND (sqlc.narg(id)::uuid IS NULL OR a.id=sqlc.narg(id)::uuid)
 AND (sqlc.narg(name)::varchar IS NULL OR a."albumName"=sqlc.narg(name)::varchar)
 AND (sqlc.narg(owned)::boolean IS NULL OR (au.role='owner')=sqlc.narg(owned)::boolean)
 AND (sqlc.narg(shared)::boolean IS NULL OR
  (EXISTS(SELECT 1 FROM public.album_user other WHERE other."albumId"=a.id AND other.role!='owner')
   OR EXISTS(SELECT 1 FROM public.shared_link sl WHERE sl."albumId"=a.id))=sqlc.narg(shared)::boolean)))
ORDER BY a."createdAt" DESC;

-- name: CreateAlbum :one
INSERT INTO public.album ("albumName",description,"order","albumThumbnailAssetId") VALUES ($1,$2,$3,$4) RETURNING id;

-- name: UpdateAlbum :exec
UPDATE public.album SET "albumName"=COALESCE(sqlc.narg(name)::varchar,"albumName"),
 description=CASE WHEN sqlc.arg(set_description)::boolean THEN sqlc.narg(description)::varchar ELSE description END,
 "customGroupName"=CASE WHEN sqlc.arg(set_group)::boolean THEN sqlc.narg(group_name)::varchar ELSE "customGroupName" END,
 "albumThumbnailAssetId"=COALESCE(sqlc.narg(thumbnail)::uuid,"albumThumbnailAssetId"),
 "isActivityEnabled"=COALESCE(sqlc.narg(activity)::boolean,"isActivityEnabled"),"order"=COALESCE(sqlc.narg(ordering)::varchar,"order") WHERE id=sqlc.arg(id)::uuid;

-- name: DeleteAlbum :exec
DELETE FROM public.album WHERE id=$1;

-- 分享权限明确不因 PIN 解锁而直接放开 locked；仍保留相册/伙伴及 Live Photo 关联访问。
-- name: ShareableAlbumAssets :many
WITH allowed AS (
 SELECT a.id,0 AS priority FROM public.asset a WHERE a."ownerId"=sqlc.arg(user_id)::uuid AND a.id=ANY(sqlc.arg(ids)::uuid[]) AND a.visibility!='locked'
 UNION ALL
 SELECT accessible.id,1 AS priority FROM public.album al JOIN public.album_asset aa ON aa."albumId"=al.id
 JOIN public.asset a ON a.id=aa."assetId" AND a."deletedAt" IS NULL
 JOIN public.album_user au ON au."albumId"=al.id JOIN public."user" u ON u.id=au."userId" AND u."deletedAt" IS NULL
 CROSS JOIN LATERAL (VALUES(a.id),(a."livePhotoVideoId")) accessible(id)
 WHERE al."deletedAt" IS NULL AND u.id=sqlc.arg(user_id)::uuid AND accessible.id=ANY(sqlc.arg(ids)::uuid[])
 UNION ALL
 SELECT a.id,2 AS priority FROM public.partner p JOIN public."user" shared_by ON shared_by.id=p."sharedById" AND shared_by."deletedAt" IS NULL
 JOIN public.asset a ON a."ownerId"=shared_by.id AND a."deletedAt" IS NULL
 WHERE p."sharedWithId"=sqlc.arg(user_id)::uuid AND a.id=ANY(sqlc.arg(ids)::uuid[]) AND a.visibility IN ('timeline','hidden')
) SELECT id FROM allowed GROUP BY id ORDER BY min(priority);

-- name: AlbumAssetIDs :many
SELECT "assetId" FROM public.album_asset WHERE "albumId"=sqlc.arg(album_id)::uuid AND "assetId"=ANY(sqlc.arg(ids)::uuid[]);

-- name: InsertAlbumAssets :exec
INSERT INTO public.album_asset ("albumId","assetId") SELECT sqlc.arg(album_id)::uuid,unnest(sqlc.arg(ids)::uuid[]) ON CONFLICT DO NOTHING;

-- name: TouchAlbumAssets :exec
UPDATE public.album SET "updatedAt"=now(),"albumThumbnailAssetId"=COALESCE("albumThumbnailAssetId",sqlc.arg(first_asset_id)::uuid) WHERE id=sqlc.arg(album_id)::uuid;

-- name: RemoveAlbumAssets :exec
DELETE FROM public.album_asset WHERE "albumId"=sqlc.arg(album_id)::uuid AND "assetId"=ANY(sqlc.arg(ids)::uuid[]);

-- name: OwnedAlbumTags :many
SELECT id FROM public.tag WHERE "userId"=sqlc.arg(user_id)::uuid AND id=ANY(sqlc.arg(ids)::uuid[]);

-- name: DeleteAlbumTags :exec
DELETE FROM public.album_tag WHERE "albumId"=$1;

-- name: InsertAlbumTags :exec
INSERT INTO public.album_tag ("albumId","tagId") SELECT $1::uuid,unnest($2::uuid[]) ON CONFLICT DO NOTHING;

-- name: AlbumMapMarkers :many
SELECT a.id,e.latitude,e.longitude,e.city,e.state,e.country FROM public.asset a JOIN public.asset_exif e ON e."assetId"=a.id
JOIN public.album_asset aa ON aa."assetId"=a.id
WHERE aa."albumId"=$1 AND a."deletedAt" IS NULL AND e.latitude IS NOT NULL AND e.longitude IS NOT NULL ORDER BY a."fileCreatedAt" DESC;

-- name: InsertAlbumMember :exec
INSERT INTO public.album_user ("albumId","userId",role) VALUES ($1,$2,$3);

-- name: UpdateAlbumMember :exec
UPDATE public.album_user SET role=$3 WHERE "albumId"=$1 AND "userId"=$2;

-- name: DeleteAlbumMember :exec
DELETE FROM public.album_user WHERE "albumId"=$1 AND "userId"=$2;

-- 不按用户执行全局清空；只有封面缺失或失效的相册才修复派生引用。
-- name: RepairAlbumThumbnails :exec
UPDATE public.album target SET "albumThumbnailAssetId"=(SELECT aa."assetId" FROM public.album_asset aa JOIN public.asset a ON a.id=aa."assetId"
WHERE aa."albumId"=target.id AND a."deletedAt" IS NULL ORDER BY a."fileCreatedAt" DESC LIMIT 1)
WHERE (target."albumThumbnailAssetId" IS NULL AND EXISTS(SELECT 1 FROM public.album_asset aa JOIN public.asset a ON a.id=aa."assetId" WHERE aa."albumId"=target.id AND a."deletedAt" IS NULL))
OR (target."albumThumbnailAssetId" IS NOT NULL AND NOT EXISTS(SELECT 1 FROM public.album_asset aa JOIN public.asset a ON a.id=aa."assetId" WHERE aa."albumId"=target.id AND aa."assetId"=target."albumThumbnailAssetId" AND a."deletedAt" IS NULL));

-- 列表只处理 ListAlbums 已鉴权的集合。成员和统计分开，避免多人相册重复计算资产。
-- name: ListAlbumMembers :many
SELECT au."albumId",u.id,u.email,u.name,u."profileImagePath",u."avatarColor",u."profileChangedAt",
COALESCE(to_json(u."profileChangedAt")#>>'{}','')::text AS profile_changed_text,au.role::varchar AS role,
EXISTS(SELECT 1 FROM public.shared_link sl WHERE sl."albumId"=au."albumId") AS has_shared_link
FROM public.album_user au JOIN public."user" u ON u.id=au."userId"
WHERE au."albumId"=ANY(sqlc.arg(ids)::uuid[])
ORDER BY au."albumId",au.role,(au."userId"=sqlc.arg(actor_id)::uuid) DESC,u.name ASC;

-- name: ListAlbumMetadata :many
SELECT aa."albumId",count(a.id)::bigint AS count,((min(a."localDateTime" AT TIME ZONE 'UTC'))::date)::timestamptz AS start_date,
((max(a."localDateTime" AT TIME ZONE 'UTC'))::date)::timestamptz AS end_date,max(a."updatedAt")::timestamptz AS last_modified
FROM public.album_asset aa JOIN public.asset a ON a.id=aa."assetId"
WHERE aa."albumId"=ANY(sqlc.arg(ids)::uuid[]) AND a."deletedAt" IS NULL AND a.visibility IN ('timeline','archive') GROUP BY aa."albumId";
