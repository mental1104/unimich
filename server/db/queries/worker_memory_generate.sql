-- 原内存锁之后使用同一物理会话持有 777；不使用事务级锁替代。
-- name: LockWorkerMemoryGeneration :exec
SELECT pg_advisory_lock(777);

-- name: UnlockWorkerMemoryGeneration :exec
SELECT pg_advisory_unlock(777);

-- 用户在锁外取快照；仍执行原 metadata 关联查询，保留关系不存在/读取异常的失败边界。
-- name: WorkerMemoryOwners :many
SELECT u.id,u.name,u.email,u."avatarColor",u."profileImagePath",u."profileChangedAt",u."clusterGroupId",
u."createdAt",u."updatedAt",u."deletedAt",u."isAdmin",u.status,u."oauthId",u."shouldChangePassword",
u."storageLabel",u."quotaSizeInBytes",u."quotaUsageInBytes",
COALESCE((SELECT json_agg(m) FROM (SELECT key,value FROM user_metadata WHERE "userId"=u.id) m),'[]'::json) AS metadata
FROM "user" u WHERE u."deletedAt" IS NULL ORDER BY u."createdAt" DESC;

-- name: SaveWorkerMemoryState :exec
INSERT INTO system_metadata(key,value)VALUES('memories-state',sqlc.arg(state)::jsonb)
ON CONFLICT(key)DO UPDATE SET value=excluded.value;

-- 全局最早年份不按 owner/可见性过滤；make_date 对非闰年 2/29 抛错是原行为。
-- 每年 LIMIT 20 的排序只有同一天，不加入会改变候选集的 ID 顺序。
-- name: WorkerOnThisDayAssets :many
WITH today AS (
  SELECT make_date(year::int,sqlc.arg(month)::int,sqlc.arg(day)::int) AS date
  FROM generate_series((SELECT date_part('year',min(("localDateTime" AT TIME ZONE 'UTC')::date))::int FROM asset),sqlc.arg(target_year)::int-1) AS year
 ), res AS (
 SELECT a.* FROM today INNER JOIN LATERAL (
  SELECT asset.id,asset."localDateTime" FROM asset
  INNER JOIN asset_job_status ON asset.id=asset_job_status."assetId"
  WHERE (asset."localDateTime" AT TIME ZONE 'UTC')::date=today.date
  AND asset."ownerId"=sqlc.arg(owner_id)::uuid AND asset.visibility='timeline' AND asset."deletedAt" IS NULL
  AND EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=asset.id AND f.type='preview')
  AND NOT EXISTS(SELECT 1 FROM asset_exif e WHERE e."assetId"=asset.id AND e.rating IS NOT NULL AND e.rating NOT IN (3,4,5))
  ORDER BY (asset."localDateTime" AT TIME ZONE 'UTC')::date DESC LIMIT 20
 ) a ON TRUE
)
SELECT date_part('year',("localDateTime" AT TIME ZONE 'UTC')::date)::int AS year,json_agg(res) AS assets
FROM res GROUP BY ("localDateTime" AT TIME ZONE 'UTC')::date ORDER BY ("localDateTime" AT TIME ZONE 'UTC')::date DESC;

-- 非闰年 2/28 同时观察 2/29 生日；此处不检查脸/预览，资产筛选在后续查询。
-- name: WorkerBirthdayPeople :many
SELECT "personGroupId",name,date_part('year',"birthDate")::int AS year,
 date_part('month',"birthDate")::int AS month,date_part('day',"birthDate")::int AS day
FROM person WHERE "ownerId"=sqlc.arg(owner_id)::uuid AND "isHidden"=false AND name!='' AND "birthDate" IS NOT NULL
AND ((date_part('month',"birthDate")::int=sqlc.arg(month)::int AND date_part('day',"birthDate")::int=sqlc.arg(day)::int)
 OR (sqlc.arg(leap_observed)::boolean AND date_part('month',"birthDate")::int=2 AND date_part('day',"birthDate")::int=29))
AND date_part('year',"birthDate")::int<sqlc.arg(target_year)::int;

-- 生日筛选不要求 asset_job_status；只接受未删除且 isVisible=true 的目标人物组脸。
-- name: WorkerBirthdayYears :many
SELECT DISTINCT date_part('year',(asset."localDateTime" AT TIME ZONE 'UTC')::date)::int AS year
FROM asset WHERE "ownerId"=sqlc.arg(owner_id)::uuid AND visibility='timeline' AND "deletedAt" IS NULL
AND EXISTS(SELECT 1 FROM asset_face f WHERE f."assetId"=asset.id AND f."personGroupId"=sqlc.arg(group_id)::uuid AND f."deletedAt" IS NULL AND f."isVisible" IS TRUE)
AND EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=asset.id AND f.type='preview')
AND NOT EXISTS(SELECT 1 FROM asset_exif e WHERE e."assetId"=asset.id AND e.rating IS NOT NULL AND e.rating NOT IN (3,4,5))
AND date_part('month',(asset."localDateTime" AT TIME ZONE 'UTC')::date)::int=sqlc.arg(birth_month)::int
AND date_part('day',(asset."localDateTime" AT TIME ZONE 'UTC')::date)::int=sqlc.arg(birth_day)::int
AND (asset."localDateTime" AT TIME ZONE 'UTC')::date>=make_date(sqlc.arg(birth_year)::int,sqlc.arg(birth_month)::int,sqlc.arg(birth_day)::int)
AND (asset."localDateTime" AT TIME ZONE 'UTC')::date<sqlc.arg(until_date)::date ORDER BY year DESC;

-- name: WorkerBirthdayAssets :many
SELECT asset.id FROM asset WHERE "ownerId"=sqlc.arg(owner_id)::uuid AND visibility='timeline' AND "deletedAt" IS NULL
AND EXISTS(SELECT 1 FROM asset_face f WHERE f."assetId"=asset.id AND f."personGroupId"=sqlc.arg(group_id)::uuid AND f."deletedAt" IS NULL AND f."isVisible" IS TRUE)
AND EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=asset.id AND f.type='preview')
AND NOT EXISTS(SELECT 1 FROM asset_exif e WHERE e."assetId"=asset.id AND e.rating IS NOT NULL AND e.rating NOT IN (3,4,5))
AND (asset."localDateTime" AT TIME ZONE 'UTC')::date=sqlc.arg(date)::date
ORDER BY asset."localDateTime" DESC LIMIT sqlc.arg(asset_limit)::int;

-- 只写原 worker 显式字段，isSaved/seenAt 继续使用数据库默认值；成员在同一事务另行写入。
-- name: InsertWorkerMemory :one
INSERT INTO memory("ownerId",type,data,"memoryAt","showAt","hideAt")
VALUES(sqlc.arg(owner_id)::uuid,sqlc.arg(kind),sqlc.arg(data)::jsonb,sqlc.arg(memory_at)::timestamptz,sqlc.arg(show_at)::timestamptz,sqlc.arg(hide_at)::timestamptz) RETURNING id;

-- 原 create 在提交后加载含可见资产的详情；此处保留软删过滤与关联查询，不能只 SELECT id。
-- name: ReadCreatedWorkerMemory :one
SELECT memory.id,row_to_json(memory) AS memory,COALESCE((SELECT json_agg(row_to_json(asset) ORDER BY asset."fileCreatedAt" ASC)
 FROM asset INNER JOIN memory_asset ON asset.id=memory_asset."assetId"
 WHERE memory_asset."memoriesId"=memory.id AND asset.visibility='timeline' AND asset."deletedAt" IS NULL
 AND NOT EXISTS(SELECT 1 FROM asset_exif e WHERE e."assetId"=asset.id AND e.rating IS NOT NULL AND e.rating NOT IN (3,4,5))
),'[]'::json) AS assets FROM memory WHERE id=sqlc.arg(id)::uuid AND "deletedAt" IS NULL;
