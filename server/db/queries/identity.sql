-- name: HasAdmin :one
SELECT EXISTS(SELECT 1 FROM public."user" WHERE "isAdmin" AND "deletedAt" IS NULL);

-- 首次注册在事务内串行检查，与普通账号创建区分；不会创建 schema 对象。
-- name: LockAdminRegistration :exec
SELECT pg_advisory_xact_lock(19700101);

-- name: FindUserByEmail :one
SELECT * FROM public."user" WHERE email = $1 AND "deletedAt" IS NULL;

-- name: FindUserByID :one
SELECT * FROM public."user" WHERE id = $1 AND "deletedAt" IS NULL;

-- name: ListUsers :many
SELECT * FROM public."user" WHERE "deletedAt" IS NULL ORDER BY "createdAt" DESC;

-- 新建群组与用户在同一条语句内提交，用户插入失败时不会留下孤立群组。
-- name: CreateUser :one
WITH new_cluster AS (INSERT INTO public.cluster_group DEFAULT VALUES RETURNING id)
INSERT INTO public."user" (email,password,name,"isAdmin","shouldChangePassword","quotaSizeInBytes","storageLabel","clusterGroupId","avatarColor")
SELECT sqlc.arg(email)::varchar, sqlc.arg(password)::varchar, sqlc.arg(name)::varchar,
  sqlc.arg(is_admin)::boolean, sqlc.arg(should_change_password)::boolean,
  sqlc.narg(quota_size)::bigint, sqlc.narg(storage_label)::varchar, id,sqlc.narg(avatar_color)::varchar FROM new_cluster
RETURNING *;

-- name: CreateSession :one
INSERT INTO public.session (token,"userId","deviceOS","deviceType","appVersion")
VALUES ($1,$2,$3,$4,$5) RETURNING *;

-- name: FindSessionByHash :one
SELECT * FROM public.session WHERE token = $1 AND ("expiresAt" IS NULL OR "expiresAt" > now());

-- name: DeleteSession :exec
DELETE FROM public.session WHERE id = $1;

-- name: UpdateUserProfile :one
UPDATE public."user" SET name = COALESCE(sqlc.narg(name)::varchar,name),
 email = COALESCE(sqlc.narg(email)::varchar,email),
 password = COALESCE(sqlc.narg(password)::varchar,password),
 "avatarColor" = CASE WHEN sqlc.arg(set_avatar_color)::boolean THEN sqlc.narg(avatar_color)::varchar ELSE "avatarColor" END,
 "isAdmin" = COALESCE(sqlc.narg(is_admin)::boolean,"isAdmin"),
 "pinCode" = CASE WHEN sqlc.arg(set_pin)::boolean THEN sqlc.narg(pin)::varchar ELSE "pinCode" END,
 "storageLabel" = CASE WHEN sqlc.arg(set_storage_label)::boolean THEN sqlc.narg(storage_label)::varchar ELSE "storageLabel" END,
 "quotaSizeInBytes" = CASE WHEN sqlc.arg(set_quota)::boolean THEN sqlc.narg(quota)::bigint ELSE "quotaSizeInBytes" END,
 "quotaUsageInBytes" = CASE WHEN sqlc.arg(sync_quota_usage)::boolean THEN
   (SELECT COALESCE(SUM(exif."fileSizeInByte"),0)::bigint FROM public.asset a LEFT JOIN public.asset_exif exif ON exif."assetId"=a.id WHERE a."ownerId"="user".id AND a."libraryId" IS NULL)
   ELSE "quotaUsageInBytes" END,
 "shouldChangePassword" = COALESCE(sqlc.narg(should_change_password)::boolean,"shouldChangePassword")
WHERE id = sqlc.arg(id)::uuid AND "deletedAt" IS NULL RETURNING *;

-- name: InvalidateOtherSessions :exec
DELETE FROM public.session WHERE "userId" = sqlc.arg(user_id)::uuid AND id <> sqlc.arg(session_id)::uuid;

-- name: ListUserMetadata :many
SELECT key,value FROM public.user_metadata WHERE "userId" = $1;

-- name: PutUserMetadata :exec
INSERT INTO public.user_metadata ("userId",key,value) VALUES ($1,$2,$3)
ON CONFLICT ("userId",key) DO UPDATE SET value=EXCLUDED.value;

-- name: DeleteUserMetadata :exec
DELETE FROM public.user_metadata WHERE "userId"=$1 AND key=$2;

-- name: FindAPIKeyByHash :one
SELECT * FROM public.api_key WHERE key = $1;

-- name: ListAPIKeys :many
SELECT * FROM public.api_key WHERE "userId"=$1 ORDER BY "createdAt" DESC;

-- name: FindAPIKey :one
SELECT * FROM public.api_key WHERE id=$1 AND "userId"=$2;

-- name: CreateAPIKey :one
INSERT INTO public.api_key ("userId",name,key,permissions) VALUES ($1,$2,$3,$4) RETURNING *;

-- name: UpdateAPIKey :one
UPDATE public.api_key SET name=COALESCE(sqlc.narg(name)::varchar,name),
 key=COALESCE(sqlc.narg(key)::bytea,key),permissions=COALESCE(sqlc.narg(permissions)::varchar[],permissions)
WHERE id=sqlc.arg(id)::uuid AND "userId"=sqlc.arg(user_id)::uuid RETURNING *;

-- name: DeleteAPIKey :execrows
DELETE FROM public.api_key WHERE id=$1 AND "userId"=$2;

-- name: FindUserStorageLabel :one
SELECT * FROM public."user" WHERE "storageLabel"=$1;
