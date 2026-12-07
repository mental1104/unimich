-- 原列表仅返回管理资料，不加载或暴露公钥/认证器秘密材料。
-- name: ListPasskeys :many
SELECT id,"userId",name,"createdAt","updatedAt","usedAt" FROM passkey
WHERE "userId"=sqlc.arg(owner_id)::uuid AND (sqlc.narg(id)::uuid IS NULL OR id=sqlc.narg(id)::uuid)
ORDER BY "createdAt" DESC;

-- name: ReadPasskey :one
SELECT id,"userId",name,"createdAt","updatedAt","usedAt" FROM passkey WHERE id=$1;

-- name: RenamePasskey :one
UPDATE passkey SET name=$2 WHERE id=$1 RETURNING id,"userId",name,"createdAt","updatedAt","usedAt";

-- name: DeletePasskey :exec
DELETE FROM passkey WHERE id=$1;
