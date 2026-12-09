-- name: ReadFutoThrottle :one
SELECT value FROM futo_backups_config WHERE key = 'throttle';

-- name: WriteFutoThrottle :exec
INSERT INTO futo_backups_config (key,value) VALUES ('throttle',$1)
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value;

-- name: ReadFutoConnectionsOverride :one
SELECT value FROM futo_backups_config WHERE key = 'restic-o-rest-connections';

-- name: WriteFutoConnectionsOverride :exec
INSERT INTO futo_backups_config (key,value) VALUES ('restic-o-rest-connections',$1)
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value;

-- name: DeleteFutoConnectionsOverride :exec
DELETE FROM futo_backups_config WHERE key = 'restic-o-rest-connections';

-- name: ListFutoRepositoryPlacements :many
SELECT "siteCode", "storageClusterCode" FROM futo_backups_repositories;
