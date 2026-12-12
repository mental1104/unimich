-- name: QueueMetadataCounts :one
-- 与原 AssetJobRepository 的元数据分母一致：忽略软删除资产，优先使用新账本，再兼容旧状态。
SELECT count(*) AS total,
 count(*) FILTER (WHERE task_status.status='completed' OR (task_status."assetId" IS NULL AND legacy_status."metadataExtractedAt" IS NOT NULL)) AS completed,
 count(*) FILTER (WHERE task_status.status='queued') AS queued,
 count(*) FILTER (WHERE task_status.status='running') AS running,
 count(*) FILTER (WHERE task_status.status='failed') AS failed,
 count(*) FILTER (WHERE task_status.status='skipped') AS skipped,
 count(*) FILTER (WHERE task_status."assetId" IS NULL AND legacy_status."metadataExtractedAt" IS NULL) AS not_started
FROM public.asset a
LEFT JOIN public.asset_job_status legacy_status ON legacy_status."assetId"=a.id
LEFT JOIN public.fork_asset_task_status task_status ON task_status."assetId"=a.id AND task_status."taskName"='metadata-extraction'
LEFT JOIN public.smart_search ss ON ss."assetId"=a.id
LEFT JOIN public.asset_file thumbnail_file ON thumbnail_file."assetId"=a.id AND thumbnail_file.type='thumbnail' AND NOT thumbnail_file."isEdited"
LEFT JOIN public.fork_asset_task_status thumbnail_task ON thumbnail_task."assetId"=a.id AND thumbnail_task."taskName"='thumbnail-generation'
LEFT JOIN public.fork_asset_task_status face_task ON face_task."assetId"=a.id AND face_task."taskName"='face-detection'
LEFT JOIN public.fork_asset_task_status raw_pair_task ON raw_pair_task."assetId"=a.id AND raw_pair_task."taskName"='raw-pairing'
WHERE a."deletedAt" IS NULL;

-- name: QueueExternalHashCounts :one
SELECT count(DISTINCT a.id) AS total,
 count(DISTINCT a.id) FILTER (WHERE content_hash."assetId" IS NOT NULL) AS indexed
FROM public.asset a LEFT JOIN public.asset_metadata content_hash ON content_hash."assetId"=a.id AND content_hash.key='fork:external-content-sha1-v1'
WHERE a."libraryId" IS NOT NULL AND a."deletedAt" IS NULL;

-- name: QueuePipelineProgress :many
-- 从原流水线 CTE 保留就绪/完成/阻塞优先级；待导入路径与资产在同一 SQL 快照内去重。
WITH pending AS (SELECT unnest(sqlc.arg(library_ids)::uuid[]) AS "libraryId", unnest(sqlc.arg(paths)::text[]) AS path), facts AS (
        SELECT a.*, j."assetId" IS NOT NULL AS has_status,
          j."facesRecognizedAt", j."ocrAt", j."duplicatesDetectedAt",
          EXISTS(SELECT 1 FROM asset_exif e WHERE e."assetId" = a.id) AS has_exif,
          EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId" = a.id AND f.type = 'preview') AS has_preview,
          EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId" = a.id AND f.type = 'thumbnail') AS has_thumbnail,
          EXISTS(SELECT 1 FROM smart_search ss WHERE ss."assetId" = a.id) AS has_embedding
        FROM asset a LEFT JOIN asset_job_status j ON j."assetId" = a.id
        WHERE a."deletedAt" IS NULL
      ), tasks AS (
        -- 与原 LATERAL VALUES 等价展开，便于 sqlc 静态识别 task 列名和布尔类型。
        SELECT f.id, 'library'::text AS name, true AS done, true AS ready, 'thumbnail-generation'::text AS task_name, 'assets'::text AS unit FROM facts f
        UNION ALL SELECT f.id, 'thumbnailGeneration', f.has_thumbnail AND f.has_preview AND f.thumbhash IS NOT NULL, f.has_status AND f.has_exif, 'thumbnail-generation', 'assets' FROM facts f WHERE f.visibility != 'hidden'
        UNION ALL SELECT f.id, 'smartSearch', f.has_embedding, f.has_status AND f.has_preview, NULL, 'assets' FROM facts f WHERE f.visibility != 'hidden'
        UNION ALL SELECT f.id, 'faceDetection', f."facesRecognizedAt" IS NOT NULL, f.has_status AND f.has_preview, 'face-detection', 'assets' FROM facts f WHERE f.visibility != 'hidden'
        UNION ALL SELECT f.id, 'ocr', f."ocrAt" IS NOT NULL, f.has_status AND f.has_preview, NULL, 'assets' FROM facts f WHERE f.visibility != 'hidden'
        UNION ALL SELECT f.id, 'duplicateDetection', f."duplicatesDetectedAt" IS NOT NULL, f.has_status AND f.has_embedding, NULL, 'assets' FROM facts f WHERE f.visibility IN ('timeline','archive') AND f."stackId" IS NULL
        UNION ALL SELECT f.id, 'nikonPairing', f."stackId" IS NOT NULL, f.has_exif, 'raw-pairing', 'assets' FROM facts f WHERE f.type='IMAGE' AND f.visibility IN ('timeline','archive') AND NOT f."isOffline"
          AND NOT EXISTS(SELECT 1 FROM fork_photo_edit_version v WHERE v.id=f.id AND v.kind='upload')
        UNION ALL
        SELECT face.id, 'facialRecognition', face."personGroupId" IS NOT NULL, true, NULL, 'faces'
        FROM asset_face face JOIN facts f ON f.id = face."assetId"
        WHERE face."deletedAt" IS NULL AND face."isVisible" IS TRUE
          AND face."sourceType" = 'machine-learning' AND f.visibility != 'hidden'
      ), classified AS (
        SELECT t.name, t.unit, CASE
          WHEN t.name='library' AND s.status='skipped' AND s."errorMessage"='no-media-streams' THEN 'failed'
          WHEN t.name='nikonPairing' AND s.status IN ('failed','queued','running') THEN s.status
          WHEN t.done OR (t.name = 'nikonPairing' AND s.status IN ('completed', 'skipped')) THEN 'completed'
          WHEN t.name IN ('thumbnailGeneration','smartSearch','faceDetection','ocr','duplicateDetection')
            AND t.id IN (SELECT st."assetId" FROM fork_asset_task_status st
              WHERE st."taskName"='thumbnail-generation' AND st.status='skipped' AND st."errorMessage"='no-media-streams') THEN 'skipped'
          WHEN NOT t.ready THEN 'blocked'
          WHEN s.status IN ('failed', 'queued', 'running') THEN s.status
          ELSE 'notStarted' END AS state
        FROM tasks t LEFT JOIN fork_asset_task_status s ON s."assetId" = t.id AND s."taskName" = t.task_name
        UNION ALL
        -- 与扫描器采用相同的建档规则，排除已知原路径和备份版本的暂存路径。
        SELECT 'library', 'assets', 'queued'
        FROM pending
        JOIN library l ON l.id = pending."libraryId" AND l."deletedAt" IS NULL
        WHERE NOT EXISTS (
          SELECT 1 FROM asset a
          WHERE a."libraryId" = l.id AND a."isExternal" AND a."originalPath" = pending.path
        ) AND NOT EXISTS (
          SELECT 1 FROM asset a
          WHERE a."libraryId" = l.id AND a."isExternal" AND a."backupOriginalPath" IS NOT NULL
            AND a."backupOriginalPath" = pending.path
        )
      )
      SELECT name, unit, count(*) AS total,
        count(*) FILTER (WHERE state = 'completed') AS completed,
        count(*) FILTER (WHERE state = 'skipped') AS skipped,
        count(*) FILTER (WHERE state = 'blocked') AS blocked,
        count(*) FILTER (WHERE state = 'failed') AS failed,
        count(*) FILTER (WHERE state = 'queued') AS queued,
        count(*) FILTER (WHERE state = 'running') AS running,
        count(*) FILTER (WHERE state = 'notStarted') AS "notStarted"
      FROM classified GROUP BY name, unit;
