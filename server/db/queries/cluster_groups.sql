-- name: ClusterAccess :one
SELECT EXISTS(SELECT 1 FROM "user" WHERE id=sqlc.arg(viewer)::uuid AND "clusterGroupId"=sqlc.arg(group_id)::uuid)
 OR (sqlc.arg(invited)::boolean AND EXISTS(SELECT 1 FROM cluster_group_request WHERE "userId"=sqlc.arg(viewer)::uuid AND "clusterGroupId"=sqlc.arg(group_id)::uuid)) AS allowed;

-- name: ClusterRequestAccess :one
SELECT EXISTS(SELECT 1 FROM cluster_group_request r WHERE r.id=sqlc.arg(id)::uuid AND
 (r."userId"=sqlc.arg(viewer)::uuid OR (sqlc.arg(member)::boolean AND EXISTS(SELECT 1 FROM "user" u WHERE u.id=sqlc.arg(viewer)::uuid AND u."clusterGroupId"=r."clusterGroupId")))) AS allowed;

-- name: ClusterRequests :many
SELECT * FROM cluster_group_request WHERE (sqlc.narg(user_id)::uuid IS NULL OR "userId"=sqlc.narg(user_id)::uuid)
 AND (sqlc.narg(group_id)::uuid IS NULL OR "clusterGroupId"=sqlc.narg(group_id)::uuid) ORDER BY "createdAt" ASC;

-- name: ReadClusterRequest :one
SELECT * FROM cluster_group_request WHERE id=$1;

-- name: UpsertClusterRequest :one
INSERT INTO cluster_group_request("clusterGroupId","userId") VALUES($1,$2)
 ON CONFLICT("clusterGroupId","userId") DO UPDATE SET "clusterGroupId"=excluded."clusterGroupId"
 RETURNING *, (xmax=0)::boolean AS inserted;

-- name: DeleteClusterRequest :exec
DELETE FROM cluster_group_request WHERE id=$1;

-- name: ClusterUsers :many
SELECT * FROM "user" WHERE "clusterGroupId"=$1 AND "deletedAt" IS NULL ORDER BY (id=$2) DESC,name ASC;

-- name: ClusterUser :one
SELECT * FROM "user" WHERE id=$1 AND "deletedAt" IS NULL;

-- name: ClusterOtherMembers :one
SELECT EXISTS(SELECT 1 FROM "user" WHERE "clusterGroupId"=$1 AND id!=$2 AND "deletedAt" IS NULL)::boolean;

-- name: NewClusterGroup :one
INSERT INTO cluster_group DEFAULT VALUES RETURNING id;

-- name: MoveUserCluster :exec
UPDATE "user" SET "clusterGroupId"=$2 WHERE id=$1;

-- 与原 reassignCluster 一样，只有无人共享的人物组保留 ID；所有迁移查询由适配器放入一个事务。
-- name: MoveExclusivePersonGroups :exec
UPDATE person_group g SET "clusterGroupId"=sqlc.arg(new_cluster)::uuid
 WHERE EXISTS(SELECT 1 FROM person p WHERE p."personGroupId"=g.id AND p."ownerId"=sqlc.arg(owner)::uuid)
 AND NOT EXISTS(SELECT 1 FROM person p WHERE p."personGroupId"=g.id AND p."ownerId"!=sqlc.arg(owner)::uuid);

-- MATERIALIZED 保证每个旧 ID 只生成一个新 ID，人物和面孔随后复用同一映射。
-- name: SplitSharedPersonGroups :many
WITH shared AS (
 SELECT DISTINCT p."personGroupId" AS old_id FROM person p WHERE p."ownerId"=sqlc.arg(owner)::uuid
 AND EXISTS(SELECT 1 FROM person o WHERE o."personGroupId"=p."personGroupId" AND o."ownerId"!=p."ownerId")
), mapping AS MATERIALIZED (SELECT old_id,uuid_generate_v4() AS new_id FROM shared),
created AS (INSERT INTO person_group(id,"clusterGroupId") SELECT new_id,sqlc.arg(new_cluster)::uuid FROM mapping)
SELECT old_id,new_id::uuid AS new_id FROM mapping;

-- name: MovePersonVersions :exec
UPDATE person p SET "personGroupId"=m.new_id FROM (SELECT unnest(sqlc.arg(old_ids)::uuid[]) AS old_id,unnest(sqlc.arg(new_ids)::uuid[]) AS new_id) AS m
 WHERE p."personGroupId"=m.old_id AND p."ownerId"=sqlc.arg(owner)::uuid;

-- 面孔归属依据资产真实 owner，而不是共享人物版本；绝不搬动其他用户的面孔。
-- name: MoveOwnedFaces :exec
UPDATE asset_face f SET "personGroupId"=m.new_id FROM (SELECT unnest(sqlc.arg(old_ids)::uuid[]) AS old_id,unnest(sqlc.arg(new_ids)::uuid[]) AS new_id) AS m
 WHERE f."personGroupId"=m.old_id AND EXISTS(SELECT 1 FROM asset a WHERE a.id=f."assetId" AND a."ownerId"=sqlc.arg(owner)::uuid);
