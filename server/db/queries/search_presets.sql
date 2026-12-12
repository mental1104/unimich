-- name: SearchPresets :many
SELECT * FROM public.fork_search_preset WHERE "userId"=sqlc.arg(user_id)
ORDER BY CASE WHEN sqlc.arg(by_position)::boolean THEN "sortOrder" END,name,CASE WHEN sqlc.arg(by_position)::boolean THEN id END;

-- name: SearchPresetFolders :many
SELECT f.id,f.name FROM public.fork_search_preset_folder f
LEFT JOIN public.user_metadata m ON m."userId"=f."userId" AND m.key='fork-search-folder-order'
WHERE f."userId"=$1
ORDER BY coalesce(array_position(ARRAY(SELECT jsonb_array_elements_text(m.value->'ids')),f.id::text),2147483647),f.name,f.id;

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

-- 封面是个人展示设置，复用 user_metadata，不改变搜索条件或数据库结构。
-- name: SearchPresetCovers :many
SELECT p.id, a.id AS asset_id FROM public.fork_search_preset p
JOIN public.user_metadata m ON m."userId"=p."userId" AND m.key='fork-search-cover:'||p.id::text
JOIN public.asset a ON a.id::text=m.value->>'assetId' AND (a."ownerId"=p."userId" OR (a.visibility='timeline' AND EXISTS(
 SELECT 1 FROM public.partner access JOIN public."user" shared ON shared.id=access."sharedById" AND shared."deletedAt" IS NULL
 WHERE access."sharedById"=a."ownerId" AND access."sharedWithId"=p."userId" AND access."inTimeline"))) AND a."deletedAt" IS NULL AND a.visibility<>'locked'
WHERE p."userId"=$1;

-- name: SetSearchPresetCover :execrows
INSERT INTO public.user_metadata("userId",key,value)
SELECT p."userId",'fork-search-cover:'||p.id::text,jsonb_build_object('assetId',a.id::text)
FROM public.fork_search_preset p JOIN public.asset a ON a.id=sqlc.arg(asset_id)::uuid
 AND (a."ownerId"=p."userId" OR (a.visibility='timeline' AND EXISTS(
 SELECT 1 FROM public.partner access JOIN public."user" shared ON shared.id=access."sharedById" AND shared."deletedAt" IS NULL
 WHERE access."sharedById"=a."ownerId" AND access."sharedWithId"=p."userId" AND access."inTimeline"))) AND a."deletedAt" IS NULL AND a.visibility<>'locked'
WHERE p.id=sqlc.arg(id)::uuid AND p."userId"=sqlc.arg(user_id)::uuid
ON CONFLICT("userId",key) DO UPDATE SET value=EXCLUDED.value;

-- name: ClearSearchPresetCover :exec
DELETE FROM public.user_metadata WHERE "userId"=$1 AND key='fork-search-cover:'||$2::uuid::text;
