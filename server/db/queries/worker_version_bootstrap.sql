-- 原 worker 生命周期单例 800；连接必须持有至角色停止，不能提前归还池。
-- name: TryWorkerVersionLeadership :one
SELECT pg_try_advisory_lock(800);

-- name: UnlockWorkerVersionLeadership :exec
SELECT pg_advisory_unlock(800);

-- 原版本历史独立 500 会话锁，先本地串行再取得连接，避免本进程等待者占满池。
-- name: LockWorkerVersionHistory :exec
SELECT pg_advisory_lock(500);

-- name: UnlockWorkerVersionHistory :exec
SELECT pg_advisory_unlock(500);

-- 原 getLatest 不加 LIMIT；按数据库排序获取全部，再由适配器取第一项。
-- name: LatestWorkerVersions :many
SELECT id,"createdAt",version FROM version_history ORDER BY "createdAt" DESC;

-- 原写入及返回完整行；默认 UUID/时间仍由已发布 schema 决定，不更新旧版本。
-- name: AppendWorkerVersion :one
INSERT INTO version_history(version)VALUES(sqlc.arg(version)) RETURNING id,"createdAt",version;
