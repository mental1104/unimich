-- name: TimelineDateTotals :one
WITH valid_dates AS (
 SELECT a.id FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='timeline-date-freeze'
 WHERE t.status='completed' AND t."errorMessage"='TIMELINE_DATABASE_DATE' AND a.type IN ('IMAGE','VIDEO') AND a."localDateTime" IS NOT NULL AND isfinite(a."localDateTime")
 AND a."localDateTime">='1900-01-01' AND EXISTS(
 SELECT 1 FROM asset_exif de WHERE de."assetId"=a.id AND isfinite(de."dateTimeOriginal") AND (a.type='IMAGE' OR a."fileCreatedAt"=de."dateTimeOriginal") AND
 CASE WHEN coalesce(de."timeZone",'')='' THEN true
 WHEN de."timeZone" ~ '^(UTC)?[+-]([0-9]|0[0-9]|1[0-4])(:[0-5][0-9])?$' THEN
 date_trunc('second',a."localDateTime")=date_trunc('second',de."dateTimeOriginal"+(CASE WHEN replace(de."timeZone",'UTC','') LIKE '%:%' THEN replace(de."timeZone",'UTC','') ELSE replace(de."timeZone",'UTC','')||':00' END)::interval)
 WHEN de."timeZone" IN (SELECT name FROM pg_timezone_names()) THEN date_trunc('second',a."localDateTime" AT TIME ZONE 'UTC')=date_trunc('second',de."dateTimeOriginal" AT TIME ZONE de."timeZone")
 ELSE false END)
 UNION ALL
 SELECT a.id FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='timeline-date-freeze'
 WHERE t.status='completed' AND starts_with(t."errorMessage",'TIMELINE_DISPLAY_DATE/')
 AND a.type='IMAGE' AND a."localDateTime" BETWEEN '1900-01-01' AND now()+interval '1 day'
 AND EXISTS (SELECT FROM asset_exif de WHERE de."assetId"=a.id AND de."dateTimeOriginal" BETWEEN '1900-01-01' AND now()+interval '1 day')
 AND NOT EXISTS (SELECT FROM asset_metadata fm WHERE fm."assetId"=a.id AND fm.key='fork.timeline-date-freeze' AND (fm.value->>'phase' IS DISTINCT FROM 'locked' OR fm.value->'plan' IS NOT NULL))
)
SELECT
(SELECT count(*)::integer FROM asset v WHERE v.type='VIDEO' AND v.visibility!='hidden' AND v."deletedAt" IS NULL AND NOT v."isOffline") AS videos,
(SELECT count(*)::integer FROM asset v JOIN asset_exif e ON e."assetId"=v.id
 WHERE v.type='VIDEO' AND v.visibility!='hidden' AND v."deletedAt" IS NULL AND NOT v."isOffline" AND e."dateTimeOriginal" IS NOT NULL) AS video_dates,
(SELECT count(*)::integer FROM asset h WHERE h.type='VIDEO' AND h.visibility='hidden' AND h."deletedAt" IS NULL AND NOT h."isOffline") AS hidden_videos,
count(*) FILTER (WHERE a.type='VIDEO' AND t.status='completed' AND t."errorMessage" IN ('TIMELINE_VIDEO_USER_CONFIRMED','TIMELINE_VIDEO_CONFIRMED_AFTER_ERROR'))::integer AS video_confirmed,
count(*)::integer AS total,
count(*) FILTER (WHERE a.type='VIDEO' AND t.status IN ('completed','skipped','failed'))::integer AS video_processed,
count(*) FILTER (WHERE a.type='VIDEO' AND t.status='skipped' AND t."errorMessage"='TIMELINE_VIDEO_PRESENT')::integer AS video_existing,
count(*) FILTER (WHERE a.type='VIDEO' AND t.status='skipped' AND t."errorMessage"='TIMELINE_VIDEO_MISSING')::integer AS video_missing,
count(*) FILTER (WHERE a.type='VIDEO' AND t.status='failed')::integer AS video_failed,
count(m."assetId")::integer AS frozen,
count(*)FILTER(WHERE t.status='completed')::integer AS completed,
count(*)FILTER(WHERE t.status='skipped')::integer AS skipped,
count(*)FILTER(WHERE a.type='IMAGE' AND t.status='completed' AND m.value->>'phase'='embedded'
  AND m.value#>>'{plan,afterChecksum}'=encode(a."contentChecksum",'hex'))::integer AS written,
count(*)FILTER(WHERE a.type='IMAGE' AND t.status='skipped' AND t."errorMessage"='TIMELINE_EXIF_PRESENT')::integer AS existing,
count(*)FILTER(WHERE t.status='skipped' AND t."errorMessage" IN ('TIMELINE_EXIF_PROTECTED','TIMELINE_SHARED_DATE'))::integer AS protected,
count(*) FILTER(WHERE t.status='skipped' AND t."errorMessage"='TIMELINE_SHARED_DATE' AND EXISTS (
 SELECT FROM asset s JOIN asset_metadata sm ON sm."assetId"=s.id AND sm.key='fork.timeline-date-freeze'
 JOIN asset_exif se ON se."assetId"=s.id JOIN asset_exif ae ON ae."assetId"=a.id
 JOIN fork_iphone_source_snapshot p ON p."sourceId"=s.id AND p.checksum=a."contentChecksum"
 WHERE s.id=a."backupSourceId" AND s."originalPath"=a."originalPath" AND s."ownerId"=a."ownerId"
 AND s."libraryId"=a."libraryId" AND s."deletedAt" IS NULL AND NOT s."isOffline"
 AND se."dateTimeOriginal"=ae."dateTimeOriginal" AND s."localDateTime"=a."localDateTime"
 AND ((sm.value->>'phase'='embedded' AND sm.value#>>'{plan,afterChecksum}'=encode(s."contentChecksum",'hex')
 AND sm.value#>>'{plan,beforeChecksum}'=encode(a."contentChecksum",'hex')
 AND sm.value->'plan'->'shared'->>(a.id::text)=encode(a."backupChecksum",'hex')||':'||encode(sha256(a."backupMetadata"),'hex'))
 OR (sm.value->>'phase'='locked' AND s."contentChecksum"=a."contentChecksum"
 AND sm.value#>>'{verifiedShared,checksum}'=encode(a."contentChecksum",'hex')
 AND sm.value->'verifiedShared'->'members'->>(a.id::text)=encode(a."backupChecksum",'hex')||':'||encode(sha256(a."backupMetadata"),'hex')))))::integer AS linked,
count(*)FILTER(WHERE t.status='skipped' AND t."errorMessage"='TIMELINE_EXIF_UNSUPPORTED')::integer AS unsupported,
count(*) FILTER(WHERE a.type='IMAGE' AND a.id IN (SELECT id FROM valid_dates))::integer AS database_only,
count(*) FILTER(WHERE a.type='VIDEO' AND a.id IN (SELECT id FROM valid_dates))::integer AS video_database_only,
count(*)FILTER(WHERE t.status='failed')::integer AS failed,
count(*)FILTER(WHERE t.status='running')::integer AS running,
count(*)FILTER(WHERE t.status='queued')::integer AS queued
FROM asset a LEFT JOIN fork_asset_task_status t ON a.id=t."assetId" AND t."taskName"='timeline-date-freeze'
LEFT JOIN asset_metadata m ON m."assetId"=a.id AND m.key='fork.timeline-date-freeze'
WHERE a.visibility!='hidden' AND a.type IN ('IMAGE','VIDEO') AND a."deletedAt" IS NULL AND NOT a."isOffline";

-- name: TimelineDateImage :one
SELECT EXISTS(SELECT 1 FROM asset WHERE id=$1 AND type IN ('IMAGE','VIDEO') AND "deletedAt" IS NULL AND "isOffline"=false);

-- name: FailedTimelineDates :many
SELECT "assetId" FROM fork_asset_task_status t JOIN asset a ON a.id=t."assetId" WHERE a.visibility!='hidden' AND a.type IN ('IMAGE','VIDEO') AND a."deletedAt" IS NULL AND NOT a."isOffline" AND t."taskName"='timeline-date-freeze' AND t.status='failed' LIMIT 100;

-- name: DiscoverTimelineDates :many
SELECT a.id,COALESCE(t.status,'')::text AS task_status
FROM asset a JOIN asset_job_status j ON j."assetId"=a.id
LEFT JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='timeline-date-freeze'
WHERE a.type IN ('IMAGE','VIDEO') AND a."deletedAt" IS NULL AND a."isOffline"=false
AND j."metadataExtractedAt" IS NOT NULL
AND(t."assetId" IS NULL OR t.status IN('queued','running'))
AND(sqlc.arg(backfill)::boolean OR a."createdAt">=sqlc.arg(activated_at)::timestamptz)
ORDER BY a."createdAt" DESC,a.id LIMIT sqlc.arg(budget)::integer;

-- name: StartTimelineTask :execrows
-- 已由用户确认的存量视频即使还留有排队消息，也不再打开原片。显式重新排队会重置终态。
INSERT INTO public.fork_asset_task_status("assetId","taskName",status,attempts,"startedAt")
VALUES(sqlc.arg(asset_id),'timeline-date-freeze','running',1,now())
ON CONFLICT("assetId","taskName") DO UPDATE SET status='running',
 attempts=fork_asset_task_status.attempts+1,"startedAt"=now(),
 "completedAt"=NULL,"failedAt"=NULL,"errorMessage"=NULL,"updatedAt"=now()
WHERE NOT (fork_asset_task_status.status='completed' AND COALESCE(fork_asset_task_status."errorMessage",'') IN ('TIMELINE_VIDEO_USER_CONFIRMED','TIMELINE_VIDEO_CONFIRMED_AFTER_ERROR'));

-- name: FinishTimelineDatabaseDate :execrows
-- 仅用于不支持写入的图片或容器实测无日期的视频。详情有时区时须与时间线同秒，否则沿用 localDateTime。
UPDATE fork_asset_task_status t SET status='completed',"completedAt"=now(),"failedAt"=NULL,"updatedAt"=now(),"errorMessage"='TIMELINE_DATABASE_DATE'
FROM asset a WHERE a.id=t."assetId" AND a.id=$1 AND t."taskName"='timeline-date-freeze' AND t.status='running'
 AND a."deletedAt" IS NULL AND NOT a."isOffline" AND a.type IN ('IMAGE','VIDEO') AND a."localDateTime" IS NOT NULL AND isfinite(a."localDateTime")
 AND a."localDateTime">='1900-01-01' AND EXISTS(
 SELECT 1 FROM asset_exif de WHERE de."assetId"=a.id AND isfinite(de."dateTimeOriginal") AND (a.type='IMAGE' OR a."fileCreatedAt"=de."dateTimeOriginal") AND
 CASE WHEN coalesce(de."timeZone",'')='' THEN true
 WHEN de."timeZone" ~ '^(UTC)?[+-]([0-9]|0[0-9]|1[0-4])(:[0-5][0-9])?$' THEN
 date_trunc('second',a."localDateTime")=date_trunc('second',de."dateTimeOriginal"+(CASE WHEN replace(de."timeZone",'UTC','') LIKE '%:%' THEN replace(de."timeZone",'UTC','') ELSE replace(de."timeZone",'UTC','')||':00' END)::interval)
 WHEN de."timeZone" IN (SELECT name FROM pg_timezone_names()) THEN date_trunc('second',a."localDateTime" AT TIME ZONE 'UTC')=date_trunc('second',de."dateTimeOriginal" AT TIME ZONE de."timeZone")
 ELSE false END);

-- name: FinishTimelineDisplayDate :execrows
-- 仅对已识别的只读障碍接受图库展示日期，保留原因。写入中断、内容变更和 I/O 异常仍需单独核验。
UPDATE fork_asset_task_status t SET status='completed',"completedAt"=now(),"failedAt"=NULL,"updatedAt"=now(),
 "errorMessage"='TIMELINE_DISPLAY_DATE/' || sqlc.arg(reason)::text
FROM asset a WHERE a.id=t."assetId" AND a.id=sqlc.arg(asset_id) AND t."taskName"='timeline-date-freeze' AND (
   (NOT sqlc.arg(recheck)::boolean AND t.status='running') OR
   (sqlc.arg(recheck)::boolean AND t.status='skipped' AND t."errorMessage"='TIMELINE_EXIF_PROTECTED'
    AND sqlc.arg(reason)::text=t."errorMessage" AND a.visibility!='hidden'
    AND EXISTS (SELECT FROM asset_job_status j WHERE j."assetId"=a.id AND j."metadataExtractedAt" IS NOT NULL)))
 AND sqlc.arg(reason)::text IN ('TIMELINE_EXIF_PROTECTED','TIMELINE_METADATA_WARNING','TIMELINE_INVALID_ORIGINAL_DATE')
 AND a."deletedAt" IS NULL AND NOT a."isOffline" AND a.type='IMAGE' AND a."localDateTime" BETWEEN '1900-01-01' AND now()+interval '1 day'
 AND EXISTS (SELECT FROM asset_exif de WHERE de."assetId"=a.id AND de."dateTimeOriginal" BETWEEN '1900-01-01' AND now()+interval '1 day')
 AND NOT EXISTS (SELECT FROM asset_metadata fm WHERE fm."assetId"=a.id AND fm.key='fork.timeline-date-freeze' AND (fm.value->>'phase' IS DISTINCT FROM 'locked' OR fm.value->'plan' IS NOT NULL));
