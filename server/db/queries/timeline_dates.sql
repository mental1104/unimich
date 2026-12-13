-- name: TimelineDateTotals :one
SELECT
(SELECT count(*)::integer FROM asset v WHERE v.type='VIDEO' AND v."deletedAt" IS NULL AND NOT v."isOffline") AS videos,
(SELECT count(*)::integer FROM asset v JOIN asset_exif e ON e."assetId"=v.id
 WHERE v.type='VIDEO' AND v."deletedAt" IS NULL AND NOT v."isOffline" AND e."dateTimeOriginal" IS NOT NULL) AS video_dates,
count(*)::integer AS total,
count(m."assetId")::integer AS frozen,
count(*)FILTER(WHERE t.status='completed')::integer AS completed,
count(*)FILTER(WHERE t.status='skipped')::integer AS skipped,
count(*)FILTER(WHERE t.status='completed' AND m.value->>'phase'='embedded'
  AND m.value#>>'{plan,afterChecksum}'=encode(a."contentChecksum",'hex'))::integer AS written,
count(*)FILTER(WHERE t.status='skipped' AND t."errorMessage"='TIMELINE_EXIF_PRESENT')::integer AS existing,
count(*)FILTER(WHERE t.status='skipped' AND t."errorMessage"='TIMELINE_EXIF_PROTECTED')::integer AS protected,
count(*)FILTER(WHERE t.status='skipped' AND t."errorMessage"='TIMELINE_EXIF_UNSUPPORTED')::integer AS unsupported,
count(*)FILTER(WHERE t.status='failed')::integer AS failed,
count(*)FILTER(WHERE t.status='running')::integer AS running,
count(*)FILTER(WHERE t.status='queued')::integer AS queued
FROM asset a LEFT JOIN fork_asset_task_status t ON a.id=t."assetId" AND t."taskName"='timeline-date-freeze'
LEFT JOIN asset_metadata m ON m."assetId"=a.id AND m.key='fork.timeline-date-freeze'
WHERE a.type='IMAGE' AND a."deletedAt" IS NULL AND NOT a."isOffline";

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
