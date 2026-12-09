-- 原完整性报告创建一次提交，冲突只替换两个引用；id/createdAt由原数据库默认和历史记录拥有。
-- name: CreateWorkerIntegrityReports :exec
INSERT INTO integrity_report(type,path,"assetId","fileAssetId") SELECT v->>'Type',v->>'Path',(v->>'AssetID')::uuid,(v->>'FileAssetID')::uuid FROM jsonb_array_elements(sqlc.arg(items)::jsonb)v
ON CONFLICT(path,type) DO UPDATE SET "assetId"=excluded."assetId","fileAssetId"=excluded."fileAssetId";

-- name: DeleteWorkerIntegrityReports :exec
DELETE FROM integrity_report WHERE id=ANY(sqlc.arg(ids)::uuid[]);

-- name: WorkerIntegrityAssetPaths :many
SELECT a."originalPath",f.path AS encoded_video_path FROM asset a LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='encoded_video'
WHERE a."originalPath"=ANY(sqlc.arg(paths)::text[]) OR f.path=ANY(sqlc.arg(paths)::text[]);

-- name: WorkerIntegrityFilePaths :many
SELECT path FROM asset_file WHERE path=ANY(sqlc.arg(paths)::text[]);

-- name: WorkerIntegrityPersonPaths :many
SELECT "thumbnailPath" FROM person WHERE "thumbnailPath"=ANY(sqlc.arg(paths)::text[]);

-- name: WorkerIntegrityTrackedPaths :many
SELECT "originalPath" AS path FROM asset WHERE "originalPath"=ANY(sqlc.arg(paths)::text[])
UNION SELECT path FROM asset_file WHERE path=ANY(sqlc.arg(paths)::text[])
UNION SELECT "thumbnailPath"::text FROM person WHERE "thumbnailPath"=ANY(sqlc.arg(paths)::text[]);

-- 原count包含外部/已删除资产，只有后续checksum候选流收窄；不能把分母也改为候选数。
-- name: WorkerIntegrityAssetCount :one
SELECT count(*)::bigint FROM asset;

-- name: WorkerIntegrityCheckpoint :one
SELECT value FROM system_metadata WHERE key='integrity-checksum-checkpoint';

-- nil checkpoint写{}替换旧值，不删除键；原undefined日期在JSON序列化时省略。
-- name: SaveWorkerIntegrityCheckpoint :exec
INSERT INTO system_metadata(key,value)VALUES('integrity-checksum-checkpoint',sqlc.arg(value)::jsonb) ON CONFLICT(key)DO UPDATE SET value=excluded.value;

-- 保留资产进入回收站与原触发器，事件及报告删除必须在这条独立提交之后。
-- name: TrashWorkerIntegrityAssets :exec
UPDATE asset SET "deletedAt"=sqlc.arg(now)::timestamptz,status='trashed' WHERE id=ANY(sqlc.arg(ids)::uuid[]);

-- 只删除派生文件行；真实完整schema的FK负责相应报告级联，不在这里物理unlink。
-- name: DeleteWorkerIntegrityAssetFiles :exec
DELETE FROM asset_file WHERE id=ANY(sqlc.arg(ids)::uuid[]);
