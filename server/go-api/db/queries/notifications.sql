-- 原访问检查包含软删除记录；应用检查整个批次后才写入。
-- name: OwnedNotificationIDs :many
SELECT id FROM public.notification WHERE "userId"=$1 AND id=ANY($2::uuid[]);

-- name: SearchNotifications :many
SELECT * FROM public.notification WHERE "userId"=sqlc.arg(user_id)::uuid AND "deletedAt" IS NULL
AND (sqlc.narg(id)::uuid IS NULL OR id=sqlc.narg(id)::uuid)
AND (sqlc.narg(level)::varchar IS NULL OR level=sqlc.narg(level)::varchar)
AND (sqlc.narg(kind)::varchar IS NULL OR type=sqlc.narg(kind)::varchar)
AND (NOT sqlc.arg(unread)::boolean OR "readAt" IS NULL) ORDER BY "createdAt" DESC;

-- 保留原 get 的 IS NOT NULL，不擅自修复外部可观察的行为。
-- name: GetNotification :one
SELECT * FROM public.notification WHERE id=$1 AND "deletedAt" IS NOT NULL;

-- name: InsertNotification :one
INSERT INTO public.notification ("userId",level,type,data,title,description) VALUES($1,$2,$3,$4,$5,$6) RETURNING *;

-- name: UpdateNotification :one
UPDATE public.notification SET "readAt"=$2 WHERE id=$1 AND "deletedAt" IS NULL RETURNING *;

-- 批量更新沿用原不排除软删除记录的语义。
-- name: UpdateNotifications :exec
UPDATE public.notification SET "readAt"=$2 WHERE id=ANY($1::uuid[]);

-- name: DeleteNotifications :exec
UPDATE public.notification SET "deletedAt"=$2 WHERE id=ANY($1::uuid[]);
