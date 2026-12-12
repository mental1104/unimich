-- name: LockPipelineBackfill :one
-- 多个 worker 共享维护租约。只让一个发现器在本事务内检查并派发。
SELECT pg_try_advisory_xact_lock(hashtextextended('unimich:pipeline-backfill',0))::boolean;

-- name: PipelineBackfill :many
-- 每轮只查一个阶段。留出正常上传和事件派发的时间，不重放失败、跳过或在途任务。
-- 旧 queued 必须没有实际尝试且队列已排空，才允许恢复中断的首次投递。
SELECT a.id,a."ownerId",a.type
FROM asset a
LEFT JOIN asset_exif ex ON ex."assetId"=a.id
LEFT JOIN asset_job_status j ON j."assetId"=a.id
LEFT JOIN fork_asset_task_status s ON s."assetId"=a.id AND s."taskName"=sqlc.arg(stage)::text
WHERE a.id > sqlc.arg(after_id)::uuid AND a.id <= sqlc.arg(through_id)::uuid AND a."deletedAt" IS NULL AND NOT a."isOffline"
 AND a."updatedAt" < now() - interval '2 minutes'
 AND a.visibility != 'hidden'
 AND (s."assetId" IS NULL OR (s.status='queued' AND s.attempts=0 AND s."updatedAt"<now()-interval '30 minutes'))
 AND NOT EXISTS(SELECT 1 FROM fork_photo_edit_version v WHERE v.id=a.id AND v.kind='upload')
 AND CASE sqlc.arg(stage)::text
 WHEN 'metadata-extraction' THEN j."metadataExtractedAt" IS NULL
 WHEN 'raw-pairing' THEN a.type='IMAGE' AND a.visibility IN ('timeline','archive') AND a."stackId" IS NULL
   AND ex."assetId" IS NOT NULL
 WHEN 'thumbnail-generation' THEN j."assetId" IS NOT NULL AND ex."assetId" IS NOT NULL
   AND (a.thumbhash IS NULL OR NOT EXISTS(SELECT FROM asset_file f WHERE f."assetId"=a.id AND f.type='preview')
    OR NOT EXISTS(SELECT FROM asset_file f WHERE f."assetId"=a.id AND f.type='thumbnail'))
 WHEN 'duplicate-detection' THEN a.visibility IN ('timeline','archive') AND a."stackId" IS NULL
   AND j."assetId" IS NOT NULL AND j."duplicatesDetectedAt" IS NULL AND EXISTS(SELECT FROM smart_search ss WHERE ss."assetId"=a.id)
 ELSE j."assetId" IS NOT NULL AND EXISTS(SELECT FROM asset_file f WHERE f."assetId"=a.id AND f.type='preview')
   AND CASE sqlc.arg(stage)::text
   WHEN 'face-detection' THEN j."facesRecognizedAt" IS NULL
   WHEN 'ocr' THEN j."ocrAt" IS NULL
   WHEN 'smart-search' THEN NOT EXISTS(SELECT FROM smart_search ss WHERE ss."assetId"=a.id)
   ELSE false END
 END
 AND (sqlc.arg(stage)::text IN ('metadata-extraction','raw-pairing') OR NOT EXISTS(
 SELECT FROM fork_asset_task_status t WHERE t."assetId"=a.id AND t."taskName"='thumbnail-generation'
 AND t.status='skipped' AND t."errorMessage"='no-media-streams'))
ORDER BY a.id LIMIT 64;

-- name: PipelinePageEnd :one
-- 只扫描下一段主键，避免在大量已完成的图库里反复从头查找。
SELECT id FROM asset WHERE id > sqlc.arg(after_id)::uuid ORDER BY id OFFSET 4095 LIMIT 1;
