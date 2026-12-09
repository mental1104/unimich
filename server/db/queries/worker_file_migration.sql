-- 仅投影原业务实际使用的身份与文件，不额外排除软删除资产或编辑文件。
-- name: WorkerMigrationAsset :one
SELECT jsonb_build_object('ID',a.id,'OwnerID',a."ownerId",'Files',COALESCE((SELECT jsonb_agg(jsonb_build_object('Type',f.type,'Path',f.path,'IsEdited',f."isEdited"))FROM asset_file f WHERE f."assetId"=a.id),'[]'::jsonb))FROM asset a WHERE a.id=$1;
-- 原getByGroupId按owner/group读取，sharing返回装配未被业务使用，不额外过滤人物状态。
-- name: WorkerMigrationPerson :one
SELECT jsonb_build_object('OwnerID',"ownerId",'PersonGroupID',"personGroupId",'ThumbnailPath',"thumbnailPath")FROM person WHERE "ownerId"=$1 AND "personGroupId"=$2;
-- 恢复日志按entity/pathType查首项，原模型不含owner；不能擅自改变已有恢复键。
-- name: WorkerMigrationRecord :one
SELECT jsonb_build_object('ID',id,'OldPath',"oldPath",'NewPath',"newPath")FROM move_history WHERE "entityId"=$1 AND "pathType"=$2 LIMIT 1;
-- name: CreateWorkerMigrationRecord :one
INSERT INTO move_history("entityId","pathType","oldPath","newPath")VALUES($1,$2,$3,$4)RETURNING jsonb_build_object('ID',id,'OldPath',"oldPath",'NewPath',"newPath");
-- 保留原set(id=id,oldPath,newPath)，包含UPDATE OF id触发器语义。
-- name: UpdateWorkerMigrationRecord :one
UPDATE move_history SET id=$1,"oldPath"=$2,"newPath"=$3 WHERE id=$1 RETURNING jsonb_build_object('ID',id,'OldPath',"oldPath",'NewPath',"newPath");
-- name: DeleteWorkerMigrationRecord :one
DELETE FROM move_history WHERE id=$1 RETURNING true::bool;
-- 原upsertFile未指定edited，采用默认false，并仅覆盖path，不覆盖透明/渐进标志。
-- name: SaveWorkerMigrationAssetPath :exec
INSERT INTO asset_file("assetId",type,path)VALUES($1,$2,$3)ON CONFLICT("assetId",type,"isEdited")DO UPDATE SET path=excluded.path;
-- 原PersonRepository.update同时设置传入owner/group并要求返回一行。
-- name: SaveWorkerMigrationPersonPath :one
UPDATE person SET "ownerId"=$1,"personGroupId"=$2,"thumbnailPath"=$3 WHERE "ownerId"=$1 AND "personGroupId"=$2 RETURNING true::bool;
