-- 原生成快照：EXIF为inner join，视频为left join；文件/编辑子查询保留源排序与未过滤的删除状态。
-- name: WorkerThumbnailAssetSnapshot :one
SELECT jsonb_build_object(
 'ID',a.id,'OwnerID',a."ownerId",'Type',a.type,'Visibility',a.visibility,'OriginalPath',a."originalPath",'OriginalFileName',a."originalFileName",
 'CaptureRevision',fork_capture_revision(a)::text,
 'BackupChecksum',encode(a."backupChecksum",'base64'),'Thumbhash',encode(a.thumbhash,'base64'),
 'Files',COALESCE((SELECT jsonb_agg(jsonb_build_object('ID',f.id,'AssetID',f."assetId",'Type',f.type,'Path',f.path,'IsEdited',f."isEdited",'IsProgressive',f."isProgressive",'IsTransparent',f."isTransparent"))FROM asset_file f WHERE f."assetId"=a.id AND f.type IN('thumbnail','preview','fullsize')),'[]'::jsonb),
 'Edits',COALESCE((SELECT jsonb_agg(jsonb_build_object('action',ed.action,'parameters',ed.parameters))FROM asset_edit ed WHERE ed."assetId"=a.id),'[]'::jsonb),
 'Exif',jsonb_build_object('Width',COALESCE(e."exifImageWidth",0),'Height',COALESCE(e."exifImageHeight",0),'Orientation',e.orientation,'Colorspace',e.colorspace,'ProfileDescription',e."profileDescription",'ProjectionType',e."projectionType",'BitsPerSample',e."bitsPerSample"),
 'Video',CASE WHEN v."assetId"IS NULL THEN NULL ELSE jsonb_build_object('Width',COALESCE(e."exifImageWidth",0),'Height',COALESCE(e."exifImageHeight",0),'Rotation',CASE e.orientation WHEN '6' THEN -90 WHEN '8' THEN 90 WHEN '3' THEN 180 ELSE 0 END,'Index',v.index,'ColorPrimaries',v."colorPrimaries",'ColorMatrix',v."colorMatrix",'ColorTransfer',v."colorTransfer",'CodecName',v."codecName",'FormatName',v."formatName",'PixelFormat',v."pixelFormat")END)
FROM asset a JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN asset_video v ON v."assetId"=a.id WHERE a.id=$1;

-- 原脸读取没有visible限制，按X1排序；分享对象没有被本业务使用。
-- name: WorkerThumbnailFaceVisibility :many
SELECT jsonb_build_object('ID',id,'IsVisible',"isVisible",'X1',"boundingBoxX1",'Y1',"boundingBoxY1",'X2',"boundingBoxX2",'Y2',"boundingBoxY2",'Width',"imageWidth",'Height',"imageHeight")FROM asset_face WHERE "assetId"=$1 AND "deletedAt"IS NULL ORDER BY "boundingBoxX1";
-- 原OCR传入空options，返回全部且无排序；json保留real的JS文本精度。
-- name: WorkerThumbnailOCRVisibility :many
SELECT jsonb_build_object('ID',id,'Text',text,'IsVisible',"isVisible",'X1',x1,'Y1',y1,'X2',x2,'Y2',y2,'X3',x3,'Y3',y3,'X4',x4,'Y4',y4)FROM asset_ocr WHERE "assetId"=$1;
-- 原文件替换以asset/type/edited冲突键更新，未显式改更新时间等触发器字段。
-- name: UpsertWorkerThumbnailFiles :exec
INSERT INTO asset_file("assetId",type,path,"isEdited","isProgressive","isTransparent")
SELECT x."AssetID"::uuid,x."Type",x."Path",x."IsEdited",x."IsProgressive",x."IsTransparent" FROM jsonb_to_recordset(sqlc.arg(files)::jsonb)AS x("AssetID"text,"Type"text,"Path"text,"IsEdited"boolean,"IsProgressive"boolean,"IsTransparent"boolean)
ON CONFLICT("assetId",type,"isEdited")DO UPDATE SET path=excluded.path,"isProgressive"=excluded."isProgressive","isTransparent"=excluded."isTransparent";
-- 原deleteFiles按主键删除，媒体删除由之后的FileDelete独立排队。
-- name: DeleteWorkerThumbnailFiles :exec
DELETE FROM asset_file WHERE id=ANY(sqlc.arg(ids)::uuid[]);
-- 原哈希与宽高分开更新，保留每次asset触发器语义。
-- name: SaveWorkerThumbnailHash :exec
UPDATE asset SET thumbhash=sqlc.arg(hash)::bytea WHERE id=sqlc.arg(id)::uuid;
-- name: SaveWorkerThumbnailDimensions :exec
UPDATE asset SET width=sqlc.arg(width)::integer,height=sqlc.arg(height)::integer WHERE id=sqlc.arg(id)::uuid;
