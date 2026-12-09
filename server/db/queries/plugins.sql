-- 显式投影原公开字段，不加载 wasmBytes、sha256hash、allowedHosts 或 enabled 等未返回字段。
-- 原 search 忽略 enabled；空文本由 HTTP 层按源 truthy 条件处理为未筛选。
-- name: Plugins :many
SELECT jsonb_build_object('id',p.id,'name',p.name,'title',p.title,'description',p.description,'author',p.author,'version',p.version,'createdAt',p."createdAt",'updatedAt',p."updatedAt",'templates',p.templates,
'methods',coalesce((SELECT jsonb_agg(jsonb_build_object('key',p.name||'#'||m.name,'name',m.name,'title',m.title,'description',m.description,'types',m.types,'hostFunctions',m."hostFunctions",'uiHints',m."uiHints",'schema',m.schema)) FROM plugin_method m WHERE m."pluginId"=p.id),'[]'::jsonb))::jsonb AS plugin
FROM plugin p WHERE (sqlc.narg(id)::uuid IS NULL OR p.id=sqlc.narg(id)::uuid)
AND (sqlc.narg(name)::text IS NULL OR p.name=sqlc.narg(name)::text)
AND (sqlc.narg(title)::text IS NULL OR p.title=sqlc.narg(title)::text)
AND (sqlc.narg(description)::text IS NULL OR p.description=sqlc.narg(description)::text)
AND (sqlc.narg(version)::text IS NULL OR p.version=sqlc.narg(version)::text) ORDER BY p.name;

-- name: PluginMethods :many
SELECT jsonb_build_object('key',p.name||'#'||m.name,'name',m.name,'title',m.title,'description',m.description,'types',m.types,'hostFunctions',m."hostFunctions",'uiHints',m."uiHints",'schema',m.schema)::jsonb AS method
FROM plugin_method m JOIN plugin p ON p.id=m."pluginId" WHERE (sqlc.narg(id)::uuid IS NULL OR m.id=sqlc.narg(id)::uuid)
AND (sqlc.narg(name)::text IS NULL OR m.name=sqlc.narg(name)::text)
AND (sqlc.narg(title)::text IS NULL OR m.title=sqlc.narg(title)::text)
AND (sqlc.narg(description)::text IS NULL OR m.description=sqlc.narg(description)::text)
AND (sqlc.narg(plugin_name)::text IS NULL OR p.name=sqlc.narg(plugin_name)::text)
AND (sqlc.narg(plugin_version)::text IS NULL OR p.version=sqlc.narg(plugin_version)::text)
-- 源 Kysely 把 [type] 绑定为标量而非 PG 数组，当前唯一合法值 AssetV1 因 malformed array literal 返回 500。
-- 保留真实标量到数组解析边界，不在重构中静默修复这一已发布行为；由应用映射原操作错误消息。
AND (sqlc.narg(type)::text IS NULL OR m.types @> (sqlc.narg(type)::text)::varchar[]) ORDER BY m.name;
