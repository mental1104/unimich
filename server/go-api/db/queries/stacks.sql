-- name: OwnedStackIDs :many
SELECT id FROM stack WHERE "ownerId"=sqlc.arg(user_id) AND id=ANY(sqlc.arg(ids)::uuid[]);

-- name: SearchStackIDs :many
SELECT id FROM stack WHERE "ownerId"=sqlc.arg(user_id) AND (NOT sqlc.arg(by_primary)::boolean OR "primaryAssetId"=sqlc.narg(primary_id)::uuid);

-- name: StackByID :one
SELECT id,"primaryAssetId" FROM stack WHERE id=$1;

-- 成员与 EXIF 原为 inner lateral join，缺失 EXIF 的资源不进入堆叠 DTO，即使它的 stackId 已写入。
-- name: StackMembers :many
SELECT sqlc.embed(a),COALESCE(to_json(a."createdAt")#>>'{}','')::text AS created_text,COALESCE(to_json(a."updatedAt")#>>'{}','')::text AS updated_text,
COALESCE(to_json(a."fileCreatedAt")#>>'{}','')::text AS file_created_text,COALESCE(to_json(a."fileModifiedAt")#>>'{}','')::text AS file_modified_text,
COALESCE(to_json(a."localDateTime")#>>'{}','')::text AS local_text
FROM asset a JOIN asset_exif e ON e."assetId"=a.id
WHERE a."stackId"=$1 AND a."deletedAt" IS NULL AND a.visibility IN ('timeline','archive') ORDER BY a."fileCreatedAt" ASC;

-- name: StackTags :many
SELECT sqlc.embed(t),COALESCE(to_json(t."createdAt")#>>'{}','')::text AS created_text,COALESCE(to_json(t."updatedAt")#>>'{}','')::text AS updated_text
FROM tag t JOIN tag_asset ta ON ta."tagId"=t.id WHERE ta."assetId"=$1;

-- name: MergeCandidateStacks :many
SELECT id FROM stack WHERE "ownerId"=sqlc.arg(user_id) AND "primaryAssetId"=ANY(sqlc.arg(ids)::uuid[]);

-- 合并仅携带非回收站成员，hidden/locked 不在这里过滤；之后返回 DTO 时才应用可见性。
-- name: MergeCandidateAssets :many
SELECT id FROM asset WHERE "stackId"=ANY(sqlc.arg(stack_ids)::uuid[]) AND "deletedAt" IS NULL;

-- name: CreateStack :one
INSERT INTO stack ("ownerId","primaryAssetId") VALUES ($1,$2) RETURNING id;

-- name: AssignStackMembers :exec
UPDATE asset SET "stackId"=sqlc.arg(stack_id),"updatedAt"=sqlc.arg(updated_at) WHERE id=ANY(sqlc.arg(ids)::uuid[]);

-- name: UpdateStackPrimary :exec
UPDATE stack SET id=id,"primaryAssetId"=COALESCE(sqlc.narg(primary_id)::uuid,"primaryAssetId") WHERE id=sqlc.arg(id);

-- name: DeleteStacks :exec
DELETE FROM stack WHERE id=ANY(sqlc.arg(ids)::uuid[]);

-- name: StackMembership :one
SELECT a."stackId",s."primaryAssetId" FROM asset a LEFT JOIN stack s ON s.id=a."stackId" WHERE a.id=$1;

-- name: RemoveStackMember :exec
UPDATE asset SET "stackId"=NULL WHERE id=$1;
