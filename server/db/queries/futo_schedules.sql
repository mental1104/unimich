-- name: ListFutoSchedules :many
-- 与原 getAll 一致不对计划排序，只对各计划内的仓库按 ordering 排序。
SELECT s.id,s.name,s.paused,s.cron,s."lastRun",s."lastFinished",
 ARRAY(SELECT rs."repositoryId" FROM futo_backups_repository_schedule rs WHERE rs."scheduleId"=s.id ORDER BY array_position(s.ordering,rs."repositoryId"))::uuid[] AS repositories
FROM futo_backups_schedule s;

-- name: EnsureFutoScheduleIdentity :exec
INSERT INTO futo_backups_config(key,value) VALUES('installation-id',jsonb_build_object('id',sqlc.arg(installation_id)::text)) ON CONFLICT(key)DO NOTHING;

-- name: ReadFutoScheduleIdentity :one
SELECT value FROM futo_backups_config WHERE key='installation-id';
