package postgres

// 单簿优先，inherit 显式恢复分组默认值。旧版关闭标记在没有新设置时继续生效。
// $1 始终是当前用户，与目录、未整理、共享快照和归档纠正共用。
const disabledPresets = `
 SELECT p.id::text FROM fork_search_preset p
 LEFT JOIN fork_search_preset_folder f ON f.id=p."folderId" AND f."userId"=p."userId"
 LEFT JOIN user_metadata o ON o."userId"=p."userId" AND o.key='fork-browse:album-organization'
 LEFT JOIN user_metadata legacy ON legacy."userId"=p."userId" AND legacy.key='fork-keep-pending:'||p.id::text
 WHERE p."userId"=$1 AND coalesce(nullif(coalesce(o.value->>('smart:'||p.id::text),
 CASE WHEN legacy.key IS NOT NULL THEN 'false' END),'inherit'),
 o.value->>('group:'||btrim(f.name)), 'true')='false'`

// 共享副本跟随来源智能相簿，避免关闭后仍由普通相簿成员表排除同一照片。
const disabledAlbums = `
 WITH mirrors AS (
 SELECT value->>'albumId' AS album, substr(key,length('fork-smart-share:')+1) AS preset
 FROM user_metadata WHERE "userId"=$1 AND key LIKE 'fork-smart-share:%' AND value->>'albumId' IS NOT NULL)
 SELECT album FROM mirrors WHERE preset IN (` + disabledPresets + `)
 UNION ALL
 SELECT a.id::text FROM album a JOIN user_metadata o ON o."userId"=$1 AND o.key='fork-browse:album-organization'
 WHERE a."deletedAt" IS NULL AND a.id::text NOT IN (SELECT album FROM mirrors)
 AND coalesce(nullif(o.value->>('album:'||a.id::text),'inherit'),
 o.value->>('group:'||btrim(a."customGroupName")), 'true')='false'`
