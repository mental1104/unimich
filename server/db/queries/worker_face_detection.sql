-- 原 getForDetectFacesJob 的 EXIF 内连接不能省略；仅投影算法使用字段，全部旧脸包括 hidden/deleted。
-- name: WorkerFaceDetectionAsset :one
SELECT jsonb_build_object('ID',a.id,'Visibility',a.visibility,'Preview',(SELECT f.path FROM asset_file f WHERE f."assetId"=a.id AND f.type='preview' ORDER BY f."isEdited" DESC LIMIT 1),'Faces',COALESCE((SELECT jsonb_agg(jsonb_build_object('ID',f.id,'SourceType',f."sourceType",'PersonGroupID',f."personGroupId",'ImageWidth',f."imageWidth",'ImageHeight',f."imageHeight",'BoundingBoxX1',f."boundingBoxX1",'BoundingBoxY1',f."boundingBoxY1",'BoundingBoxX2',f."boundingBoxX2",'BoundingBoxY2',f."boundingBoxY2"))FROM asset_face f WHERE f."assetId"=a.id),'[]'::jsonb))FROM asset a JOIN asset_exif e ON e."assetId"=a.id WHERE a.id=$1;
-- name: DeleteWorkerMachineLearningFaces :exec
WITH cleared AS (DELETE FROM fork_asset_task_status WHERE "taskName" LIKE 'facial-recognition:%')
DELETE FROM asset_face WHERE "sourceType"='machine-learning';
-- 保留单个 CTE 语句的原子性：先新增，待删脸在有新增时依赖 added，embedding 是 INSERT 而非 upsert。
-- name: RefreshWorkerDetectedFaces :exec
WITH added AS(INSERT INTO asset_face(id,"assetId","imageWidth","imageHeight","boundingBoxX1","boundingBoxY1","boundingBoxX2","boundingBoxY2") SELECT id,"assetId","imageWidth","imageHeight","boundingBoxX1","boundingBoxY1","boundingBoxX2","boundingBoxY2" FROM jsonb_to_recordset(sqlc.arg(added)::jsonb) AS f(id uuid,"assetId" uuid,"imageWidth" integer,"imageHeight" integer,"boundingBoxX1" integer,"boundingBoxY1" integer,"boundingBoxX2" integer,"boundingBoxY2" integer) RETURNING id), removed AS(DELETE FROM asset_face WHERE id=ANY(sqlc.arg(removed)::uuid[]) AND (jsonb_array_length(sqlc.arg(added)::jsonb)=0 OR EXISTS(SELECT FROM added)) RETURNING id,"assetId"),
 cleared AS (DELETE FROM fork_asset_task_status t USING removed r WHERE t."assetId"=r."assetId" AND t."taskName"='facial-recognition:' || r.id::text), added_embeddings AS(INSERT INTO face_search("faceId",embedding) SELECT "faceId",embedding::vector FROM jsonb_to_recordset(sqlc.arg(embeddings)::jsonb) AS f("faceId" uuid,embedding text)) SELECT 1;
-- name: MarkWorkerFacesDetected :exec
INSERT INTO asset_job_status("assetId","facesRecognizedAt")VALUES(sqlc.arg(asset_id)::uuid,sqlc.arg(now)::timestamptz)ON CONFLICT("assetId")DO UPDATE SET "facesRecognizedAt"=excluded."facesRecognizedAt";
-- 原普通阶段账本保留 attempts，递增代次，不使用 metadata 的 attempt 重置。
-- name: QueueWorkerFaceDetectionTasks :exec
INSERT INTO fork_asset_task_status("assetId","taskName",status,"queuedAt") SELECT DISTINCT unnest(sqlc.arg(ids)::uuid[]),'face-detection','queued',sqlc.arg(now)::timestamptz ON CONFLICT("assetId","taskName") DO UPDATE SET status='queued',generation=fork_asset_task_status.generation+1,"queuedAt"=excluded."queuedAt","startedAt"=NULL,"completedAt"=NULL,"failedAt"=NULL,"errorMessage"=NULL,"updatedAt"=excluded."queuedAt";
