-- 原ConfigInit只尝试一次42长期领导权；查询连接由适配器持有到角色关闭。
-- name: TryWorkerDatabaseBackupLeadership :one
SELECT pg_try_advisory_lock(42);
-- name: UnlockWorkerDatabaseBackupLeadership :exec
SELECT pg_advisory_unlock(42);
