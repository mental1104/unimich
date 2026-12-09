-- name: IntegritySummary :many
-- 汇总所有账号的报告；仅由 maintenance 管理员入口调用。
SELECT type,count(*)::bigint AS count FROM integrity_report GROUP BY type;

-- name: IntegrityPage :many
-- cursor 直接以 uuid 参数绑定；即使空表，也保留原无效 UUID 参数错误。
SELECT * FROM integrity_report WHERE type=sqlc.arg(report_type)
AND (sqlc.narg(cursor)::uuid IS NULL OR id<=sqlc.narg(cursor)::uuid)
ORDER BY id DESC LIMIT sqlc.arg(row_limit)::bigint;

-- name: IntegrityByID :one
SELECT * FROM integrity_report WHERE id=$1;

-- name: DeleteIntegrityReport :exec
DELETE FROM integrity_report WHERE id=$1;

-- name: TrashIntegrityAsset :exec
-- 管理员报告已确定精确资产，不施加当前用户所有权；保留原 deletedAt/status 更新。
UPDATE asset SET "deletedAt"=now(),status='trashed' WHERE id=$1;

-- name: IntegrityPathTracked :one
-- 重查原片、派生文件及人物缩略图；任何一类仍引用时均禁止 unlink。
SELECT EXISTS(SELECT 1 FROM asset WHERE "originalPath"=$1
UNION SELECT 1 FROM asset_file WHERE path=$1
UNION SELECT 1 FROM person WHERE "thumbnailPath"=$1);
