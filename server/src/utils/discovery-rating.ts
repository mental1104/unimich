import { sql, type SqlBool } from 'kysely';

/**
浏览推荐页只展示未评级或 3–5 星资产；缺少 EXIF 也视为未评级。
关联当前查询的 asset 表，在排序和分页前过滤，评级变更下次查询立即生效。
只用于推荐入口，不修改资产、回忆成员或管理查询；拒绝标记和非法评级同样不参与推荐。
*/
export const discoveryRatingFilter = sql<SqlBool>`not exists (
  select 1 from asset_exif as discovery_exif
  where discovery_exif."assetId" = asset.id
    and discovery_exif.rating is not null
    and discovery_exif.rating not in (3, 4, 5)
)`;
