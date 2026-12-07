-- name: ReadFutoStatusSchedule :one
SELECT s.id,s.name,s.paused,s.cron,s."lastRun",s."lastFinished",
 ARRAY(SELECT rs."repositoryId" FROM futo_backups_repository_schedule rs WHERE rs."scheduleId"=s.id ORDER BY array_position(s.ordering,rs."repositoryId"))::uuid[] AS repositories
FROM futo_backups_schedule s WHERE s.id=$1;

-- name: ReadFutoActiveBackupJob :one
SELECT * FROM futo_backups_jobs WHERE "repositoryId"=$1 AND name='repository-backup' AND status IN('queued','running') ORDER BY sequence LIMIT 1;

-- name: ReadFutoLatestBackupJob :one
SELECT * FROM futo_backups_jobs WHERE "repositoryId"=$1 AND name='repository-backup' ORDER BY "queuedAt" DESC,sequence DESC LIMIT 1;

-- name: HasFutoDumpWarning :one
SELECT EXISTS(SELECT 1 FROM futo_backups_config WHERE key='ignored-immich-database-dump-warning');
