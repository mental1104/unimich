-- 按原创建时间升序；查询排除已删除用户/资产，album-only 与未指定 assetId 区分。
-- name: SearchActivities :many
SELECT sqlc.embed(a), sqlc.embed(u), (to_jsonb(u)->>'profileChangedAt')::text AS profile_changed_text
FROM public.activity a JOIN public."user" u ON u.id=a."userId" AND u."deletedAt" IS NULL
LEFT JOIN public.asset media ON media.id=a."assetId"
WHERE a."albumId"=sqlc.arg(album_id)::uuid AND media."deletedAt" IS NULL
AND (sqlc.narg(user_id)::uuid IS NULL OR a."userId"=sqlc.narg(user_id)::uuid)
AND (NOT sqlc.arg(album_only)::boolean OR a."assetId" IS NULL)
AND (sqlc.narg(asset_id)::uuid IS NULL OR a."assetId"=sqlc.narg(asset_id)::uuid)
AND (sqlc.narg(liked)::boolean IS NULL OR a."isLiked"=sqlc.narg(liked)::boolean)
ORDER BY a."createdAt" ASC;

-- 创建权限允许 viewer；须启用活动且成员账号和相册仍有效。
-- name: CanCreateActivity :one
SELECT EXISTS(SELECT 1 FROM public.album a JOIN public.album_user au ON au."albumId"=a.id
JOIN public."user" u ON u.id=au."userId" AND u."deletedAt" IS NULL
WHERE a.id=sqlc.arg(album_id)::uuid AND au."userId"=sqlc.arg(user_id)::uuid
AND a."deletedAt" IS NULL AND a."isActivityEnabled"=true)::boolean;

-- 作者即使离开相册仍可删除自己的活动；相册 owner 可删除他人的活动。
-- name: CanDeleteActivity :one
SELECT EXISTS(SELECT 1 FROM public.activity a WHERE a.id=sqlc.arg(id)::uuid AND
(a."userId"=sqlc.arg(user_id)::uuid OR EXISTS(SELECT 1 FROM public.album al JOIN public.album_user au ON au."albumId"=al.id
WHERE al.id=a."albumId" AND al."deletedAt" IS NULL AND au."userId"=sqlc.arg(user_id)::uuid AND au.role='owner')))::boolean;

-- 原先先查后写的点赞去重，不改为隐藏并发约束失败的 upsert。
-- name: InsertActivity :one
INSERT INTO public.activity ("albumId","userId","assetId",comment,"isLiked")
VALUES(sqlc.arg(album_id),sqlc.arg(user_id),sqlc.narg(asset_id),sqlc.narg(comment),sqlc.arg(liked)) RETURNING id;

-- 创建后的完整用户投影与 mapUser 一致，不经 search 的资产删除过滤。
-- name: ActivityByID :one
SELECT sqlc.embed(a),sqlc.embed(u), (to_jsonb(u)->>'profileChangedAt')::text AS profile_changed_text FROM public.activity a JOIN public."user" u ON u.id=a."userId" WHERE a.id=$1;

-- name: DeleteActivity :exec
DELETE FROM public.activity WHERE id=$1;

-- 统计排除 locked 资产，但 search 保留原差异，不人为统一过滤规则。
-- name: ActivityStatistics :one
SELECT count(*) FILTER(WHERE NOT a."isLiked")::bigint AS comments,count(*) FILTER(WHERE a."isLiked")::bigint AS likes
FROM public.activity a JOIN public."user" u ON u.id=a."userId" AND u."deletedAt" IS NULL
LEFT JOIN public.asset media ON media.id=a."assetId"
WHERE a."albumId"=sqlc.arg(album_id)::uuid
AND (sqlc.narg(asset_id)::uuid IS NULL OR a."assetId"=sqlc.narg(asset_id)::uuid)
AND ((media."deletedAt" IS NULL AND media.visibility!='locked') OR media.id IS NULL);
