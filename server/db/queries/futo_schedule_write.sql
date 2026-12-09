-- name: CreateFutoSchedule :exec
INSERT INTO futo_backups_schedule(id,name,paused,cron,ordering)VALUES($1,$2,$3,$4,$5);

-- name: PatchFutoSchedule :exec
UPDATE futo_backups_schedule SET
 name=CASE WHEN sqlc.arg(has_name)::boolean THEN sqlc.arg(name)::text ELSE name END,
 paused=CASE WHEN sqlc.arg(has_paused)::boolean THEN sqlc.arg(paused)::boolean ELSE paused END,
 cron=CASE WHEN sqlc.arg(has_cron)::boolean THEN sqlc.arg(cron)::text ELSE cron END,
 ordering=CASE WHEN sqlc.arg(has_ordering)::boolean THEN sqlc.arg(ordering)::uuid[] ELSE ordering END
WHERE id=sqlc.arg(id);

-- name: ListFutoScheduleRepositoryIds :many
SELECT "repositoryId" FROM futo_backups_repository_schedule WHERE "scheduleId"=$1;

-- name: LinkFutoScheduleRepository :exec
INSERT INTO futo_backups_repository_schedule("scheduleId","repositoryId")VALUES($1,$2);

-- name: UnlinkFutoScheduleRepository :exec
DELETE FROM futo_backups_repository_schedule WHERE "scheduleId"=$1 AND "repositoryId"=$2;

-- name: DeleteFutoSchedule :exec
DELETE FROM futo_backups_schedule WHERE id=$1;

-- name: MarkFutoScheduleRun :exec
UPDATE futo_backups_schedule SET
 "lastRun"=CASE WHEN NOT sqlc.arg(finished)::boolean THEN sqlc.arg(at)::timestamptz ELSE "lastRun" END,
 "lastFinished"=CASE WHEN sqlc.arg(finished)::boolean THEN sqlc.arg(at)::timestamptz ELSE "lastFinished" END
WHERE id=sqlc.arg(id);

-- name: ListActiveFutoBackupRepositories :many
SELECT "repositoryId" FROM futo_backups_jobs WHERE name='repository-backup' AND status IN('queued','running');

-- name: QueueFutoScheduleBackup :one
INSERT INTO futo_backups_jobs(id,name,data,"repositoryId",status,"logFilePath")VALUES(sqlc.arg(id),'repository-backup',jsonb_build_object('repositoryId',sqlc.arg(repository_id)::text),sqlc.arg(repository_id),'queued',sqlc.arg(log_path))RETURNING *;

-- name: CountActiveFutoScheduleJobs :one
SELECT count(*) FROM futo_backups_jobs WHERE id=ANY($1::uuid[])AND status IN('queued','running');
