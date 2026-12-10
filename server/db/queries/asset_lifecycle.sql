-- name: MutableAssetIDs :many
SELECT id FROM public.asset WHERE "ownerId"=sqlc.arg(user_id)::uuid AND id=ANY(sqlc.arg(ids)::uuid[]) AND (sqlc.arg(elevated)::boolean OR visibility!='locked');

-- name: TrashAssets :exec
UPDATE public.asset SET "deletedAt"=now(),status=sqlc.arg(status)::public.assets_status_enum WHERE "ownerId"=sqlc.arg(user_id)::uuid AND id=ANY(sqlc.arg(ids)::uuid[]);

-- name: RestoreAssets :execrows
-- 历史外部库离线记录可能只有 deletedAt；与公开 isTrashed 投影一致，但不恢复待永久删除的 deleted。
UPDATE public.asset SET "deletedAt"=NULL,status='active' WHERE "ownerId"=sqlc.arg(user_id)::uuid AND id=ANY(sqlc.arg(ids)::uuid[])
AND (status='trashed' OR (status='active' AND "deletedAt" IS NOT NULL));

-- name: RestoreTrash :execrows
UPDATE public.asset SET "deletedAt"=NULL,status='active' WHERE "ownerId"=$1
AND (status='trashed' OR (status='active' AND "deletedAt" IS NOT NULL));

-- name: EmptyAssetTrash :execrows
-- 仅显式清空时纳入本人已显示在回收站的历史记录；不改变 isOffline 或对其他用户作全局归一化。
UPDATE public.asset SET status='deleted' WHERE "ownerId"=$1
AND (status='trashed' OR (status='active' AND "deletedAt" IS NOT NULL));
