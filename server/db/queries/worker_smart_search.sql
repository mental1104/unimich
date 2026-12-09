-- 原单资产读取包含隐藏/已删除资产；只读取 preview，JSON 数组沿数据库原顺序，不加编辑排序。
-- name: WorkerSmartSearchAsset :one
SELECT jsonb_build_object('ID',a.id,'Visibility',a.visibility,'Files',COALESCE((SELECT jsonb_agg(jsonb_build_object('Path',f.path,'IsEdited',f."isEdited")) FROM asset_file f WHERE f."assetId"=a.id AND f.type='preview'),'[]'::jsonb)) FROM asset a WHERE a.id=$1;
-- name: UpsertWorkerSmartSearch :exec
INSERT INTO smart_search("assetId",embedding) VALUES($1,$2::vector) ON CONFLICT("assetId") DO UPDATE SET embedding=excluded.embedding;
-- 同原普通阶段任务：保留 attempts、递增 generation，清除上次终态，不触碰 metadata 分支。
-- name: QueueWorkerSmartSearchTasks :exec
INSERT INTO fork_asset_task_status("assetId","taskName",status,"queuedAt") SELECT DISTINCT unnest(sqlc.arg(ids)::uuid[]),'smart-search','queued',sqlc.arg(now)::timestamptz ON CONFLICT("assetId","taskName") DO UPDATE SET status='queued',generation=fork_asset_task_status.generation+1,"queuedAt"=excluded."queuedAt","startedAt"=NULL,"completedAt"=NULL,"failedAt"=NULL,"errorMessage"=NULL,"updatedAt"=excluded."queuedAt";
