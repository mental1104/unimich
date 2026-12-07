-- name: ReadFutoJob :one
SELECT * FROM futo_backups_jobs WHERE id=$1;
-- name: LockFutoJobName :exec
-- 与原 queueUnlessActive 使用相同 hashtext 锁；锁、检查和插入须在同一事务中。
SELECT pg_advisory_xact_lock(hashtext(sqlc.arg(lock_key)::text));
-- name: HasActiveFutoJobName :one
SELECT EXISTS(SELECT 1 FROM futo_backups_jobs WHERE name::text=$1 AND status IN('queued','running'));
-- name: ListFutoJobs :many
SELECT * FROM futo_backups_jobs WHERE "repositoryId"=$1 ORDER BY "queuedAt" DESC,sequence DESC;
-- name: ClaimFutoJob :one
-- 队首未支持时保留 queued，不跳过旧任务；SKIP LOCKED 保留原数据库领取规则。
UPDATE futo_backups_jobs SET status='running',start=sqlc.arg(at)::timestamptz
WHERE status='queued'AND name::text=ANY(sqlc.arg(supported)::text[])
AND id=(SELECT id FROM futo_backups_jobs WHERE status='queued'ORDER BY sequence LIMIT 1 FOR UPDATE SKIP LOCKED)
RETURNING *;
-- name: ReconcileFutoJobs :many
UPDATE futo_backups_jobs SET status='incomplete',"end"=$1 WHERE status IN('queued','running') RETURNING *;
-- name: ReconcileFutoJobsExcept :many
-- 恢复后保留正在执行的恢复点，其余原活动任务按原 bootstrap 标为 incomplete。
UPDATE futo_backups_jobs SET status='incomplete',"end"=$1 WHERE status IN('queued','running') AND id<>$2 RETURNING *;
-- name: PersistRunningFutoJob :exec
-- 原 persistRunning 是冲突不改写；不覆盖恢复库中已存在的同 ID 行或写入伪终态。
INSERT INTO futo_backups_jobs(id,name,data,"repositoryId",status,"logFilePath","queuedAt",start)
VALUES($1,$2,$3,$4,'running',$5,$6,$7) ON CONFLICT(id) DO NOTHING;
-- name: QueueFutoJob :one
INSERT INTO futo_backups_jobs(id,name,data,"repositoryId",status,"logFilePath")VALUES($1,$2,$3,$4,'queued',$5)RETURNING *;
-- name: FinishFutoJob :one
INSERT INTO futo_backups_jobs(id,name,data,"repositoryId",status,"logFilePath","queuedAt",start,outcome,"end")
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
ON CONFLICT(id)DO UPDATE SET status=excluded.status,outcome=excluded.outcome,"end"=excluded."end" RETURNING *;
-- name: CancelQueuedFutoJob :one
UPDATE futo_backups_jobs SET status='cancelled',"end"=$2 WHERE id=$1 AND status='queued' RETURNING *;

-- name: CancelQueuedFutoRepositoryJobs :many
-- 原 cancelAll 先一次更新全部 queued，再读取 running；不以逐任务读取改变阶段边界。
UPDATE futo_backups_jobs SET status='cancelled',"end"=$2 WHERE "repositoryId"=$1 AND status='queued' RETURNING *;
-- name: SaveFutoJobMetrics :one
INSERT INTO futo_backups_local_metrics("repositoryId","sizeBytes","lastBackup","lastBackupStatus","lastBackupDuration")
VALUES(sqlc.arg(repository_id),coalesce(sqlc.narg(size_bytes)::bigint,0),sqlc.narg(last_backup)::timestamptz,sqlc.narg(backup_status)::public.futo_backups_last_backup_status_enum,sqlc.narg(duration)::integer)
ON CONFLICT("repositoryId")DO UPDATE SET
 "sizeBytes"=coalesce(sqlc.narg(size_bytes)::bigint,futo_backups_local_metrics."sizeBytes"),
 "lastBackup"=coalesce(sqlc.narg(last_backup)::timestamptz,futo_backups_local_metrics."lastBackup"),
 "lastBackupStatus"=coalesce(sqlc.narg(backup_status)::public.futo_backups_last_backup_status_enum,futo_backups_local_metrics."lastBackupStatus"),
 "lastBackupDuration"=coalesce(sqlc.narg(duration)::integer,futo_backups_local_metrics."lastBackupDuration")
RETURNING *;
