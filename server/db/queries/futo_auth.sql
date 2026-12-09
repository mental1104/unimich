-- name: UpsertFutoCloudBackend :exec
-- 复用固定云身份，替换本条配置；原流程不把仓库 adoption 与本次保存合并为事务。
INSERT INTO futo_backups_backends(id,configuration)
VALUES('d0368cdd-39ae-40e1-91d6-d81815c65c7e',sqlc.arg(configuration)::jsonb)
ON CONFLICT(id) DO UPDATE SET configuration=excluded.configuration;

-- name: ReadFutoSessionSecret :one
SELECT value FROM futo_backups_config WHERE key='session-secret';
