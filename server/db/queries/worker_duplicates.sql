-- 原单资产查询不排除软删除；LEFT JOIN 的 NULL 向量必须交给原 failed 分支处理。
-- name: WorkerDuplicateAsset :one
SELECT jsonb_build_object('ID',a.id,'Type',a.type,'OwnerID',a."ownerId",'DuplicateID',a."duplicateId",'StackID',a."stackId",'Visibility',a.visibility,'Embedding',s.embedding::text) FROM asset a LEFT JOIN smart_search s ON s."assetId"=a.id WHERE a.id=$1 LIMIT 1;

-- 先取距离前 64，再按阈值筛选；没有添加 tie-breaker、额外分组或可见性条件。
-- name: SearchWorkerDuplicates :many
WITH cte AS(SELECT a.id AS asset_id,a."duplicateId",s.embedding <=> sqlc.arg(embedding)::vector AS distance FROM asset a JOIN smart_search s ON s."assetId"=a.id WHERE a.visibility IN('archive','timeline') AND a."ownerId"=sqlc.arg(owner_id)::uuid AND a."deletedAt" IS NULL AND a.type=sqlc.arg(asset_type) AND a.id<>sqlc.arg(asset_id)::uuid AND a."stackId" IS NULL ORDER BY distance LIMIT 64) SELECT asset_id,"duplicateId" FROM cte WHERE distance<=sqlc.arg(max_distance)::double precision;

-- 原 merge 不限定 source 分组的 owner/status/visibility，不能悄悄变更持久化分组语义。
-- name: MergeWorkerDuplicates :exec
UPDATE asset SET "duplicateId"=sqlc.arg(target)::uuid WHERE "duplicateId"=ANY(sqlc.arg(source_groups)::uuid[]) OR id=ANY(sqlc.arg(asset_ids)::uuid[]);

-- name: ClearWorkerDuplicate :exec
UPDATE asset SET id=$1,"duplicateId"=NULL WHERE id=$1;

-- 检测时刻只更新本轮 assetIdsToUpdate，不覆盖来源组中未被搜索选中的成员。
-- name: MarkWorkerDuplicatesDetected :exec
INSERT INTO asset_job_status("assetId","duplicatesDetectedAt") SELECT unnest(sqlc.arg(ids)::uuid[]),sqlc.arg(now)::timestamptz ON CONFLICT("assetId") DO UPDATE SET "duplicatesDetectedAt"=excluded."duplicatesDetectedAt";

-- name: LockWorkerDuplicateDetection :exec
SELECT pg_advisory_lock(1000);
-- name: UnlockWorkerDuplicateDetection :exec
SELECT pg_advisory_unlock(1000);

-- 原普通阶段入队保留 attempts，但递增既有代次，不复用 metadata 的 reset-attempts 分支。
-- name: QueueWorkerDuplicateTasks :exec
INSERT INTO fork_asset_task_status("assetId","taskName",status,"queuedAt") SELECT DISTINCT unnest(sqlc.arg(ids)::uuid[]),'duplicate-detection','queued',sqlc.arg(now)::timestamptz ON CONFLICT("assetId","taskName") DO UPDATE SET status='queued',generation=fork_asset_task_status.generation+1,"queuedAt"=excluded."queuedAt","startedAt"=NULL,"completedAt"=NULL,"failedAt"=NULL,"errorMessage"=NULL,"updatedAt"=excluded."queuedAt";
