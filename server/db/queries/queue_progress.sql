-- name: QueueExternalHashCounts :one
SELECT count(DISTINCT a.id) AS total,
 count(DISTINCT a.id) FILTER (WHERE content_hash."assetId" IS NOT NULL) AS indexed
FROM public.asset a LEFT JOIN public.asset_metadata content_hash ON content_hash."assetId"=a.id AND content_hash.key='fork:external-content-sha1-v1'
WHERE a."libraryId" IS NOT NULL AND a."deletedAt" IS NULL;

-- name: QueuePipelineProgress :many
-- 入库、元数据和缩略图共用同一快照，隐藏的伴随文件不重复计入覆盖率。待导入路径单独计入接入节点。
WITH pending AS (SELECT unnest(sqlc.arg(library_ids)::uuid[]) AS "libraryId", unnest(sqlc.arg(paths)::text[]) AS path), facts AS (
        SELECT a.id, a.type, a.visibility, a.thumbhash, a."isOffline", a."stackId", j."assetId" IS NOT NULL AS has_status,
          j."metadataExtractedAt", j."facesRecognizedAt", j."ocrAt", j."duplicatesDetectedAt",
          EXISTS(SELECT 1 FROM asset_exif e WHERE e."assetId" = a.id) AS has_exif,
          EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId" = a.id AND f.type = 'preview') AS has_preview,
          EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId" = a.id AND f.type = 'thumbnail') AS has_thumbnail,
          EXISTS(SELECT 1 FROM smart_search ss WHERE ss."assetId" = a.id) AS has_embedding
        FROM asset a LEFT JOIN asset_job_status j ON j."assetId" = a.id
        WHERE a."deletedAt" IS NULL AND a.visibility != 'hidden'
      ), tasks AS (
        -- 与原 LATERAL VALUES 等价展开，便于 sqlc 静态识别 task 列名和布尔类型。
        SELECT f.id, 'library'::text AS name, true AS done, true AS ready, 'thumbnail-generation'::text AS task_name, 'assets'::text AS unit FROM facts f
        UNION ALL SELECT f.id, 'thumbnailGeneration', f.has_thumbnail AND f.has_preview AND f.thumbhash IS NOT NULL, f.has_status AND f.has_exif, 'thumbnail-generation', 'assets' FROM facts f
        UNION ALL SELECT f.id, 'smartSearch', f.has_embedding, f.has_status AND f.has_preview, NULL, 'assets' FROM facts f
        UNION ALL SELECT f.id, 'faceDetection', f."facesRecognizedAt" IS NOT NULL, f.has_status AND f.has_preview, 'face-detection', 'assets' FROM facts f
        UNION ALL SELECT f.id, 'ocr', f."ocrAt" IS NOT NULL, f.has_status AND f.has_preview, NULL, 'assets' FROM facts f
        UNION ALL SELECT f.id, 'duplicateDetection', f."duplicatesDetectedAt" IS NOT NULL, f.has_status AND f.has_embedding, NULL, 'assets' FROM facts f WHERE f.visibility IN ('timeline','archive') AND f."stackId" IS NULL
        UNION ALL SELECT f.id, 'nikonPairing', f."stackId" IS NOT NULL, f.has_exif, 'raw-pairing', 'assets' FROM facts f WHERE f.type='IMAGE' AND f.visibility IN ('timeline','archive') AND NOT f."isOffline"
          AND NOT EXISTS(SELECT 1 FROM fork_photo_edit_version v WHERE v.id=f.id AND v.kind='upload')
        UNION ALL
        SELECT f.id, 'facialRecognition', face."personGroupId" IS NOT NULL, true, 'facial-recognition:' || face.id::text, 'faces'
        FROM asset_face face JOIN facts f ON f.id = face."assetId"
        WHERE face."deletedAt" IS NULL AND face."isVisible" IS TRUE
          AND face."sourceType" = 'machine-learning'
      ), classified AS (
        SELECT t.name, t.unit, CASE
          WHEN t.name='library' AND s.status='skipped' AND s."errorMessage"='no-media-streams' THEN 'failed'
          WHEN t.name='nikonPairing' AND s.status IN ('failed','queued','running') THEN s.status
          WHEN t.name='facialRecognition' AND t.done THEN 'assigned'
          WHEN t.name='facialRecognition' AND s.status='completed' THEN 'completed'
          WHEN t.done OR (t.name = 'nikonPairing' AND s.status IN ('completed', 'skipped')) THEN 'completed'
          WHEN t.name IN ('thumbnailGeneration','smartSearch','faceDetection','ocr','duplicateDetection')
            AND t.id IN (SELECT st."assetId" FROM fork_asset_task_status st
              WHERE st."taskName"='thumbnail-generation' AND st.status='skipped' AND st."errorMessage"='no-media-streams') THEN 'skipped'
          WHEN NOT t.ready THEN 'blocked'
          WHEN s.status IN ('failed', 'queued', 'running') THEN s.status
          ELSE 'notStarted' END AS state
        FROM tasks t LEFT JOIN fork_asset_task_status s ON s."assetId" = t.id AND s."taskName" = t.task_name
        UNION ALL
        -- 元数据以新账本为准；只有没有任务记录时才回退到旧时间戳。
        SELECT 'metadataExtraction', 'assets', CASE
          WHEN s."assetId" IS NOT NULL THEN s.status::text
          WHEN f."metadataExtractedAt" IS NOT NULL THEN 'completed'
          ELSE 'notStarted' END
        FROM facts f LEFT JOIN fork_asset_task_status s ON s."assetId"=f.id AND s."taskName"='metadata-extraction'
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
        count(*) FILTER (WHERE state IN ('completed','assigned')) AS completed,
        count(*) FILTER (WHERE state = 'assigned') AS assigned,
        count(*) FILTER (WHERE state = 'skipped') AS skipped,
        count(*) FILTER (WHERE state = 'blocked') AS blocked,
        count(*) FILTER (WHERE state = 'failed') AS failed,
        count(*) FILTER (WHERE state = 'queued') AS queued,
        count(*) FILTER (WHERE state = 'running') AS running,
        count(*) FILTER (WHERE state = 'notStarted') AS "notStarted"
      FROM classified GROUP BY name, unit;
