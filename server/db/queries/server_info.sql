-- name: ServerVersionHistory :many
SELECT id, "createdAt", version FROM version_history ORDER BY "createdAt" DESC;

-- name: ServerMetadata :one
SELECT value FROM system_metadata WHERE key=$1;

-- 原统计包含软删除用户与外部资源计数；隐藏资源不计张数，但仍参与用量，保留该差异。
-- name: ServerUserStatistics :many
SELECT u.id AS "userId",u.name AS "userName",u."quotaSizeInBytes",
 count(*) FILTER (WHERE a.type='IMAGE' AND a.visibility!='hidden')::bigint AS photos,
 count(*) FILTER (WHERE a.type='VIDEO' AND a.visibility!='hidden')::bigint AS videos,
 COALESCE(sum(e."fileSizeInByte") FILTER (WHERE a."libraryId" IS NULL),0)::bigint AS usage,
 COALESCE(sum(e."fileSizeInByte") FILTER (WHERE a."libraryId" IS NULL AND a.type='IMAGE'),0)::bigint AS "usagePhotos",
 COALESCE(sum(e."fileSizeInByte") FILTER (WHERE a."libraryId" IS NULL AND a.type='VIDEO'),0)::bigint AS "usageVideos"
FROM "user" u LEFT JOIN asset a ON a."ownerId"=u.id AND a."deletedAt" IS NULL
LEFT JOIN asset_exif e ON e."assetId"=a.id GROUP BY u.id,u.name,u."quotaSizeInBytes",u."createdAt" ORDER BY u."createdAt" ASC;

-- name: SaveServerConfig :exec
INSERT INTO system_metadata(key,value) VALUES('system-config',$1)
ON CONFLICT(key) DO UPDATE SET value=excluded.value;

-- 只写原管理员引导键；其他元数据与配置不参与此次更新。
-- name: SaveAdminOnboarding :exec
INSERT INTO system_metadata(key,value) VALUES('admin-onboarding',jsonb_build_object('isOnboarded',sqlc.arg(is_onboarded)::boolean))
ON CONFLICT(key) DO UPDATE SET value=excluded.value;

-- 只替换经过上游 RSA 验证的服务端许可，不接触任何其他系统键。
-- name: SaveServerLicense :exec
INSERT INTO system_metadata(key,value) VALUES('license',$1)
ON CONFLICT(key) DO UPDATE SET value=excluded.value;

-- 原许可删除是幂等操作，缺失不构成错误。
-- name: DeleteServerLicense :exec
DELETE FROM system_metadata WHERE key='license';
