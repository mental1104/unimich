-- name: WorkerCLIPConfigurationLock :exec
SELECT pg_advisory_lock(512);

-- name: WorkerCLIPConfigurationUnlock :one
SELECT pg_advisory_unlock(512)::boolean;

-- name: WorkerCLIPConfigurationClear :exec
-- 同维数模型切换沿原truncate，不代替它自动生成重建任务。
TRUNCATE smart_search;
