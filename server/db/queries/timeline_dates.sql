-- name: TimelineDateTotals :one
SELECT
(SELECT count(*)::integer FROM asset WHERE type='IMAGE' AND "deletedAt" IS NULL AND "isOffline"=false) AS total,
(SELECT count(*)::integer FROM asset_metadata m JOIN asset a ON a.id=m."assetId" WHERE a.type='IMAGE' AND a."deletedAt" IS NULL AND NOT a."isOffline" AND m.key='fork.timeline-date-freeze') AS frozen,
count(*)FILTER(WHERE t.status='completed')::integer AS completed,
count(*)FILTER(WHERE t.status='skipped')::integer AS skipped,
count(*)FILTER(WHERE t.status='failed')::integer AS failed,
count(*)FILTER(WHERE t.status='running')::integer AS running,
count(*)FILTER(WHERE t.status='queued')::integer AS queued
FROM fork_asset_task_status t JOIN asset a ON a.id=t."assetId" WHERE a.type='IMAGE' AND a."deletedAt" IS NULL AND NOT a."isOffline" AND t."taskName"='timeline-date-freeze';

-- name: TimelineDateImage :one
SELECT EXISTS(SELECT 1 FROM asset WHERE id=$1 AND type='IMAGE' AND "deletedAt" IS NULL AND "isOffline"=false);

-- name: FailedTimelineDates :many
SELECT "assetId" FROM fork_asset_task_status t JOIN asset a ON a.id=t."assetId" WHERE a.type='IMAGE' AND a."deletedAt" IS NULL AND NOT a."isOffline" AND t."taskName"='timeline-date-freeze' AND t.status='failed' LIMIT 100;

-- name: DiscoverTimelineDates :many
SELECT a.id,COALESCE(t.status,'')::text AS task_status
FROM asset a JOIN asset_job_status j ON j."assetId"=a.id
LEFT JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='timeline-date-freeze'
WHERE a.type='IMAGE' AND a."deletedAt" IS NULL AND a."isOffline"=false
AND j."metadataExtractedAt" IS NOT NULL
AND(t."assetId" IS NULL OR t.status IN('queued','running'))
AND(sqlc.arg(backfill)::boolean OR a."createdAt">=sqlc.arg(activated_at)::timestamptz)
ORDER BY a."createdAt" DESC,a.id LIMIT sqlc.arg(budget)::integer;
