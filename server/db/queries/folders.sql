-- 原目录浏览只查当前用户 timeline 且未删除资产；不扩展到伙伴或共享相簿。
-- name: OriginalFolderPaths :many
SELECT DISTINCT substring("originalPath",'^(.*/)[^/]*$')::text AS directory_path
FROM public.asset WHERE "ownerId"=$1 AND visibility='timeline' AND "deletedAt" IS NULL
AND "fileCreatedAt" IS NOT NULL AND "fileModifiedAt" IS NOT NULL AND "localDateTime" IS NOT NULL
ORDER BY directory_path ASC;

-- prefix 由应用仅 trim 首尾斜杠并转义 LIKE 元字符；不能用 filepath.Clean 改写原路径语义。
-- name: OriginalFolderAssets :many
SELECT a.* FROM public.asset a WHERE a."ownerId"=sqlc.arg(user_id)::uuid
AND a.visibility='timeline' AND a."deletedAt" IS NULL
AND a."fileCreatedAt" IS NOT NULL AND a."fileModifiedAt" IS NOT NULL AND a."localDateTime" IS NOT NULL
AND a."originalPath" LIKE sqlc.arg(prefix)::text||'%'
AND a."originalPath" NOT LIKE sqlc.arg(prefix)::text||'%/%'
ORDER BY regexp_replace(a."originalPath",'.*/(.+)','\1') ASC;
