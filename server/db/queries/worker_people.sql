-- 原 WHERE 作用于 LEFT JOIN 之后：只有隐藏/已删除面孔的组不因 NOT EXISTS 有效面孔就被删除。
-- name: WorkerPeopleWithoutFaces :many
SELECT p."personGroupId" FROM public.person p
LEFT JOIN public.asset_face f ON f."personGroupId" = p."personGroupId"
WHERE f."deletedAt" IS NULL AND (f."isVisible" IS NULL OR f."isVisible" = true)
GROUP BY p."ownerId",p."personGroupId" HAVING count(f."assetId") = 0;

-- 原后台清理不按 owner 限制，删除全部共享版本并返回其登记的派生图；不能复用 API 的单 owner 删除。
-- name: DeleteWorkerPersonVersions :many
DELETE FROM public.person WHERE "personGroupId" = ANY(sqlc.arg(groups)::uuid[])
RETURNING "ownerId","personGroupId","thumbnailPath";

-- name: DeleteWorkerEmptyPersonGroups :execrows
DELETE FROM public.person_group g WHERE NOT EXISTS (SELECT 1 FROM public.person p WHERE p."personGroupId"=g.id);

-- 原语义保留软删除用户的聚类引用，不额外过滤 deletedAt。
-- name: DeleteWorkerOrphanedClusterGroups :execrows
DELETE FROM public.cluster_group g WHERE NOT EXISTS (SELECT 1 FROM public."user" u WHERE u."clusterGroupId"=g.id);
