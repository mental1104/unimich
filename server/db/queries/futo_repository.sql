-- name: ReadFutoBackend :one
SELECT id,configuration FROM futo_backups_backends WHERE id=$1;

-- name: ListFutoRepositories :many
SELECT * FROM futo_backups_repositories;

-- name: ReadFutoRepository :one
SELECT * FROM futo_backups_repositories WHERE id=$1;

-- name: CreateFutoRepository :exec
INSERT INTO futo_backups_repositories(id,"remoteId","backendId",name,"retentionPolicy","siteCode","storageClusterCode") VALUES($1,$2,$3,$4,$5,$6,$7);

-- name: UpdateFutoRepository :exec
UPDATE futo_backups_repositories SET name=$2,"siteCode"=$3,"storageClusterCode"=$4,"retentionPolicy"=CASE WHEN sqlc.arg(retention_present)::boolean THEN sqlc.narg(retention)::jsonb ELSE "retentionPolicy" END WHERE id=$1;

-- name: ListFutoRepositoryPaths :many
SELECT "repositoryId",path FROM futo_backups_repository_path;

-- name: AddFutoRepositoryPath :exec
INSERT INTO futo_backups_repository_path("repositoryId",path)VALUES($1,$2);

-- name: DeleteFutoRepositoryPath :exec
DELETE FROM futo_backups_repository_path WHERE "repositoryId"=$1 AND path=$2;

-- name: ListFutoRepositoryMetrics :many
SELECT "repositoryId","sizeBytes","lastBackup","lastBackupStatus","lastBackupDuration" FROM futo_backups_local_metrics;

-- name: ReadFutoLocalRepositoryMetric :one
SELECT "repositoryId","sizeBytes","lastBackup","lastBackupStatus","lastBackupDuration" FROM futo_backups_local_metrics WHERE "repositoryId"=$1;

-- name: ReadFutoLocalRepositoryPaths :many
SELECT path FROM futo_backups_repository_path WHERE "repositoryId"=$1;

-- name: ReadFutoMasterKey :one
SELECT value FROM futo_backups_config WHERE key='encryption-key';

-- name: ReconfigureFutoRepository :exec
UPDATE futo_backups_repositories SET "remoteId"=$2,"backendId"=$3,name=$4,"siteCode"=$5,"storageClusterCode"=$6 WHERE id=$1;

-- name: DeleteFutoRepositoryJobs :exec
DELETE FROM futo_backups_jobs WHERE "repositoryId"=$1;

-- name: DeleteFutoRepository :exec
DELETE FROM futo_backups_repositories WHERE id=$1;
