-- 原 face.delete/person.create 资源权限只检查非删除资产 owner，软删面孔仍可再次 force 删除。
-- name: FaceOwner :one
SELECT EXISTS(SELECT 1 FROM asset_face f JOIN asset a ON a.id=f."assetId" AND a."deletedAt" IS NULL WHERE f.id=sqlc.arg(face_id)::uuid AND a."ownerId"=sqlc.arg(viewer_id)::uuid)::boolean;

-- name: VisibleAssetFaces :many
SELECT * FROM asset_face WHERE "assetId"=$1 AND "deletedAt" IS NULL AND "isVisible" ORDER BY "boundingBoxX1";

-- name: ReadFace :one
SELECT * FROM asset_face WHERE id=$1 AND "deletedAt" IS NULL;

-- name: PersonAssetFaceIDs :many
-- 原批量重分配不加 isVisible 条件，也没有 ORDER BY；后续逐脸验证 person.create 资源权限。
SELECT id FROM asset_face WHERE "assetId"=$1 AND "personGroupId"=$2 AND "deletedAt" IS NULL;

-- 不在 API 中绕过原 asset_face_set_asset_state trigger；owner/visibility/deletedAt 随真实资产填充。
-- name: CreateManualFace :exec
INSERT INTO asset_face ("assetId","personGroupId","imageWidth","imageHeight","boundingBoxX1","boundingBoxX2","boundingBoxY1","boundingBoxY2","sourceType")
VALUES(sqlc.arg(asset_id)::uuid,sqlc.arg(group_id)::uuid,sqlc.arg(image_width)::bigint,sqlc.arg(image_height)::bigint,sqlc.arg(x1)::bigint,sqlc.arg(x2)::bigint,sqlc.arg(y1)::bigint,sqlc.arg(y2)::bigint,'manual');

-- name: MoveFace :exec
UPDATE asset_face SET "personGroupId"=$2 WHERE id=$1;

-- name: FirstPersonFace :one
SELECT id FROM asset_face WHERE "personGroupId"=$1 AND "deletedAt" IS NULL AND "isVisible" LIMIT 1;

-- name: SoftDeleteFace :exec
UPDATE asset_face SET "deletedAt"=now() WHERE id=$1;

-- name: ForceDeleteFace :exec
DELETE FROM asset_face WHERE id=$1;

-- withEdits 在源仓库未显式按 sequence 排序，沿用同一未排序投影，不在迁移中改变编辑应用顺序。
-- name: FaceFrame :one
SELECT coalesce(a.width,0)::bigint AS width,coalesce(a.height,0)::bigint AS height,
coalesce(e."exifImageWidth",0)::bigint AS original_width,coalesce(e."exifImageHeight",0)::bigint AS original_height,e.orientation,
(e."assetId" IS NOT NULL)::boolean AS has_exif,
coalesce((SELECT jsonb_agg(jsonb_build_object('action',ed.action,'parameters',ed.parameters)) FROM asset_edit ed WHERE ed."assetId"=a.id),'[]'::jsonb)::jsonb AS edits
FROM asset a LEFT JOIN asset_exif e ON e."assetId"=a.id WHERE a.id=$1;
