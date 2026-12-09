-- 原Library领导锁1337只尝试一次，成功会话持有到角色关闭，不用事务锁替代。
-- name: TryWorkerLibraryLifecycleLeadership :one
SELECT pg_try_advisory_lock(1337)::boolean;
-- 原同一专属会话释放1337，返回值供关闭时识别锁是否仍归当前连接。
-- name: ReleaseWorkerLibraryLifecycleLeadership :one
SELECT pg_advisory_unlock(1337)::boolean;
