-- 原 DatabaseLock.HlsSessionCleanup，使用会话级锁，不用事务锁替换。
-- name: LockWorkerHLSCleanup :exec
SELECT pg_advisory_lock(850);

-- name: UnlockWorkerHLSCleanup :exec
SELECT pg_advisory_unlock(850);

-- 原 INNER JOIN 保留资产缺失时不选中；包含边界，不加 owner/status/visibility 过滤。
-- name: ExpiredWorkerHLSSessions :many
SELECT s.id,a."ownerId" FROM video_stream_session s INNER JOIN public.asset a ON a.id=s."assetId" WHERE s."expiresAt"<=sqlc.arg(cutoff)::timestamptz;

-- 原逐会话删除并由原迁移定义级联，不改过期条件或重新检查心跳。
-- name: DeleteWorkerHLSSession :exec
DELETE FROM video_stream_session WHERE id=$1;
