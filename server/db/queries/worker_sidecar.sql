-- 原侧车检查不排除隐藏/软删除，文件数组也不按 isEdited 过滤，应用层选择首个原始条目。
-- name: WorkerSidecarAsset :one
SELECT jsonb_build_object('ID',a.id,'OriginalPath',a."originalPath",'Files',COALESCE((SELECT jsonb_agg(jsonb_build_object('Path',f.path,'IsEdited',f."isEdited")) FROM asset_file f WHERE f."assetId"=a.id AND f.type='sidecar'),'[]'::jsonb)) FROM asset a WHERE a.id=$1 LIMIT 1;

-- 未指定 edited 时沿原 deleteFile 删除全部 sidecar，不能只清原始版。
-- name: DeleteWorkerSidecars :exec
DELETE FROM asset_file WHERE "assetId"=$1 AND type='sidecar';

-- 与原 getForSidecarWriteJob 一样必须存在 EXIF；文件数组仍包含编辑版，不能将其计数条件改成原始版是否存在。
-- name: WorkerSidecarForWrite :one
SELECT jsonb_build_object('ID',a.id,'OriginalPath',a."originalPath",'Files',COALESCE((SELECT jsonb_agg(jsonb_build_object('Path',f.path,'IsEdited',f."isEdited")) FROM asset_file f WHERE f."assetId"=a.id AND f.type='sidecar'),'[]'::jsonb),'Exif',to_jsonb(e)) FROM asset a JOIN asset_exif e ON e."assetId"=a.id WHERE a.id=$1 LIMIT 1;

-- 编辑锁单独读取，不从前一份 EXIF 快照推断，保留两次查询之间的并发更新边界。
-- name: WorkerSidecarLocks :one
SELECT COALESCE("lockedProperties",'{}'::varchar[])::varchar[] FROM asset_exif WHERE "assetId"=$1;

-- name: WorkerSidecarSource :one
SELECT "originalPath","originalFileName" FROM asset WHERE id=$1 LIMIT 1;

-- 原查询去重剩余属性，空集合归一为 NULL；不改文件写入前的 EXIF 权威值。
-- name: UnlockWorkerSidecarProperties :exec
UPDATE asset_exif SET "lockedProperties"=NULLIF(ARRAY(SELECT DISTINCT property FROM unnest("lockedProperties")property WHERE NOT property=ANY(sqlc.arg(properties)::varchar[])),'{}'::varchar[]) WHERE "assetId"=sqlc.arg(asset_id)::uuid;
