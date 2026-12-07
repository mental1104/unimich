-- 从独立评审库只读导出已有视频评审。输入 owner 为同一用户 UUID。
-- 保留来源字段，报告只能复用与现行目录一致的结果；产物必须保存到私有目录。
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout = '20s';
SELECT jsonb_build_object(
  'id', a.id, 'path', a."originalPath", 'modifiedAt', a."fileModifiedAt",
  'contentSha1', replace(r."sourceChecksum", 'sha1:', ''),
  'sourceRevision', r."sourceRevision", 'provider', r.provider, 'modelId', r."modelId",
  'schemaVersion', r."schemaVersion", 'promptVersion', r."promptVersion",
  'pipelineVersion', r."pipelineVersion", 'analyzedAt', r."analyzedAt",
  'result', r.result, 'manifest', r."inputManifest",
  'inputTokens', r."inputTokens", 'outputTokens', r."outputTokens"
)
FROM fork_asset_ai_analysis r JOIN asset a ON a.id = r."assetId"
WHERE a."ownerId" = :'owner'::uuid AND r."analysisProfile" = 'video'
ORDER BY a.id;
COMMIT;
