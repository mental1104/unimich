-- name: MutableAssetIDs :many
SELECT id FROM public.asset WHERE "ownerId"=sqlc.arg(user_id)::uuid AND id=ANY(sqlc.arg(ids)::uuid[]) AND (sqlc.arg(elevated)::boolean OR visibility!='locked');

-- name: TrashAssets :exec
UPDATE public.asset SET "deletedAt"=now(),status=sqlc.arg(status)::public.assets_status_enum WHERE "ownerId"=sqlc.arg(user_id)::uuid AND id=ANY(sqlc.arg(ids)::uuid[]);

-- name: RestoreAssets :execrows
UPDATE public.asset SET "deletedAt"=NULL,status='active' WHERE "ownerId"=sqlc.arg(user_id)::uuid AND id=ANY(sqlc.arg(ids)::uuid[]) AND status='trashed';

-- name: RestoreTrash :execrows
UPDATE public.asset SET "deletedAt"=NULL,status='active' WHERE "ownerId"=$1 AND status='trashed';

-- name: EmptyAssetTrash :execrows
UPDATE public.asset SET status='deleted' WHERE "ownerId"=$1 AND status='trashed';
