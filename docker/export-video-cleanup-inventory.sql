-- 输入 owner 为 Immich 用户 UUID。只读导出视频目录，不读取原片、不改变图库。
-- 输出含私人文件名和路径的 NDJSON，必须定向到仓库外的私有报告目录。
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout = '20s';
SET LOCAL max_parallel_workers_per_gather = 0;
WITH paired AS MATERIALIZED (
  SELECT DISTINCT "livePhotoVideoId" AS id FROM asset
  WHERE "ownerId" = :'owner'::uuid AND type = 'IMAGE' AND "deletedAt" IS NULL
    AND NOT "isOffline" AND "livePhotoVideoId" IS NOT NULL
)
SELECT jsonb_build_object(
  'id', a.id, 'name', a."originalFileName", 'path', a."originalPath",
  'durationMs', a.duration, 'bytes', e."fileSizeInByte"::text,
  'cameraMake', e.make, 'cameraModel', e.model,
  'modifiedAt', a."fileModifiedAt", 'favorite', a."isFavorite",
  'visibility', a.visibility, 'liveCompanion', paired.id IS NOT NULL,
  'virtual', a."backupSourceId" IS NOT NULL,
  'sourceRevision', md5(json_build_array(
    a."ownerId", a.type, a."originalPath", a."fileModifiedAt", a."backupSourceId",
    a."backupChecksum", a."contentChecksum", a.checksum,
    (SELECT json_agg(json_build_array(f.type, f."updatedAt") ORDER BY f.type)
      FROM asset_file f WHERE f."assetId" = a.id AND NOT f."isEdited" AND f.type IN ('preview', 'fullsize'))
  )::text),
  'contentSha1', encode(CASE
    WHEN a."backupSourceId" IS NOT NULL THEN a."backupChecksum"
    WHEN a."contentChecksum" IS NOT NULL THEN a."contentChecksum"
    WHEN a."checksumAlgorithm"::text = 'sha1' THEN a.checksum END, 'hex')
)
FROM asset a LEFT JOIN asset_exif e ON e."assetId" = a.id LEFT JOIN paired ON paired.id = a.id
WHERE a."ownerId" = :'owner'::uuid AND a.type = 'VIDEO' AND a."deletedAt" IS NULL
  AND NOT a."isOffline" AND a.visibility IN ('timeline', 'archive', 'hidden')
ORDER BY a.id;
COMMIT;
