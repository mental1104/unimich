-- 原通知仓库保留三种 OR 条件和严格边界；readAt = NULL 的第三分支按 PostgreSQL 三值逻辑从不命中。
-- 这是冻结版本的既有行为，迁移不得顺手改为 IS NULL，单独修复需独立评审。
-- name: CleanupWorkerNotifications :execrows
DELETE FROM public.notification
WHERE ("deletedAt" IS NOT NULL AND "deletedAt" < sqlc.arg(deleted_before)::timestamptz)
   OR ("readAt" > sqlc.arg(recent_read_after)::timestamptz AND "createdAt" < sqlc.arg(old_read_before)::timestamptz)
   OR ("readAt" = NULL AND "createdAt" < sqlc.arg(old_unread_before)::timestamptz);

-- 只重算未软删除用户；上传资产的归档/回收站不额外过滤，外部库资产排除，缺失或 NULL EXIF 按零合计。
-- name: SyncWorkerUserUsage :execrows
UPDATE public."user" u SET "quotaUsageInBytes" = (
  SELECT COALESCE(SUM(e."fileSizeInByte"), 0)
  FROM public.asset a LEFT JOIN public.asset_exif e ON e."assetId" = a.id
  WHERE a."libraryId" IS NULL AND a."ownerId" = u.id
), "updatedAt" = sqlc.arg(updated_at)::timestamptz
WHERE u."deletedAt" IS NULL;

-- name: CleanupWorkerAuthChallenges :execrows
DELETE FROM public.auth_challenge WHERE "expiresAt" <= sqlc.arg(expired_before)::timestamptz;

-- 闭包包含自身和所有后代；有后代关联的祖先即使没有直接资产也保留。
-- name: CleanupWorkerTags :execrows
DELETE FROM public.tag t WHERE NOT EXISTS (
  SELECT 1 FROM public.tag_closure c INNER JOIN public.tag_asset a ON c.id_descendant = a."tagId"
  WHERE t.id = c.id_ancestor
);

-- 原记忆清理的第一条语句独立提交，第二条失败时不恢复已移除的非时间线关联。
-- name: RemoveNonTimelineWorkerMemoryAssets :exec
DELETE FROM public.memory_asset m USING public.asset a WHERE m."assetId" = a.id AND a.visibility != 'timeline';

-- name: CleanupOldWorkerMemories :execrows
DELETE FROM public.memory WHERE "createdAt" < sqlc.arg(created_before)::timestamptz AND "isSaved" = false;
