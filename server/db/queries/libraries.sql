-- name: Libraries :many
SELECT * FROM public.library WHERE "deletedAt" IS NULL ORDER BY "createdAt" ASC;
-- name: LibraryByID :one
SELECT * FROM public.library WHERE id=$1 AND "deletedAt" IS NULL;
-- name: CreateLibrary :one
INSERT INTO public.library(name,"ownerId","importPaths","exclusionPatterns") VALUES($1,$2,$3,$4) RETURNING *;
-- name: UpdateLibrary :one
UPDATE public.library SET name=COALESCE(sqlc.narg(name)::varchar,name),
"importPaths"=CASE WHEN sqlc.arg(set_paths)::boolean THEN sqlc.arg(paths)::text[] ELSE "importPaths" END,
"exclusionPatterns"=CASE WHEN sqlc.arg(set_patterns)::boolean THEN sqlc.arg(patterns)::text[] ELSE "exclusionPatterns" END
WHERE id=sqlc.arg(id)::uuid RETURNING *;
-- name: SoftDeleteLibrary :exec
UPDATE public.library SET "deletedAt"=now() WHERE id=$1;
-- 原统计只排除删除资产；hidden 不计照片/视频，但文件大小仍计入 usage。软删除 library 仍可查询统计。
-- name: LibraryStatistics :one
SELECT (count(a.id) FILTER(WHERE a.type='IMAGE' AND a.visibility!='hidden'))::bigint AS photos,
(count(a.id) FILTER(WHERE a.type='VIDEO' AND a.visibility!='hidden'))::bigint AS videos,
COALESCE(sum(e."fileSizeInByte"),0)::bigint AS usage FROM public.library l
LEFT JOIN public.asset a ON a."libraryId"=l.id AND a."deletedAt" IS NULL
LEFT JOIN public.asset_exif e ON e."assetId"=a.id WHERE l.id=$1 GROUP BY l.id;
-- 已鉴权资源的文件只允许使用数据库登记的外部原片/派生文件，不开放任意请求路径。
-- 原片按路径索引命中时无需再扫描派生文件，两条分支均要求属于外部库。
-- name: RegisteredExternalMedia :one
SELECT (EXISTS(SELECT 1 FROM public.asset a WHERE a."originalPath"=$1 AND a."isExternal" AND a."libraryId" IS NOT NULL)
OR EXISTS(SELECT 1 FROM public.asset_file f JOIN public.asset a ON a.id=f."assetId"
WHERE f.path=$1 AND a."isExternal" AND a."libraryId" IS NOT NULL))::boolean AS registered;
