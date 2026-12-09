-- name: OwnedTagIDs :many
SELECT id FROM tag WHERE "userId"=sqlc.arg(user_id) AND id=ANY(sqlc.arg(ids)::uuid[]);

-- name: TagByID :one
SELECT * FROM tag WHERE id=$1;

-- name: TagByValue :one
SELECT * FROM tag WHERE "userId"=$1 AND value=$2;

-- name: AllUserTags :many
SELECT * FROM tag WHERE "userId"=$1 ORDER BY value;

-- 创建/复用标签和闭包须在同一语句；沿用原自环及祖先关系的冲突忽略，不重建原有闭包。
-- name: CreateTag :one
WITH created_tag AS (
 INSERT INTO tag ("userId",value,"parentId",color) VALUES (sqlc.arg(user_id),sqlc.arg(value),sqlc.narg(parent_id),sqlc.narg(color)) RETURNING *
), closures AS (
 INSERT INTO tag_closure (id_ancestor,id_descendant)
 SELECT id,id FROM created_tag
 UNION ALL SELECT c.id_ancestor,t.id FROM created_tag t JOIN tag_closure c ON c.id_descendant=t."parentId"
 ON CONFLICT DO NOTHING
) SELECT * FROM created_tag;

-- name: UpsertTagValue :one
WITH created_tag AS (
 INSERT INTO tag ("userId",value,"parentId") VALUES (sqlc.arg(user_id),sqlc.arg(value),sqlc.narg(parent_id))
 ON CONFLICT ("userId",value) DO UPDATE SET "parentId"=EXCLUDED."parentId" RETURNING *
), closures AS (
 INSERT INTO tag_closure (id_ancestor,id_descendant)
 SELECT id,id FROM created_tag
 UNION ALL SELECT c.id_ancestor,t.id FROM created_tag t JOIN tag_closure c ON c.id_descendant=t."parentId"
 ON CONFLICT DO NOTHING
) SELECT * FROM created_tag;

-- name: UpdateTag :one
UPDATE tag SET value=sqlc.arg(value),color=CASE WHEN sqlc.arg(set_color)::boolean THEN sqlc.narg(color)::varchar ELSE color END WHERE id=sqlc.arg(id) RETURNING *;

-- 后代值以父链和原叶名称递归重建；与根修改共用事务，唯一值冲突使整个重命名回滚。
-- name: RenameTagDescendants :exec
WITH RECURSIVE descendants(id,value) AS (
 SELECT t.id,sqlc.arg(value)::text||'/'||regexp_replace(t.value,'^.*/','') FROM tag t WHERE t."parentId"=sqlc.arg(id)::uuid
 UNION ALL SELECT t.id,p.value||'/'||regexp_replace(t.value,'^.*/','') FROM tag t JOIN descendants p ON p.id=t."parentId"
) UPDATE tag SET value=d.value FROM descendants d WHERE tag.id=d.id;

-- name: DeleteTag :exec
DELETE FROM tag WHERE id=$1;

-- name: DescendantTagAssets :many
SELECT DISTINCT a."assetId" FROM tag_closure c JOIN tag_asset a ON a."tagId"=c.id_descendant WHERE c.id_ancestor=$1;

-- name: AttachedTagAssets :many
SELECT "assetId" FROM tag_asset WHERE "tagId"=sqlc.arg(id) AND "assetId"=ANY(sqlc.arg(ids)::uuid[]);

-- name: AddTagAssets :exec
INSERT INTO tag_asset ("tagId","assetId") SELECT sqlc.arg(id)::uuid,unnest(sqlc.arg(ids)::uuid[]);

-- name: BulkTagAssets :many
INSERT INTO tag_asset ("tagId","assetId") SELECT t.id,a.id FROM unnest(sqlc.arg(tag_ids)::uuid[]) t(id) CROSS JOIN unnest(sqlc.arg(asset_ids)::uuid[]) a(id)
ON CONFLICT DO NOTHING RETURNING "assetId";

-- name: RemoveTagAssets :exec
DELETE FROM tag_asset WHERE "tagId"=sqlc.arg(id) AND "assetId"=ANY(sqlc.arg(ids)::uuid[]);

-- 实际标签完整路径写入 EXIF，旁车 worker 成功后才释放 tags 锁；不存在资产不伪造 EXIF 行。
-- name: RefreshAssetTags :execrows
INSERT INTO asset_exif ("assetId",tags,"lockedProperties")
SELECT a.id,ARRAY(SELECT t.value FROM tag t JOIN tag_asset ta ON ta."tagId"=t.id WHERE ta."assetId"=a.id),'{tags}'::varchar[]
FROM asset a WHERE a.id=sqlc.arg(id)
ON CONFLICT ("assetId") DO UPDATE SET tags=EXCLUDED.tags,"lockedProperties"=NULLIF(ARRAY(SELECT DISTINCT unnest(asset_exif."lockedProperties"||'{tags}'::varchar[])),'{}'::varchar[]);
