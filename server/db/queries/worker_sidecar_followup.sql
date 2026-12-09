-- name: WorkerSidecarAssetType :one
SELECT type::text FROM asset WHERE id=$1;

-- 原 force=true 分支：每次都重置尝试并递增旧代次，不以 Redis 去重结果撤回账本。
-- name: QueueWorkerSidecarMetadata :exec
INSERT INTO fork_asset_task_status("assetId","taskName",status,"queuedAt") VALUES(sqlc.arg(asset_id)::uuid,'metadata-extraction','queued',sqlc.arg(now)::timestamptz)
ON CONFLICT("assetId","taskName") DO UPDATE SET status='queued',attempts=0,generation=fork_asset_task_status.generation+1,"queuedAt"=excluded."queuedAt","startedAt"=NULL,"completedAt"=NULL,"failedAt"=NULL,"errorMessage"=NULL,"updatedAt"=excluded."queuedAt";
