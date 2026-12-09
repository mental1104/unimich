-- 已启用工作流和步骤按原 order 加载，不额外过滤插件启用状态。
-- name: WorkerWorkflowRun :one
SELECT jsonb_build_object('id',w.id,'trigger',w.trigger,'logging',w.logging,'steps',coalesce((SELECT jsonb_agg(jsonb_build_object('id',s.id,'config',s.config,'pluginId',m."pluginId",'methodName',m.name,'types',m.types,'hostFunctions',m."hostFunctions",'allowedHosts',m."allowedHosts") ORDER BY s."order") FROM workflow_step s JOIN plugin_method m ON m.id=s."pluginMethodId" WHERE s."workflowId"=w.id AND s.enabled=true),'[]'::jsonb))::jsonb AS run
FROM workflow w WHERE w.id=sqlc.arg(id)::uuid AND w.enabled=true;

-- 资产主字段由独立行投影；字节保持 Node Buffer JSON，嵌套 EXIF/tag 保持 PG 原 JSON 日期格式。
-- name: WorkerWorkflowAsset :one
SELECT jsonb_build_object('id',a.id,'ownerId',a."ownerId",'stackId',a."stackId",'livePhotoVideoId',a."livePhotoVideoId",'libraryId',a."libraryId",'duplicateId',a."duplicateId",'createdAt',a."createdAt",'updatedAt',a."updatedAt",'deletedAt',a."deletedAt",'fileCreatedAt',a."fileCreatedAt",'fileModifiedAt',a."fileModifiedAt",'localDateTime',a."localDateTime",'type',a.type,'status',a.status,'visibility',a.visibility,'duration',a.duration,'originalPath',a."originalPath",'originalFileName',a."originalFileName",'isOffline',a."isOffline",'isFavorite',a."isFavorite",'isExternal',a."isExternal",'isEdited',a."isEdited")||jsonb_build_object('checksum',jsonb_build_object('type','Buffer','data',coalesce((SELECT jsonb_agg(get_byte(a.checksum,n)) FROM generate_series(0,octet_length(a.checksum)-1) n),'[]'::jsonb)),'tags',coalesce((SELECT jsonb_agg(jsonb_build_object('id',t.id,'value',t.value,'createdAt',t."createdAt",'updatedAt',t."updatedAt",'color',t.color,'parentId',t."parentId")) FROM tag t JOIN tag_asset ta ON ta."tagId"=t.id WHERE ta."assetId"=a.id),'[]'::jsonb),'exifInfo',(SELECT to_jsonb(exif) FROM (SELECT e.make,e.model,e.orientation,e."dateTimeOriginal",e."modifyDate",e."exifImageWidth",e."exifImageHeight",e."fileSizeInByte",e."lensModel",e."fNumber",e."focalLength",e.iso,e.latitude,e.longitude,e.city,e.state,e.country,e.description,e.fps,e."exposureTime",e."livePhotoCID",e."timeZone",e."projectionType",e."profileDescription",e.colorspace,e."bitsPerSample",e."autoStackId",e.rating,e.tags,e."updatedAt" FROM asset_exif e WHERE e."assetId"=a.id) exif))
||CASE WHEN sqlc.arg(trigger)::text='AssetOcrExtraction' THEN jsonb_build_object('ocr',coalesce((SELECT jsonb_agg(jsonb_build_object('text',o.text,'textScore',o."textScore",'boxScore',o."boxScore")) FROM asset_ocr o WHERE o."assetId"=a.id AND o."isVisible"=true),'[]'::jsonb)) ELSE '{}'::jsonb END AS asset
FROM asset a
WHERE a.id=sqlc.arg(id)::uuid;

-- 配置单独提交，与之前成功的资产编辑不构成原子事务。
-- name: WorkerWorkflowConfig :exec
UPDATE workflow_step SET config=sqlc.arg(config)::jsonb WHERE id=sqlc.arg(id)::uuid;

-- 日志只记录真实执行结果，未启用 logging 时由应用完全跳过。
-- name: WorkerWorkflowLog :exec
INSERT INTO workflow_log ("workflowId","workflowStepId","triggerDataId","runId",result) VALUES(sqlc.arg(workflow_id)::uuid,sqlc.narg(step_id)::uuid,sqlc.arg(entity_id)::uuid,sqlc.arg(run_id)::uuid,sqlc.arg(result)::text);

-- 加载启用插件，方法只投影启用两种宿主能力实例所需字段。
-- name: WorkerWorkflowPlugins :many
SELECT p.id,p.name,p.version,p."wasmBytes",coalesce((SELECT jsonb_agg(jsonb_build_object('methodName',m.name,'hostFunctions',m."hostFunctions")) FROM plugin_method m WHERE m."pluginId"=p.id),'[]'::jsonb)::jsonb AS methods FROM plugin p WHERE p.enabled=true;

-- 按原 DatabaseLock.PluginImport=666 获取会话锁；适配器必须在同一连接释放。
-- name: WorkerWorkflowImportLock :exec
SELECT pg_advisory_lock(666);
-- name: WorkerWorkflowImportUnlock :exec
SELECT pg_advisory_unlock(666);

-- 原始清单字节摘要已存在时跳过读取 WASM；不按 WASM 文件内容重新判定。
-- name: WorkerWorkflowManifestKnown :one
SELECT EXISTS(SELECT 1 FROM plugin WHERE "sha256hash"=sqlc.arg(hash)::bytea)::boolean;

-- 原冲突目标是 name/version，而不是单独 name；冲突更新不重新启用停用插件。
-- name: WorkerWorkflowImportPlugin :one
INSERT INTO plugin(enabled,name,title,description,author,version,templates,"wasmBytes","sha256hash")
VALUES(true,sqlc.arg(name)::text,sqlc.arg(title)::text,sqlc.arg(description)::text,sqlc.arg(author)::text,sqlc.arg(version)::text,sqlc.arg(templates)::jsonb,sqlc.arg(wasm)::bytea,sqlc.arg(hash)::bytea)
ON CONFLICT(name,version)DO UPDATE SET title=excluded.title,description=excluded.description,author=excluded.author,version=excluded.version,templates=excluded.templates,"wasmBytes"=excluded."wasmBytes","sha256hash"=excluded."sha256hash"
RETURNING id;

-- 只有方法非空时执行 prune，空方法清单沿原行为保留旧方法。
-- name: WorkerWorkflowPruneMethods :exec
DELETE FROM plugin_method WHERE "pluginId"=sqlc.arg(plugin_id)::uuid AND NOT(name=ANY(sqlc.arg(names)::text[]));

-- 一次批量插入保留重复方法名的同语句冲突错误和整个插件事务回滚。
-- name: WorkerWorkflowImportMethods :exec
INSERT INTO plugin_method("pluginId",name,title,description,types,"hostFunctions","allowedHosts",schema,"uiHints")
SELECT sqlc.arg(plugin_id)::uuid,m.name,m.title,m.description,ARRAY(SELECT jsonb_array_elements_text(m.types)),m."hostFunctions",ARRAY(SELECT jsonb_array_elements_text(m."allowedHosts")),CASE WHEN m.schema='null'::jsonb THEN NULL ELSE m.schema END,ARRAY(SELECT jsonb_array_elements_text(coalesce(m."uiHints",'[]'::jsonb)))
FROM jsonb_to_recordset(sqlc.arg(methods)::jsonb)AS m(name text,title text,description text,types jsonb,"hostFunctions" boolean,"allowedHosts" jsonb,schema jsonb,"uiHints" jsonb)
ON CONFLICT("pluginId",name)DO UPDATE SET "pluginId"=excluded."pluginId",name=excluded.name,title=excluded.title,description=excluded.description,types=excluded.types,"hostFunctions"=excluded."hostFunctions","allowedHosts"=excluded."allowedHosts",schema=excluded.schema,"uiHints"=excluded."uiHints";
