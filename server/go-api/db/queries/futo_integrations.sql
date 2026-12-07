-- name: ReadFutoImmichIntegration :one
SELECT "repositoryId", "scheduleId", configuration FROM futo_backups_integrations_immich_config LIMIT 1;

-- name: IgnoreFutoDatabaseDumpWarning :exec
INSERT INTO futo_backups_config(key,value) VALUES ('ignored-immich-database-dump-warning','{"isIgnored":true}'::jsonb)
ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value;

-- name: DeleteOtherFutoImmichIntegrations :exec
DELETE FROM futo_backups_integrations_immich_config WHERE "repositoryId"<>$1;

-- name: SaveFutoImmichIntegration :exec
INSERT INTO futo_backups_integrations_immich_config("repositoryId","scheduleId",configuration)VALUES($1,$2,$3)
ON CONFLICT("repositoryId")DO UPDATE SET "scheduleId"=excluded."scheduleId",configuration=excluded.configuration;
