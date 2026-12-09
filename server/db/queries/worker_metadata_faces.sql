-- 原人物名称投影包含hidden，DISTINCT ON使用PG lower，随后应用仍按JS默认小写建立映射。
-- name: WorkerMetadataPersonNames :many
SELECT DISTINCT ON(lower(name)) "personGroupId",name FROM person WHERE "ownerId"=$1 AND name<>'';
-- 各批次独立提交，不把group/person/入队/face/引用合并成一个事务。
-- name: CreateWorkerMetadataGroups :exec
INSERT INTO person_group(id,"clusterGroupId")SELECT (v->>'PersonGroupID')::uuid,(v->>'ClusterGroupID')::uuid FROM jsonb_array_elements(sqlc.arg(items)::jsonb)v;
-- name: CreateWorkerMetadataPeople :exec
INSERT INTO person(name,"ownerId","personGroupId")SELECT v->>'Name',(v->>'OwnerID')::uuid,(v->>'PersonGroupID')::uuid FROM jsonb_array_elements(sqlc.arg(items)::jsonb)v;
-- 原added存在时removed依赖其结果，避免先删再加形成并发死锁或破坏失败时原脸。
-- name: RefreshWorkerMetadataFaces :exec
WITH added AS(INSERT INTO asset_face(id,"assetId","personGroupId","imageWidth","imageHeight","boundingBoxX1","boundingBoxY1","boundingBoxX2","boundingBoxY2","sourceType")SELECT (v->>'ID')::uuid,(v->>'AssetID')::uuid,(v->>'PersonGroupID')::uuid,(v->>'ImageWidth')::integer,(v->>'ImageHeight')::integer,(v->>'BoundingBoxX1')::integer,(v->>'BoundingBoxY1')::integer,(v->>'BoundingBoxX2')::integer,(v->>'BoundingBoxY2')::integer,'exif' FROM jsonb_array_elements(sqlc.arg(faces)::jsonb)v RETURNING id),removed AS(DELETE FROM asset_face WHERE id=ANY(sqlc.arg(remove_ids)::uuid[])AND EXISTS(SELECT FROM added))SELECT 1;
-- 分开定义空remove/空added，不能靠零行INSERT/DELETE额外触发原先不会运行的statement trigger。
-- name: AddWorkerMetadataFaces :exec
WITH added AS(INSERT INTO asset_face(id,"assetId","personGroupId","imageWidth","imageHeight","boundingBoxX1","boundingBoxY1","boundingBoxX2","boundingBoxY2","sourceType")SELECT (v->>'ID')::uuid,(v->>'AssetID')::uuid,(v->>'PersonGroupID')::uuid,(v->>'ImageWidth')::integer,(v->>'ImageHeight')::integer,(v->>'BoundingBoxX1')::integer,(v->>'BoundingBoxY1')::integer,(v->>'BoundingBoxX2')::integer,(v->>'BoundingBoxY2')::integer,'exif' FROM jsonb_array_elements(sqlc.arg(faces)::jsonb)v RETURNING id)SELECT 1;
-- name: RemoveWorkerMetadataFaces :exec
WITH removed AS(DELETE FROM asset_face WHERE id=ANY(sqlc.arg(remove_ids)::uuid[]))SELECT 1;
-- 原updateAll是upsert；并发删除人物时不能擅自改成匹配不到行也成功的UPDATE。
-- name: UpdateWorkerMetadataPersonFaces :exec
INSERT INTO person("ownerId","personGroupId","faceAssetId")SELECT (v->>'OwnerID')::uuid,(v->>'PersonGroupID')::uuid,(v->>'FaceAssetID')::uuid FROM jsonb_array_elements(sqlc.arg(items)::jsonb)v ON CONFLICT("ownerId","personGroupId")DO UPDATE SET "faceAssetId"=excluded."faceAssetId";
