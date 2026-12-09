-- 原完整性定时器只在ConfigInit尝试一次67领导锁；连接持有到全部定时入队退出。
-- name: TryWorkerIntegrityLeadership :one
SELECT pg_try_advisory_lock(67);

-- name: UnlockWorkerIntegrityLeadership :one
SELECT pg_advisory_unlock(67);
