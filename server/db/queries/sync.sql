-- name: SyncAcks :many
SELECT type,ack FROM public.session_sync_checkpoint WHERE "sessionId"=$1;

-- name: SetSyncAck :exec
INSERT INTO public.session_sync_checkpoint ("sessionId",type,ack) VALUES ($1,$2,$3)
ON CONFLICT ("sessionId",type) DO UPDATE SET ack=EXCLUDED.ack;

-- name: DeleteSyncAcks :exec
DELETE FROM public.session_sync_checkpoint WHERE "sessionId"=$1
AND (sqlc.narg(types)::varchar[] IS NULL OR type=ANY(sqlc.narg(types)::varchar[]));

-- name: ClearSyncPending :exec
UPDATE public.session SET "isPendingSyncReset"=false WHERE id=$1;

-- name: SyncPending :one
SELECT "isPendingSyncReset" FROM public.session WHERE id=$1;

-- name: SyncNow :one
SELECT public.immich_uuid_v7(now()-interval '1 millisecond')::uuid AS now_id;

-- name: SyncAssets :many
SELECT a.*,CASE WHEN a."isOffline" THEN a.checksum ELSE COALESCE(a."clientChecksum",a.checksum) END::bytea AS sync_checksum
FROM public.asset a WHERE a."ownerId"=sqlc.arg(user_id)::uuid AND a."updateId"<sqlc.arg(now_id)::uuid
AND (sqlc.narg(after_id)::uuid IS NULL OR a."updateId">sqlc.narg(after_id)::uuid)
ORDER BY a."updateId" ASC LIMIT 256;

-- name: SyncAssetDeletes :many
SELECT id,"assetId" FROM public.asset_audit WHERE "ownerId"=sqlc.arg(user_id)::uuid AND id<sqlc.arg(now_id)::uuid
AND (sqlc.narg(after_id)::uuid IS NULL OR id>sqlc.narg(after_id)::uuid) ORDER BY id ASC LIMIT 256;

-- name: SyncEXIFs :many
SELECT e.* FROM public.asset_exif e WHERE EXISTS(SELECT 1 FROM public.asset a WHERE a.id=e."assetId" AND a."ownerId"=sqlc.arg(user_id)::uuid)
AND e."updateId"<sqlc.arg(now_id)::uuid AND (sqlc.narg(after_id)::uuid IS NULL OR e."updateId">sqlc.narg(after_id)::uuid)
ORDER BY e."updateId" ASC LIMIT 256;

-- name: SyncAuthUser :many
SELECT id,name,email,"avatarColor","deletedAt","profileImagePath","profileChangedAt","updateId",
"isAdmin","pinCode","oauthId","storageLabel","quotaSizeInBytes","quotaUsageInBytes"
FROM public."user" WHERE id=sqlc.arg(user_id)::uuid AND "updateId"<sqlc.arg(now_id)::uuid
AND (sqlc.narg(after_id)::uuid IS NULL OR "updateId">sqlc.narg(after_id)::uuid) ORDER BY "updateId" ASC LIMIT 256;

-- name: SyncPublicUsers :many
SELECT id,name,email,"avatarColor","deletedAt","profileImagePath","profileChangedAt","updateId"
FROM public."user" WHERE "updateId"<sqlc.arg(now_id)::uuid
AND (sqlc.narg(after_id)::uuid IS NULL OR "updateId">sqlc.narg(after_id)::uuid) ORDER BY "updateId" ASC LIMIT 256;

-- name: SyncUserDeletes :many
SELECT id,"userId" FROM public.user_audit WHERE id<sqlc.arg(now_id)::uuid
AND (sqlc.narg(after_id)::uuid IS NULL OR id>sqlc.narg(after_id)::uuid) ORDER BY id ASC LIMIT 256;
