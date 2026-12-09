-- name: RestoreTryLock :one
SELECT pg_try_advisory_lock(621);

-- name: RestoreTryCoordinatorLock :one
-- 在 postgres 目录库按目标数据库名持锁，允许旧集群备份重建目标库时仍保持恢复互斥。
SELECT pg_try_advisory_lock(hashtextextended('unimich:database-restore:' || sqlc.arg(database_name)::text, 621));

-- name: RestoreUnlock :exec
SELECT pg_advisory_unlock(621);

-- name: RestorePostgresVersion :one
SELECT current_setting('server_version')::text;

-- name: RestoreMigrationNames :many
SELECT name FROM kysely_migrations ORDER BY name;
