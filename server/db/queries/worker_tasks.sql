-- name: StartWorkerAssetTask :exec
-- 每次真实尝试增加 attempts；保留生产者的 generation 与 queuedAt，重置本次运行的终态字段。
INSERT INTO public.fork_asset_task_status("assetId","taskName",status,attempts,"startedAt")
VALUES(sqlc.arg(asset_id),sqlc.arg(task_name),'running',1,sqlc.arg(started_at)::timestamptz)
ON CONFLICT("assetId","taskName") DO UPDATE SET status='running',
 attempts=fork_asset_task_status.attempts+1,"startedAt"=EXCLUDED."startedAt",
 "completedAt"=NULL,"failedAt"=NULL,"errorMessage"=NULL,"updatedAt"=EXCLUDED."startedAt";

-- name: FinishWorkerAssetTask :exec
UPDATE public.fork_asset_task_status SET status=sqlc.arg(status)::varchar,
 "completedAt"=sqlc.arg(finished_at)::timestamptz,"failedAt"=NULL,"errorMessage"=NULL,"updatedAt"=sqlc.arg(finished_at)::timestamptz
WHERE "assetId"=sqlc.arg(asset_id) AND "taskName"=sqlc.arg(task_name);

-- name: FailWorkerAssetTask :exec
-- 重试只回到 queued；按原规则不重置 generation/attempts，也不改写之前的时间列。
UPDATE public.fork_asset_task_status SET status=CASE WHEN sqlc.arg(retrying)::boolean THEN 'queued' ELSE 'failed' END,
 "failedAt"=CASE WHEN sqlc.arg(retrying)::boolean THEN "failedAt" ELSE sqlc.arg(failed_at)::timestamptz END,
 "errorMessage"=sqlc.arg(error_message)::text,"updatedAt"=sqlc.arg(failed_at)::timestamptz
WHERE "assetId"=sqlc.arg(asset_id) AND "taskName"=sqlc.arg(task_name);
