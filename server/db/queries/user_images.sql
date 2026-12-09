-- name: SetUserProfileImage :one
-- 头像引用与 profileChangedAt 同条更新；已有 updatedAt trigger 保持原时间戳行为，不改用户配额或资产。
UPDATE public."user" SET "profileImagePath"=sqlc.arg(path)::varchar,"profileChangedAt"=sqlc.arg(changed_at)::timestamptz
WHERE id=sqlc.arg(id)::uuid AND "deletedAt" IS NULL RETURNING *;
