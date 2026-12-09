-- 原900会话锁，需与进程本地串行门合用，避免等待锁占满业务池。
-- name: LockWorkerFacialRecognition :exec
SELECT pg_advisory_lock(900);
-- name: UnlockWorkerFacialRecognition :exec
SELECT pg_advisory_unlock(900);
-- 原单脸只排除deletedAt，不按isVisible或资产visibility删行；缺关联用户时Asset为NULL。
-- name: WorkerRecognitionFace :one
SELECT jsonb_build_object('ID',f.id,'SourceType',f."sourceType",'PersonGroupID',f."personGroupId",'Embedding',(SELECT embedding::text FROM face_search WHERE "faceId"=f.id),'Asset',(SELECT jsonb_build_object('OwnerID',a."ownerId",'ClusterGroupID',u."clusterGroupId",'Visibility',a.visibility,'FileCreatedAt',a."fileCreatedAt")FROM asset a JOIN "user" u ON u.id=a."ownerId" WHERE a.id=f."assetId"))FROM asset_face f WHERE f.id=$1 AND f."deletedAt" IS NULL;
-- 原searchFaces先LIMIT再阈值，人物任意owner版本出生日期晚于资产日期都会排除该组；不额外过滤隐藏/已删除脸。
-- name: SearchWorkerRecognitionFaces :many
WITH cte AS(SELECT f.id,f."personGroupId",fs.embedding <=> sqlc.arg(embedding)::vector AS distance FROM asset_face f JOIN asset a ON a.id=f."assetId" JOIN face_search fs ON fs."faceId"=f.id WHERE a."ownerId" IN(SELECT id FROM "user" WHERE "clusterGroupId"=sqlc.arg(cluster_group_id)::uuid) AND a."deletedAt" IS NULL AND (NOT sqlc.arg(has_person)::bool OR f."personGroupId" IS NOT NULL) AND NOT EXISTS(SELECT 1 FROM person p WHERE p."personGroupId"=f."personGroupId" AND p."birthDate">sqlc.arg(min_birth_date)::timestamptz) ORDER BY distance LIMIT sqlc.arg(num_results)::int)SELECT id,"personGroupId"FROM cte WHERE distance<=sqlc.arg(max_distance)::double precision;
-- name: WorkerRecognitionLatestFaceDate :one
SELECT COALESCE(MAX("facesRecognizedAt")::text,'') FROM asset_job_status;
-- name: SetWorkerRecognitionLastRun :exec
INSERT INTO system_metadata(key,value)VALUES('facial-recognition-state',jsonb_build_object('lastRun',sqlc.arg(last_run)::text))ON CONFLICT(key)DO UPDATE SET value=excluded.value;
-- 原force只解关联ML；cluster为空时不限组，不限制资产删除/visibility或face状态。
-- name: UnassignWorkerRecognitionFaces :exec
UPDATE asset_face f SET "personGroupId"=NULL FROM asset a WHERE f."assetId"=a.id AND f."sourceType"='machine-learning' AND (sqlc.arg(cluster_group_id)::text='' OR a."ownerId" IN(SELECT id FROM "user" WHERE "clusterGroupId"=NULLIF(sqlc.arg(cluster_group_id)::text,'')::uuid));
-- name: CreateWorkerRecognitionGroup :one
INSERT INTO person_group("clusterGroupId")SELECT u."clusterGroupId" FROM "user" u WHERE u.id=$1 RETURNING person_group.id;
-- 原返回对象未被业务使用，此处只投影有无人物版本，不装配sharing子查询。
-- name: WorkerRecognitionPersonExists :one
SELECT EXISTS(SELECT 1 FROM person WHERE "ownerId"=sqlc.arg(owner_id)::uuid AND "personGroupId"=sqlc.arg(person_group_id)::uuid);
-- name: CreateWorkerRecognitionPerson :exec
INSERT INTO person("ownerId","faceAssetId","personGroupId")VALUES(sqlc.arg(owner_id)::uuid,sqlc.arg(face_id)::uuid,sqlc.arg(person_group_id)::uuid);
-- name: AssignWorkerRecognitionFace :exec
UPDATE asset_face f SET "personGroupId"=sqlc.arg(person_group_id)::uuid FROM asset a WHERE f."assetId"=a.id AND f.id=sqlc.arg(face_id)::uuid;
