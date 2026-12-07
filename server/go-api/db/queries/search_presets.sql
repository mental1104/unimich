-- name: SearchPresets :many
SELECT * FROM public.fork_search_preset WHERE "userId"=sqlc.arg(user_id)
ORDER BY CASE WHEN sqlc.arg(by_position)::boolean THEN "sortOrder" END,name,CASE WHEN sqlc.arg(by_position)::boolean THEN id END;

-- name: SearchPresetFolders :many
SELECT id,name FROM public.fork_search_preset_folder WHERE "userId"=$1 ORDER BY name;

-- name: SearchPresetFolderExists :one
SELECT EXISTS(SELECT 1 FROM public.fork_search_preset_folder WHERE "userId"=$1 AND id=$2)::boolean;

-- name: CreateSearchPreset :one
INSERT INTO public.fork_search_preset(id,"userId",name,conditions,"folderId") VALUES(gen_random_uuid(),$1,$2,$3,$4)
ON CONFLICT("userId",name) DO NOTHING RETURNING *;

-- name: UpdateSearchPreset :one
UPDATE public.fork_search_preset SET name=sqlc.arg(name),conditions=sqlc.arg(conditions),"folderId"=CASE WHEN sqlc.arg(set_folder)::boolean THEN sqlc.narg(folder_id)::uuid ELSE "folderId" END WHERE "userId"=sqlc.arg(user_id) AND id=sqlc.arg(id) RETURNING *;

-- name: DeleteSearchPreset :execrows
DELETE FROM public.fork_search_preset WHERE "userId"=$1 AND id=$2;

-- name: CreateSearchPresetFolder :one
INSERT INTO public.fork_search_preset_folder(id,"userId",name) VALUES(gen_random_uuid(),$1,$2) RETURNING id,name;

-- name: UpdateSearchPresetFolder :one
UPDATE public.fork_search_preset_folder SET name=$3 WHERE "userId"=$1 AND id=$2 RETURNING id,name;

-- name: DeleteSearchPresetFolder :execrows
DELETE FROM public.fork_search_preset_folder WHERE "userId"=$1 AND id=$2;

-- 移动先锁当前 user，再读全部有序规则，检查与位置更新处于同一事务。
-- name: LockSearchPresetOwner :one
SELECT id FROM public."user" WHERE id=$1 FOR UPDATE;

-- name: SetSearchPresetPosition :exec
UPDATE public.fork_search_preset SET "folderId"=$3,"sortOrder"=$4 WHERE "userId"=$1 AND id=$2;
