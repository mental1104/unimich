-- 原 UserRepository.getAdmin 没有 LIMIT，读取所有管理员及关联 metadata 后才取首项。
-- 此查询仅用于 worker 错误事件；API 的快速 EXISTS 检查保持原行为。
-- name: WorkerJobAdmins :many
SELECT u.id,u.name,u.email,u."avatarColor",u."profileImagePath",u."profileChangedAt",u."clusterGroupId",
u."createdAt",u."updatedAt",u."deletedAt",u."isAdmin",u.status,u."oauthId",u."shouldChangePassword",
u."storageLabel",u."quotaSizeInBytes",u."quotaUsageInBytes",
COALESCE((SELECT json_agg(m) FROM (SELECT key,value FROM user_metadata WHERE "userId"=u.id) m),'[]'::json) AS metadata
FROM "user" u WHERE u."isAdmin"=true AND u."deletedAt" IS NULL;
