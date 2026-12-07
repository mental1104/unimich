-- name: IphonePreparationCounts :one
-- 与原数据层一致：在线未删除外部资产，且库本身未删除；不按类型或所有者额外过滤。
SELECT count(*)::bigint AS total,count("contentChecksum")::bigint AS ready
FROM asset WHERE "libraryId"=$1 AND "isExternal"=true AND "deletedAt" IS NULL AND "isOffline"=false
AND EXISTS(SELECT 1 FROM library WHERE id=$1 AND "deletedAt" IS NULL);
