-- 不排除软删除；原子查询只选未编辑 preview，重复引用同样触发 PostgreSQL scalar cardinality 错误。
-- name: WorkerOCRAsset :one
SELECT jsonb_build_object('OwnerID',a."ownerId",'Visibility',a.visibility,'PreviewFile',(SELECT f.path FROM asset_file f WHERE f."assetId"=a.id AND f.type='preview' AND NOT f."isEdited")) FROM asset a WHERE a.id=$1;

-- 两个 TRUNCATE 的事务由适配器提供，任何一步失败回滚全部清空。
-- name: DeleteWorkerOCRRows :exec
TRUNCATE asset_ocr;
-- name: DeleteWorkerOCRSearch :exec
TRUNCATE ocr_search;

-- 同一个数据修改 CTE 原子删除旧行、插入新行并更新搜索；不更新旧行的可见性或保留旧 ID。
-- name: SaveWorkerOCR :exec
WITH deleted_ocr AS(DELETE FROM asset_ocr WHERE "assetId"=sqlc.arg(asset_id)::uuid),
inserted_ocr AS(INSERT INTO asset_ocr("assetId",x1,y1,x2,y2,x3,y3,x4,y4,"boxScore","textScore",text) SELECT sqlc.arg(asset_id)::uuid,(v->>'X1')::real,(v->>'Y1')::real,(v->>'X2')::real,(v->>'Y2')::real,(v->>'X3')::real,(v->>'Y3')::real,(v->>'X4')::real,(v->>'Y4')::real,(v->>'BoxScore')::real,(v->>'TextScore')::real,v->>'Text' FROM jsonb_array_elements(sqlc.arg(rows)::jsonb)v),
inserted_search AS(INSERT INTO ocr_search("assetId",text) SELECT sqlc.arg(asset_id)::uuid,sqlc.arg(search_text)::text WHERE jsonb_array_length(sqlc.arg(rows)::jsonb)>0 ON CONFLICT("assetId")DO UPDATE SET text=excluded.text),
deleted_search AS(DELETE FROM ocr_search WHERE "assetId"=sqlc.arg(asset_id)::uuid AND jsonb_array_length(sqlc.arg(rows)::jsonb)=0)
SELECT 1;

-- OCR 行与 ocrAt 分别提交，对应原方法部分成功时的重试边界。
-- name: MarkWorkerOCR :exec
INSERT INTO asset_job_status("assetId","ocrAt")VALUES(sqlc.arg(asset_id)::uuid,sqlc.arg(now)::timestamptz) ON CONFLICT("assetId")DO UPDATE SET "ocrAt"=excluded."ocrAt";

-- name: QueueWorkerOCRTasks :exec
INSERT INTO fork_asset_task_status("assetId","taskName",status,"queuedAt") SELECT DISTINCT unnest(sqlc.arg(ids)::uuid[]),'ocr','queued',sqlc.arg(now)::timestamptz ON CONFLICT("assetId","taskName") DO UPDATE SET status='queued',generation=fork_asset_task_status.generation+1,"queuedAt"=excluded."queuedAt","startedAt"=NULL,"completedAt"=NULL,"failedAt"=NULL,"errorMessage"=NULL,"updatedAt"=excluded."queuedAt";
