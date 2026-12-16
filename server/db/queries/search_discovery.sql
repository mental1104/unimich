-- name: SearchPersonNameIDs :many
-- 原 initplan 必须先设置当前事务 word_similarity_threshold，不能用 ILIKE 替代 pg_trgm 的排序和阈值。
SELECT "personGroupId" FROM person WHERE "ownerId"=sqlc.arg(viewer_id)::uuid
AND (sqlc.arg(with_hidden)::boolean OR NOT "isHidden")
AND (NOT sqlc.arg(regular)::boolean OR "personGroupId" NOT IN (
 SELECT pref.key::uuid FROM user_metadata m CROSS JOIN LATERAL jsonb_each_text(m.value) pref
 WHERE m."userId"=sqlc.arg(viewer_id)::uuid AND m.key='fork-browse:people-ignored' AND pref.value='true'))
AND f_unaccent(name) %> (SELECT f_unaccent(sqlc.arg(name)::text) WHERE set_config('pg_trgm.word_similarity_threshold','0.5',true) IS NOT NULL)
ORDER BY f_unaccent(name) <->>> f_unaccent(sqlc.arg(name)::text) LIMIT 100;

-- name: ExploreCityAssetIDs :many
-- 门槛沿用原全库 EXIF 计数；代表只来自本人合规图片，详情回读不额外指定同城代表或展示顺序。
WITH cities AS (
 SELECT city FROM asset_exif WHERE city IS NOT NULL GROUP BY city HAVING count("assetId")>=5
), selected AS (
 SELECT DISTINCT ON(e.city) a.id FROM asset a JOIN asset_exif e ON e."assetId"=a.id JOIN cities c ON c.city=e.city
 WHERE a."ownerId"=sqlc.arg(viewer_id)::uuid AND a.visibility='timeline' AND a.type='IMAGE' AND a."deletedAt" IS NULL
 AND NOT EXISTS(SELECT 1 FROM asset_exif rating WHERE rating."assetId"=a.id AND rating.rating IS NOT NULL AND rating.rating NOT IN(3,4,5)) LIMIT 12
) SELECT id FROM asset WHERE id=ANY(SELECT id FROM selected);

-- name: ExploreRecentAssetIDs :many
-- 先按创建时间选 12 张，再沿用原详情查询的无 ORDER BY 回读；不是拍摄时间排序。
SELECT id FROM asset WHERE id=ANY(
 SELECT a.id FROM asset a WHERE a."ownerId"=sqlc.arg(viewer_id)::uuid AND a.visibility='timeline' AND a.type='IMAGE' AND a."deletedAt" IS NULL
 AND NOT EXISTS(SELECT 1 FROM asset_exif rating WHERE rating."assetId"=a.id AND rating.rating IS NOT NULL AND rating.rating NOT IN(3,4,5))
 ORDER BY a."createdAt" DESC LIMIT 12
);

-- name: SearchEXIFSuggestions :many
-- 原建议只查询 timeline 资产及有效 inTimeline 分享方；所有字段选择和过滤均为固定 CASE，不拼接外部标识符。
WITH eligible AS (
SELECT CASE sqlc.arg(kind)::text WHEN 'country' THEN e.country WHEN 'state' THEN e.state WHEN 'city' THEN e.city
WHEN 'camera-make' THEN e.make WHEN 'camera-model' THEN e.model WHEN 'camera-lens-model' THEN e."lensModel" END AS value
FROM asset_exif e JOIN asset a ON a.id=e."assetId"
WHERE a."deletedAt" IS NULL AND a.visibility='timeline'
AND (a."ownerId"=sqlc.arg(viewer_id)::uuid OR a."ownerId" IN(SELECT p."sharedById" FROM partner p JOIN "user" u ON u.id=p."sharedById" AND u."deletedAt" IS NULL JOIN "user" v ON v.id=p."sharedWithId" AND v."deletedAt" IS NULL WHERE p."sharedWithId"=sqlc.arg(viewer_id)::uuid AND p."inTimeline"))
AND (sqlc.arg(kind)::text NOT IN('state','city') OR sqlc.arg(country)::text='' OR e.country=sqlc.arg(country)::text)
AND (sqlc.arg(kind)::text<>'city' OR sqlc.arg(state)::text='' OR e.state=sqlc.arg(state)::text)
AND (sqlc.arg(kind)::text NOT IN('camera-model','camera-lens-model') OR sqlc.arg(make)::text='' OR e.make=sqlc.arg(make)::text)
AND (sqlc.arg(kind)::text NOT IN('camera-make','camera-lens-model') OR sqlc.arg(model)::text='' OR e.model=sqlc.arg(model)::text)
AND (sqlc.arg(kind)::text NOT IN('camera-make','camera-model') OR sqlc.arg(lens_model)::text='' OR e."lensModel"=sqlc.arg(lens_model)::text)
) SELECT DISTINCT value::text AS value FROM eligible WHERE value IS NOT NULL AND value<>'' ORDER BY value;

-- name: SearchCityAssetIDs :many
-- 原查询按城市递归选一项，不额外引入时间/UUID 排序；全空城市时保留初始 null 项，后续 > null 不继续递归。
WITH RECURSIVE eligible AS NOT MATERIALIZED (
 SELECT e.city,e."assetId" FROM asset_exif e JOIN asset a ON a.id=e."assetId"
 WHERE a.type='IMAGE' AND a.visibility='timeline' AND a."deletedAt" IS NULL
 AND NOT EXISTS(SELECT 1 FROM asset_exif rating WHERE rating."assetId"=a.id AND rating.rating IS NOT NULL AND rating.rating NOT IN(3,4,5))
 AND (a."ownerId"=sqlc.arg(viewer_id)::uuid OR a."ownerId" IN(SELECT p."sharedById" FROM partner p JOIN "user" u ON u.id=p."sharedById" AND u."deletedAt" IS NULL JOIN "user" v ON v.id=p."sharedWithId" AND v."deletedAt" IS NULL WHERE p."sharedWithId"=sqlc.arg(viewer_id)::uuid AND p."inTimeline"))
), cte AS (
 (SELECT city,"assetId" FROM eligible ORDER BY city LIMIT 1)
 UNION ALL
 SELECT l.city,l."assetId" FROM cte JOIN LATERAL(SELECT city,"assetId" FROM eligible WHERE eligible.city>cte.city ORDER BY city LIMIT 1)l ON true
) SELECT "assetId" FROM cte ORDER BY city;
