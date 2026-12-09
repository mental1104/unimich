-- 搜索先排序/分页，再由应用过滤空成员；统计不应用 id、分页及空成员过滤。
-- name: SearchMemoryIDs :many
SELECT id FROM public.memory WHERE "ownerId"=sqlc.arg(user_id)::uuid
AND ((sqlc.arg(trashed)::boolean AND "deletedAt" IS NOT NULL) OR (NOT sqlc.arg(trashed)::boolean AND "deletedAt" IS NULL))
AND (sqlc.narg(saved)::boolean IS NULL OR "isSaved"=sqlc.narg(saved)::boolean)
AND (sqlc.narg(kind)::varchar IS NULL OR type=sqlc.narg(kind)::varchar)
AND (sqlc.narg(for_date)::timestamptz IS NULL OR (("showAt" IS NULL OR "showAt"<=sqlc.narg(for_date)::timestamptz) AND ("hideAt" IS NULL OR "hideAt">=sqlc.narg(for_date)::timestamptz)))
AND (sqlc.narg(upcoming)::boolean IS NULL OR CASE WHEN sqlc.narg(upcoming)::boolean THEN "showAt">sqlc.arg(local_now)::timestamptz ELSE "showAt" IS NULL OR "showAt"<=sqlc.arg(local_now)::timestamptz END)
AND (sqlc.narg(id)::uuid IS NULL OR id=sqlc.narg(id)::uuid)
ORDER BY CASE WHEN sqlc.arg(sort_order)::text='random' THEN random() END,
CASE WHEN sqlc.arg(sort_order)::text='asc' THEN "showAt" END ASC NULLS LAST,
CASE WHEN sqlc.arg(sort_order)::text='desc' THEN "showAt" END DESC NULLS LAST,
CASE WHEN sqlc.arg(sort_order)::text='asc' THEN "memoryAt" END ASC,
CASE WHEN sqlc.arg(sort_order)::text='desc' THEN "memoryAt" END DESC
LIMIT sqlc.narg(page_size)::bigint OFFSET COALESCE((sqlc.narg(page_number)::bigint-1)*sqlc.narg(page_size)::bigint,0);

-- name: MemoryStatistics :one
SELECT count(*)::bigint FROM public.memory WHERE "ownerId"=sqlc.arg(user_id)::uuid
AND ((sqlc.arg(trashed)::boolean AND "deletedAt" IS NOT NULL) OR (NOT sqlc.arg(trashed)::boolean AND "deletedAt" IS NULL))
AND (sqlc.narg(saved)::boolean IS NULL OR "isSaved"=sqlc.narg(saved)::boolean)
AND (sqlc.narg(kind)::varchar IS NULL OR type=sqlc.narg(kind)::varchar)
AND (sqlc.narg(for_date)::timestamptz IS NULL OR (("showAt" IS NULL OR "showAt"<=sqlc.narg(for_date)::timestamptz) AND ("hideAt" IS NULL OR "hideAt">=sqlc.narg(for_date)::timestamptz)))
AND (sqlc.narg(upcoming)::boolean IS NULL OR CASE WHEN sqlc.narg(upcoming)::boolean THEN "showAt">sqlc.arg(local_now)::timestamptz ELSE "showAt" IS NULL OR "showAt"<=sqlc.arg(local_now)::timestamptz END);

-- name: MemoryOwnerAccess :one
SELECT EXISTS(SELECT 1 FROM public.memory WHERE id=$1 AND "ownerId"=$2 AND "deletedAt" IS NULL)::boolean;

-- name: MemoryByID :one
SELECT * FROM public.memory WHERE id=$1;

-- 列表额外过滤隐藏人物；详情保留原差异。评级过滤不删除持久化成员。
-- name: MemoryAssets :many
SELECT sqlc.embed(a),COALESCE(to_json(a."createdAt")#>>'{}','')::text AS created_text,COALESCE(to_json(a."updatedAt")#>>'{}','')::text AS updated_text,
COALESCE(to_json(a."fileCreatedAt")#>>'{}','')::text AS file_created_text,COALESCE(to_json(a."fileModifiedAt")#>>'{}','')::text AS file_modified_text,
COALESCE(to_json(a."localDateTime")#>>'{}','')::text AS local_text
FROM public.asset a JOIN public.memory_asset ma ON ma."assetId"=a.id
WHERE ma."memoriesId"=sqlc.arg(memory_id)::uuid AND a.visibility='timeline' AND a."deletedAt" IS NULL
AND NOT EXISTS(SELECT 1 FROM public.asset_exif e WHERE e."assetId"=a.id AND e.rating IS NOT NULL AND e.rating NOT IN (3,4,5))
AND (NOT sqlc.arg(search_mode)::boolean OR NOT EXISTS(SELECT 1 FROM public.asset_face f JOIN public.person p ON p."personGroupId"=f."personGroupId" AND p."ownerId"=a."ownerId" WHERE f."assetId"=a.id AND p."isHidden"=true))
ORDER BY a."fileCreatedAt" ASC;

-- name: InsertMemory :one
INSERT INTO public.memory ("ownerId",type,data,"isSaved","memoryAt","seenAt","showAt","hideAt")
VALUES(sqlc.arg(user_id),sqlc.arg(kind),sqlc.arg(data),sqlc.arg(saved),sqlc.arg(memory_at),sqlc.narg(seen_at),sqlc.narg(show_at),sqlc.narg(hide_at)) RETURNING id;

-- name: UpdateMemory :exec
UPDATE public.memory SET "isSaved"=COALESCE(sqlc.narg(saved)::boolean,"isSaved"),"memoryAt"=COALESCE(sqlc.narg(memory_at)::timestamptz,"memoryAt"),"seenAt"=COALESCE(sqlc.narg(seen_at)::timestamptz,"seenAt") WHERE id=sqlc.arg(id);

-- name: TouchMemory :exec
UPDATE public.memory SET "updatedAt"=now() WHERE id=$1;

-- name: DeleteMemory :exec
DELETE FROM public.memory WHERE id=$1;

-- name: MemoryAssetIDs :many
SELECT "assetId" FROM public.memory_asset WHERE "memoriesId"=$1 AND "assetId"=ANY($2::uuid[]);

-- name: AddMemoryAssetIDs :exec
INSERT INTO public.memory_asset ("memoriesId","assetId") SELECT sqlc.arg(memory_id)::uuid,unnest(sqlc.arg(ids)::uuid[]);

-- name: RemoveMemoryAssetIDs :exec
DELETE FROM public.memory_asset WHERE "memoriesId"=$1 AND "assetId"=ANY($2::uuid[]);
