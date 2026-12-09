-- name: WorkflowOwned :one
SELECT EXISTS(SELECT 1 FROM workflow WHERE id=$1 AND "ownerId"=$2)::boolean;

-- 步骤和公开插件名称一次投影，避免按步骤逐条读取；外层日期由 HTTP 转换为 JS 毫秒格式。
-- name: ReadWorkflows :many
SELECT (to_jsonb(w)||jsonb_build_object('steps',coalesce((SELECT jsonb_agg(jsonb_build_object('method',p.name||'#'||m.name,'config',s.config,'enabled',s.enabled) ORDER BY s."order") FROM workflow_step s JOIN plugin_method m ON m.id=s."pluginMethodId" JOIN plugin p ON p.id=m."pluginId" WHERE s."workflowId"=w.id),'[]'::jsonb)))::jsonb AS workflow
 FROM workflow w WHERE (sqlc.narg(owner)::uuid IS NULL OR w."ownerId"=sqlc.narg(owner)::uuid)
 AND (sqlc.narg(id)::uuid IS NULL OR w.id=sqlc.narg(id)::uuid) AND (sqlc.narg(trigger)::text IS NULL OR w.trigger=sqlc.narg(trigger)::text)
 AND (sqlc.narg(enabled)::boolean IS NULL OR w.enabled=sqlc.narg(enabled)::boolean) ORDER BY w."createdAt" DESC;

-- name: CreateWorkflow :one
INSERT INTO workflow("ownerId",trigger,name,description,enabled,logging) VALUES(sqlc.arg(owner)::uuid,sqlc.arg(trigger)::text,sqlc.narg(name)::text,sqlc.narg(description)::text,coalesce(sqlc.narg(enabled)::boolean,true),coalesce(sqlc.narg(logging)::boolean,false)) RETURNING id;

-- 应用/适配器仅在 DTO 有父记录字段时调用，空对象或仅 steps 不刷新父更新时间。
-- name: UpdateWorkflow :exec
UPDATE workflow SET trigger=coalesce(sqlc.narg(trigger)::text,trigger),name=CASE WHEN sqlc.arg(set_name)::boolean THEN sqlc.narg(name)::text ELSE name END,
description=CASE WHEN sqlc.arg(set_description)::boolean THEN sqlc.narg(description)::text ELSE description END,enabled=coalesce(sqlc.narg(enabled)::boolean,enabled),logging=coalesce(sqlc.narg(logging)::boolean,logging) WHERE id=sqlc.arg(id)::uuid;

-- name: ClearWorkflowSteps :exec
DELETE FROM workflow_step WHERE "workflowId"=$1;

-- name: InsertWorkflowStep :exec
INSERT INTO workflow_step("workflowId","pluginMethodId",config,enabled,"order") VALUES($1,$2,$3,$4,$5);

-- name: DeleteWorkflow :exec
DELETE FROM workflow WHERE id=$1;

-- name: ClearWorkflowLogs :exec
DELETE FROM workflow_log WHERE "workflowId"=$1;

-- 原 getForValidation 不按 plugin.enabled 过滤，也不校验方法配置 schema；只核查方法及类型兼容。
-- name: WorkflowMethods :many
SELECT m.id,m.name,p.name AS plugin_name,m.types FROM plugin_method m JOIN plugin p ON p.id=m."pluginId";

-- name: WorkflowLogs :many
SELECT jsonb_build_object('id',l.id,'createdAt',l."createdAt",'result',l.result,'triggerDataId',l."triggerDataId",'step',
(SELECT jsonb_build_object('index',s."order",'method',m."pluginId"||'#'||m.name) FROM workflow_step s JOIN plugin_method m ON m.id=s."pluginMethodId" WHERE s.id=l."workflowStepId"))::jsonb AS log
 FROM workflow_log l WHERE l."workflowId"=sqlc.arg(id)::uuid AND (sqlc.narg(result)::text IS NULL OR l.result=sqlc.narg(result)::text)
 AND (sqlc.narg(before)::timestamptz IS NULL OR l."createdAt"<sqlc.narg(before)::timestamptz) ORDER BY l."createdAt" DESC LIMIT sqlc.arg(take)::bigint;

-- 原触发器生产者会为 disabled 工作流也入队，worker 再检查 enabled；不得在此过滤改变队列行为。
-- name: WorkflowTriggerIDs :many
SELECT id FROM workflow WHERE "ownerId"=$1 AND trigger=$2 ORDER BY "createdAt" DESC;
