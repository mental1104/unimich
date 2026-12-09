-- 原 UserRepository.getDeletedAfter：严格早于应用计算的目标时间，NULL 不选中，不额外限制用户状态。
-- name: WorkerUsersBefore :many
SELECT id FROM public."user" WHERE "deletedAt" < sqlc.arg(cutoff)::timestamptz;
