-- name: ListFutoBackends :many
SELECT id,configuration FROM futo_backups_backends;

-- name: CreateFutoLocalBackend :one
INSERT INTO futo_backups_backends(configuration)
VALUES(jsonb_build_object('type','local','path',sqlc.arg(path)::text))
RETURNING id,configuration;

-- name: ReadFutoTelemetryBackend :one
SELECT configuration FROM futo_backups_backends
WHERE id='d0368cdd-39ae-40e1-91d6-d81815c65c7e'
AND EXISTS(SELECT 1 FROM futo_backups_config WHERE key='telemetry');

-- name: ReadFutoForcedTelemetryBackend :one
SELECT configuration FROM futo_backups_backends
WHERE id='d0368cdd-39ae-40e1-91d6-d81815c65c7e';
