-- 合并加载全部 owner 版本，自动合并其他用户时保留原查询顺序及冲突跳过规则。
-- name: MergePeopleVersions :many
SELECT * FROM person WHERE "personGroupId"=ANY($1::uuid[]);

-- 此查询与面孔重分配一起由适配器事务提交，保持原 updateGroupId 边界。
-- name: ChangePersonGroup :one
UPDATE person SET "personGroupId"=$3 WHERE "ownerId"=$1 AND "personGroupId"=$2 RETURNING *;

-- name: ReassignPersonFaces :exec
UPDATE asset_face f SET "personGroupId"=sqlc.arg(target)::uuid FROM asset a
 WHERE a.id=f."assetId" AND a."ownerId"=sqlc.arg(owner)::uuid AND f."personGroupId"=sqlc.arg(source)::uuid;
