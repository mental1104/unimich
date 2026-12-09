-- name: CleanupExpiredWorkerSessions :execrows
-- 原 SessionRepository.cleanup 的包含边界 OR 条件；由调用方提供同一次任务的时间，事务由单条语句保证。
-- 不附加用户状态、父会话或资产条件；真实外键级联继续由原数据库 schema 管理。
DELETE FROM public.session
WHERE "updatedAt" <= sqlc.arg(inactive_before)::timestamptz
   OR ("expiresAt" IS NOT NULL AND "expiresAt" <= sqlc.arg(expired_before)::timestamptz);
