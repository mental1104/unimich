-- 从独立评审库导出单一账户的索引数据。psql 变量 owner_id 和 include_hidden
-- 与生产评审范围一致；建议使用 -XqAt 和 ON_ERROR_STOP，把输出保存到私有目录。
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SELECT json_build_object('ownerId', :'owner_id'::uuid, 'capturedAt', transaction_timestamp());

-- 列表投影与完整评审在同一条记录。展示不需要原片路径、EXIF 或采样校验和。
SELECT json_build_object(
  'kind','review','profile',r."analysisProfile",'id',a.id,'analyzedAt',r."analyzedAt",
  'summary',r.summary,'confidence',r.confidence,'recommendation',r.recommendation,
  'technicalScore',r."technicalScore",'aestheticScore',r."aestheticScore",'keeperScore',r."keeperScore",
  'result',r.result,'inputManifest',(r."inputManifest" - 'frames') || jsonb_build_object(
    'frames',(SELECT jsonb_agg(frame - 'sha256' ORDER BY ordinal)
      FROM jsonb_array_elements(r."inputManifest"->'frames') WITH ORDINALITY AS inputs(frame,ordinal)))
)
FROM fork_asset_ai_analysis r JOIN asset a ON a.id = r."assetId"
WHERE a."ownerId" = :'owner_id'::uuid AND NOT a."isOffline" AND a."deletedAt" IS NULL
  AND (a.visibility IN ('timeline','archive') OR (:'include_hidden' = '1' AND a.visibility = 'hidden'))
  AND ((a.type = 'IMAGE' AND r."analysisProfile" = 'photo') OR (a.type = 'VIDEO' AND r."analysisProfile" = 'video'))
ORDER BY r."analyzedAt", a.id;

-- 组与成员独立筛选所有者，已不可见的组成员不随评审暴露。
SELECT json_build_object(
  'kind','group','id',g.id,'relation',g.kind,'accepted',g.accepted,'confidence',g.confidence,
  'updatedAt',g."updatedAt",'activeMembers',visible.num,'members',visible.members,
  'reason',g.basis->'reason','sources',g.basis->'sources'
)
FROM fork_asset_ai_group g
CROSS JOIN LATERAL (
  SELECT jsonb_agg(jsonb_build_object(
    'id',m."assetId",'rank',m.rank,'aiRecommendation',m."aiRecommendation",'selectionReason',m."selectionReason",
    'comparisonEvidence',m."comparisonResult"->'evidence','userDecision',m."userDecision"
  ) ORDER BY m.rank NULLS LAST,m."assetId") AS members, count(*) AS num
  FROM fork_asset_ai_group_member m JOIN asset a ON a.id=m."assetId"
  WHERE m."groupId"=g.id AND m.active AND a."ownerId" = :'owner_id'::uuid
    AND NOT a."isOffline" AND a."deletedAt" IS NULL AND a.visibility IN ('timeline','archive')
) visible
WHERE g."ownerId"=:'owner_id'::uuid AND visible.num>=2
ORDER BY g."updatedAt", g.id;
COMMIT;
