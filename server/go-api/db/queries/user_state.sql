-- name: CreateChildSession :one
INSERT INTO public.session (token,"userId","parentId","deviceOS","deviceType","expiresAt")
VALUES ($1,$2,$3,$4,$5,$6) RETURNING *;

-- name: SessionsByUser :many
SELECT s.* FROM public.session s INNER JOIN public."user" u ON u.id=s."userId" AND u."deletedAt" IS NULL
WHERE s."userId"=$1 AND (s."expiresAt" IS NULL OR s."expiresAt">now())
ORDER BY s."updatedAt" DESC,s."createdAt" DESC;

-- name: OwnedSession :one
SELECT * FROM public.session WHERE "userId"=$1 AND id=$2;

-- name: SetSessionSyncReset :one
UPDATE public.session SET "isPendingSyncReset"=$3 WHERE "userId"=$1 AND id=$2 RETURNING *;

-- name: DeleteOwnedSession :execrows
DELETE FROM public.session WHERE "userId"=$1 AND id=$2;

-- name: SetSessionPINExpiry :execrows
UPDATE public.session SET "pinExpiresAt"=$3 WHERE "userId"=$1 AND id=$2;

-- name: SetUserPIN :exec
UPDATE public."user" SET "pinCode"=$2 WHERE id=$1;

-- name: LockUserSessions :exec
UPDATE public.session SET "pinExpiresAt"=NULL WHERE "userId"=$1;

-- name: UserIncludingDeleted :one
SELECT * FROM public."user" WHERE id=$1;

-- name: TrashUser :one
UPDATE public."user" SET "deletedAt"=now(),status=$2 WHERE id=$1 AND "deletedAt" IS NULL RETURNING *;

-- name: RestoreUser :one
UPDATE public."user" SET "deletedAt"=NULL,status='active' WHERE id=$1 RETURNING *;

-- 只操作具有 owner 关系的相册，不把共享成员当作所有者。
-- name: SetOwnedAlbumsDeletedAt :exec
UPDATE public.album SET "deletedAt"=$2 WHERE EXISTS
 (SELECT 1 FROM public.album_user au WHERE au."albumId"=album.id AND au."userId"=$1 AND au.role='owner');

-- name: UserCalendarCounts :many
SELECT date_trunc('day',CASE WHEN sqlc.arg(taken)::boolean THEN "localDateTime" ELSE "createdAt" END)::timestamptz AS day,
 count(*)::bigint AS count FROM public.asset
WHERE "ownerId"=sqlc.arg(user_id)::uuid AND "deletedAt" IS NULL
 AND (CASE WHEN sqlc.arg(taken)::boolean THEN "localDateTime" ELSE "createdAt" END)>=sqlc.arg(from_date)::timestamptz
 AND (CASE WHEN sqlc.arg(taken)::boolean THEN "localDateTime" ELSE "createdAt" END)<sqlc.arg(until_date)::timestamptz
GROUP BY day ORDER BY day;

-- name: UserAssetStatistics :one
SELECT count(*) FILTER(WHERE type='IMAGE')::bigint AS images,count(*) FILTER(WHERE type='VIDEO')::bigint AS videos,count(*)::bigint AS total
FROM public.asset WHERE "ownerId"=sqlc.arg(user_id)::uuid
 AND ((sqlc.narg(visibility)::varchar IS NULL AND visibility IN ('timeline','archive')) OR visibility::varchar=sqlc.narg(visibility)::varchar)
 AND (sqlc.narg(favorite)::boolean IS NULL OR "isFavorite"=sqlc.narg(favorite)::boolean)
 AND ((sqlc.arg(trashed)::boolean AND "deletedAt" IS NOT NULL AND status!='deleted') OR (NOT sqlc.arg(trashed)::boolean AND "deletedAt" IS NULL));
