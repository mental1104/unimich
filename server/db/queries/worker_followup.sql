-- name: WorkerFollowUpAsset :one
-- 原getById只取资产，不能用带标签/人物/任务等关系的详情查询替代。
SELECT sqlc.embed(a) FROM asset a WHERE a.id=sqlc.arg(id)::uuid;

-- name: WorkerFollowUpUpload :one
-- 原缩略图后续通知在单条查询中读取资产/EXIF/标签/可见脸；人物版本属于该资产owner。
SELECT sqlc.embed(a),COALESCE(to_jsonb(e),'null'::jsonb)::jsonb AS exif,
COALESCE((SELECT jsonb_agg(to_jsonb(t)) FROM tag t JOIN tag_asset ta ON ta."tagId"=t.id WHERE ta."assetId"=a.id),'[]'::jsonb)::jsonb AS tags,
COALESCE((SELECT jsonb_agg((SELECT to_jsonb(p) FROM person p WHERE p."personGroupId"=f."personGroupId" AND p."ownerId"=a."ownerId"))
 FROM asset_face f WHERE f."assetId"=a.id AND f."deletedAt" IS NULL AND f."isVisible" IS TRUE),'[]'::jsonb)::jsonb AS people
FROM asset a LEFT JOIN asset_exif e ON e."assetId"=a.id WHERE a.id=sqlc.arg(id)::uuid;

-- name: WorkerFollowUpEdits :many
-- 同原syncAssetEdit投影，空列表必须是[]，保留sequence顺序与任意已保存parameters。
SELECT id,"assetId",sequence,action,parameters FROM asset_edit WHERE "assetId"=sqlc.arg(id)::uuid ORDER BY sequence ASC;
