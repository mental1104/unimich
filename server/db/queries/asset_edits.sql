-- name: AssetEditState :one
SELECT a.type,a."livePhotoVideoId",a."originalPath",a."originalFileName",e."exifImageWidth",e."exifImageHeight",e.orientation,e."projectionType"
 FROM asset a JOIN asset_exif e ON e."assetId"=a.id WHERE a.id=$1;

-- name: ReadAssetEdits :many
SELECT id,action,parameters FROM asset_edit WHERE "assetId"=$1 ORDER BY sequence ASC;

-- replaceAll 适配器先删除再逐条插入，但两者均在同一个事务中；任一插入失败回滚全部编辑。
-- name: ClearAssetEdits :exec
DELETE FROM asset_edit WHERE "assetId"=$1;

-- name: InsertAssetEdit :one
INSERT INTO asset_edit("assetId",action,parameters,sequence) VALUES($1,$2,$3,$4) RETURNING id,action,parameters;
