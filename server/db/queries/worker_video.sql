-- 原单视频查询要求asset为VIDEO且inner EXIF/video；不额外过滤hidden或soft-delete。
-- name: WorkerVideoAssetSnapshot :one
SELECT jsonb_build_object('ID',a.id,'OwnerID',a."ownerId",'OriginalPath',a."originalPath",
 'Files',COALESCE((SELECT jsonb_agg(jsonb_build_object('ID',f.id,'Path',f.path,'Type',f.type,'IsEdited',f."isEdited"))FROM asset_file f WHERE f."assetId"=a.id),'[]'::jsonb),
 'Video',jsonb_build_object('Index',v.index,'Width',COALESCE(e."exifImageWidth",0),'Height',COALESCE(e."exifImageHeight",0),'Rotation',CASE e.orientation WHEN '6'THEN -90 WHEN '8'THEN 90 WHEN '3'THEN 180 ELSE 0 END,'Bitrate',v.bitrate,'FrameCount',v."frameCount",'ColorPrimaries',v."colorPrimaries",'ColorTransfer',v."colorTransfer",'ColorMatrix',v."colorMatrix",'CodecName',v."codecName",'PixelFormat',v."pixelFormat"),
 'Audio',CASE WHEN au."assetId"IS NULL THEN NULL ELSE jsonb_build_object('Index',au.index,'CodecName',au."codecName")END,
 'Format',jsonb_build_object('FormatName',v."formatName",'FormatLongName',v."formatLongName"))
FROM asset a JOIN asset_exif e ON e."assetId"=a.id JOIN asset_video v ON v."assetId"=a.id LEFT JOIN asset_audio au ON au."assetId"=a.id WHERE a.id=$1 AND a.type='VIDEO';

-- 仅原enabled队列生产才调用；保留attempts并重置本代状态，失败不撤回已提交批次。
-- name: QueueWorkerVideoTasks :exec
INSERT INTO fork_asset_task_status("assetId","taskName",status,"queuedAt")SELECT DISTINCT unnest(sqlc.arg(ids)::uuid[]),'video-encoding','queued',sqlc.arg(now)::timestamptz ON CONFLICT("assetId","taskName")DO UPDATE SET status='queued',generation=fork_asset_task_status.generation+1,"queuedAt"=excluded."queuedAt","startedAt"=NULL,"completedAt"=NULL,"failedAt"=NULL,"errorMessage"=NULL,"updatedAt"=excluded."queuedAt";
-- 原upsertFile默认未编辑，冲突只改变路径，其他文件标志仍由原默认值/触发器维护。
-- name: UpsertWorkerVideoFile :exec
INSERT INTO asset_file("assetId",type,path,"isEdited")VALUES(sqlc.arg(asset_id)::uuid,'encoded_video',sqlc.arg(path)::text,false)ON CONFLICT("assetId",type,"isEdited")DO UPDATE SET path=excluded.path;
-- 原先FileDelete排队成功后才独立删除登记，失败仍保留之前派发。
-- name: DeleteWorkerVideoFile :exec
DELETE FROM asset_file WHERE id=$1;
