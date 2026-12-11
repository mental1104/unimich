-- 内容指纹锁为会话锁；文件验证不持有数据库事务，调用方必须在同一连接释放锁。
-- name: AcquireContentLock :exec
SELECT pg_advisory_lock(hashtextextended(sqlc.arg(lock_key)::text, 0));
-- name: ReleaseContentLock :one
SELECT pg_advisory_unlock(hashtextextended(sqlc.arg(lock_key)::text, 0));

-- name: FindContentObject :one
SELECT * FROM public.fork_content_object WHERE "fingerprintVersion"=$1 AND kind=$2 AND fingerprint=$3;
-- name: CreateContentObject :one
INSERT INTO public.fork_content_object ("fingerprintVersion",kind,format,fingerprint,path,"fileSHA256","byteSize")
VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING *;

-- 版本切换和物理回收同时锁定内容行；deleting 状态禁止新增引用。
-- name: LockReadyContent :one
SELECT id FROM public.fork_content_object WHERE id=$1 AND state='ready' FOR UPDATE;
-- name: LockContentAsset :one
SELECT id FROM public.asset WHERE id=$1 AND "ownerId"=$2 FOR UPDATE;
-- name: CurrentContentVersion :one
SELECT * FROM public.fork_asset_version WHERE "assetId"=$1 AND current;
-- name: RetainPreviousContentVersion :exec
UPDATE public.fork_asset_version SET current=false WHERE "assetId"=$1 AND current;
-- name: InsertContentVersion :one
INSERT INTO public.fork_asset_version ("assetId","contentId",revision,"fileSHA1","fileSHA256","fileSize",recovery)
VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id;

-- 回收必须先把无引用内容标成 deleting；此后新上传不能绑定，即使磁盘删除尚未完成。
-- name: BeginContentCollection :one
UPDATE public.fork_content_object o SET state='deleting'
WHERE o.id=$1 AND o.state='ready' AND NOT EXISTS (SELECT 1 FROM public.fork_asset_version v WHERE v."contentId"=o.id)
RETURNING path;
-- name: FinishContentCollection :execrows
DELETE FROM public.fork_content_object o WHERE o.id=$1 AND o.state='deleting'
AND NOT EXISTS (SELECT 1 FROM public.fork_asset_version v WHERE v."contentId"=o.id);
-- name: ContentReferenceCount :one
SELECT count(*) FROM public.fork_asset_version WHERE "contentId"=$1;
-- name: DeleteContentVersion :execrows
DELETE FROM public.fork_asset_version WHERE id=$1 AND "assetId"=$2;

-- name: ContentCatalogReady :one
SELECT EXISTS (SELECT 1 FROM public.fork_content_catalog c WHERE c."fingerprintVersion"=$1 AND c.ready AND c."verifiedAt" IS NOT NULL)
AND NOT EXISTS (
 SELECT 1 FROM public.asset a
 LEFT JOIN public.fork_content_index i ON i."assetId"=a.id AND i."fingerprintVersion"=$1
 WHERE i.status IS DISTINCT FROM 'ready' OR i.signature IS NULL
 OR (i.signature::jsonb ->> 'updateId') IS DISTINCT FROM a."updateId"::text
 OR NOT EXISTS (SELECT 1 FROM public.fork_asset_version v JOIN public.fork_content_object o ON o.id=v."contentId"
   WHERE v."assetId"=a.id AND v.current AND o.state='ready' AND o."fingerprintVersion"=$1
   AND o.kind=i.kind AND o.fingerprint=i.fingerprint AND v."fileSHA256"=i."fileSHA256")
);

-- 存量包含软删除与离线资产；不能以主时间线可见范围代替完整存储范围。
-- name: ContentInventorySources :many
SELECT a.id,a."ownerId",a."updateId",
COALESCE(o.path,(SELECT path FROM public.fork_iphone_source_snapshot WHERE "sourceId"=COALESCE(a."backupSourceId",a.id) AND checksum=a."contentChecksum"),a."originalPath")::text AS source_path,
COALESCE(v."fileSHA1",a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END)::bytea AS source_checksum,
COALESCE(v.recovery,a."backupMetadata")::bytea AS backup_metadata,a."isOffline",
(v.id IS NULL AND a."libraryId" IS NOT NULL AND a."backupChecksum" IS NULL AND a."contentChecksum" IS NULL)::boolean AS initial_checksum
FROM public.asset a LEFT JOIN public.fork_asset_version v ON v."assetId"=a.id AND v.current
LEFT JOIN public.fork_content_object o ON o.id=v."contentId"
WHERE a.id > sqlc.arg(after_id)::uuid ORDER BY a.id LIMIT sqlc.arg(page_size)::integer;

-- 写入前再次核对资产版本；扫描中发生替换的资产不能以旧证据标成 ready。
-- name: RecordContentInventory :execrows
INSERT INTO public.fork_content_index ("assetId","fingerprintVersion",status,signature,kind,format,fingerprint,"fileSHA1","fileSHA256","errorCode","checkedAt")
SELECT a.id,sqlc.arg(policy_version)::integer,sqlc.arg(status)::text,sqlc.narg(signature)::text,
sqlc.narg(kind)::text,sqlc.narg(format)::text,sqlc.narg(fingerprint)::text,sqlc.narg(file_sha1)::bytea,sqlc.narg(file_sha256)::bytea,sqlc.narg(error_code)::text,now()
FROM public.asset a WHERE a.id=sqlc.arg(asset_id)::uuid AND a."updateId"=sqlc.arg(update_id)::uuid
ON CONFLICT ("assetId","fingerprintVersion") DO UPDATE SET status=EXCLUDED.status,signature=EXCLUDED.signature,
-- 失败保留最后成功的方法及完整摘要；状态仍是 failed，不能冒充本次核验通过。
kind=COALESCE(EXCLUDED.kind,fork_content_index.kind),format=COALESCE(EXCLUDED.format,fork_content_index.format),fingerprint=COALESCE(EXCLUDED.fingerprint,fork_content_index.fingerprint),
"fileSHA1"=COALESCE(EXCLUDED."fileSHA1",fork_content_index."fileSHA1"),"fileSHA256"=COALESCE(EXCLUDED."fileSHA256",fork_content_index."fileSHA256"),"errorCode"=EXCLUDED."errorCode","checkedAt"=EXCLUDED."checkedAt"
-- 同一完整文件、同一规则版本不能在重入时静默换方法或指纹；跨进程同时写入也受此保护。
WHERE EXCLUDED.status<>'ready' OR fork_content_index."fileSHA256" IS DISTINCT FROM EXCLUDED."fileSHA256"
OR (fork_content_index.kind,fork_content_index.format,fork_content_index.fingerprint) IS NOT DISTINCT FROM (EXCLUDED.kind,EXCLUDED.format,EXCLUDED.fingerprint);

-- 只报告完整性，不打开全局门禁；指纹完成也不能替代读写/COW/回收入口兼容验收。
-- name: ContentInventoryPendingCount :one
SELECT count(*) FROM public.asset a LEFT JOIN public.fork_content_index i ON i."assetId"=a.id AND i."fingerprintVersion"=$1
WHERE (i.status IS DISTINCT FROM 'ready' OR i.signature IS NULL OR a."isOffline" OR octet_length(i."fileSHA256") IS DISTINCT FROM 32
 OR (i.signature::jsonb ->> 'path') IS DISTINCT FROM COALESCE((SELECT path FROM public.fork_iphone_source_snapshot WHERE "sourceId"=COALESCE(a."backupSourceId",a.id) AND checksum=a."contentChecksum"),a."originalPath")
 OR (COALESCE(a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END) IS NOT NULL
 AND i."fileSHA1" IS DISTINCT FROM COALESCE(a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END)))
AND NOT EXISTS (SELECT 1 FROM public.fork_asset_version v JOIN public.fork_content_object o ON o.id=v."contentId" WHERE v."assetId"=a.id AND v.current AND o.state='ready' AND o."fingerprintVersion"=$1);

-- 逻辑路径不替换成共用物理路径，既有 API 不暴露跨用户共用关系。
-- name: ContentForPath :many
SELECT o.*,v."fileSHA1" AS version_sha1,v."fileSHA256" AS version_sha256,v."fileSize",v.recovery,a."fileModifiedAt"
FROM public.asset a JOIN public.fork_asset_version v ON v."assetId"=a.id AND v.current
JOIN public.fork_content_object o ON o.id=v."contentId"
WHERE a."originalPath"=$1 LIMIT 2;

-- 仍由旧存储持有的资产必须全部有稳定索引；已绑定当前不可变版本的新增资产无需重复扫描。
-- name: LegacyContentInventory :many
SELECT a.id,a."ownerId",a."updateId",a."isOffline",(a."backupMetadata" IS NOT NULL)::boolean AS has_recovery,(a."libraryId" IS NULL AND a."backupChecksum" IS NULL)::boolean AS managed,
(a."libraryId" IS NOT NULL AND a."backupChecksum" IS NULL AND a."contentChecksum" IS NULL)::boolean AS initial_checksum,
COALESCE((SELECT path FROM public.fork_iphone_source_snapshot WHERE "sourceId"=COALESCE(a."backupSourceId",a.id) AND checksum=a."contentChecksum"),a."originalPath")::text AS source_path,
COALESCE(a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END)::bytea AS source_checksum,
i.status,i.signature,i.kind,i.format,i.fingerprint,i."fileSHA1",i."fileSHA256"
FROM public.asset a LEFT JOIN public.fork_content_index i ON i."assetId"=a.id AND i."fingerprintVersion"=$1
WHERE NOT EXISTS(SELECT 1 FROM public.fork_asset_version v JOIN public.fork_content_object o ON o.id=v."contentId" WHERE v."assetId"=a.id AND v.current AND o.state='ready');

-- name: ContentFeatureSealed :one
SELECT EXISTS(SELECT 1 FROM public.fork_content_catalog WHERE "fingerprintVersion"=$1 AND ready AND "verifiedAt" IS NOT NULL);

-- name: SealContentInventory :exec
INSERT INTO public.fork_content_catalog("fingerprintVersion",ready,"verifiedAt") VALUES($1,true,now())
ON CONFLICT("fingerprintVersion") DO UPDATE SET ready=true,"verifiedAt"=now(),generation=fork_content_catalog.generation+1;

-- 与现有 DatabaseLock.StorageTemplateMigration=420 协调首次迁入，防止旧模板任务搬动待回收路径。
-- name: AcquireContentTemplateLock :exec
SELECT pg_advisory_lock(420);
-- name: ReleaseContentTemplateLock :one
SELECT pg_advisory_unlock(420);

-- name: ContentInventoryGeneration :one
SELECT generation FROM public.fork_content_catalog WHERE "fingerprintVersion"=1 AND ready;
-- name: LockContentInventoryGeneration :one
SELECT generation FROM public.fork_content_catalog WHERE "fingerprintVersion"=1 AND ready FOR UPDATE;

-- 恢复配方仅在候选或变化文件上读取，门禁扫描不能把全库 EXIF 配方一次载入内存。
-- name: ContentLegacyRecovery :one
SELECT "backupMetadata" FROM public.asset WHERE id=$1;

-- 只读部署前核验兼容旧数据库，不能依赖尚未应用的内容表。
-- name: AuditContentSources :many
SELECT a.id,a."ownerId",a."updateId",
COALESCE((SELECT path FROM public.fork_iphone_source_snapshot WHERE "sourceId"=COALESCE(a."backupSourceId",a.id) AND checksum=a."contentChecksum"),a."originalPath")::text AS source_path,
COALESCE(a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END)::bytea AS source_checksum,
a."backupMetadata",a."isOffline",
(a."libraryId" IS NOT NULL AND a."backupChecksum" IS NULL AND a."contentChecksum" IS NULL)::boolean AS initial_checksum
FROM public.asset a WHERE a.id>sqlc.arg(after_id)::uuid ORDER BY a.id LIMIT sqlc.arg(page_size)::integer;

-- 持有证明内部候选；任何命中结果都不得在证明通过前进入 HTTP 响应。
-- name: ContentPossessionVersion :one
SELECT o.*,v."fileSHA1" AS version_sha1,v."fileSHA256" AS version_sha256,v."fileSize",v.recovery
FROM public.fork_asset_version v JOIN public.fork_content_object o ON o.id=v."contentId"
WHERE v."fileSHA256"=$1 AND v."fileSize"=$2 AND o.state='ready' ORDER BY v.current DESC LIMIT 1;

-- 临时照片范围：不封存全库；回收站和视频不参与候选，在线有效照片必须全部有证据。
-- name: PhotoInventoryPendingCount :one
SELECT count(*) FROM public.asset a LEFT JOIN public.fork_content_index i ON i."assetId"=a.id AND i."fingerprintVersion"=$1
WHERE a.type='IMAGE' AND a.status='active' AND a."deletedAt" IS NULL AND (i.status IS DISTINCT FROM 'ready' OR i.signature IS NULL OR (i.signature::jsonb ->> 'file') IS NULL OR octet_length(i."fileSHA1") IS DISTINCT FROM 20 OR i.kind IS NULL OR i.format IS NULL OR i.fingerprint IS NULL OR a."isOffline" OR octet_length(i."fileSHA256") IS DISTINCT FROM 32
 OR (i.signature::jsonb ->> 'path') IS DISTINCT FROM COALESCE((SELECT path FROM public.fork_iphone_source_snapshot WHERE "sourceId"=COALESCE(a."backupSourceId",a.id) AND checksum=a."contentChecksum"),a."originalPath")
 OR (COALESCE(a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END) IS NOT NULL
 AND i."fileSHA1" IS DISTINCT FROM COALESCE(a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END)))
AND NOT EXISTS (SELECT 1 FROM public.fork_asset_version v JOIN public.fork_content_object o ON o.id=v."contentId" WHERE v."assetId"=a.id AND v.current AND o.state='ready' AND o."fingerprintVersion"=$1);

-- 只加载本次指纹命中的照片，避免每次上传读取并 stat 全库。命中后仍验证实际文件。
-- name: PhotoLegacyContentInventory :many
SELECT a.id,a."ownerId",a."updateId",a."isOffline",(a."backupMetadata" IS NOT NULL)::boolean AS has_recovery,(a."libraryId" IS NULL AND a."backupChecksum" IS NULL)::boolean AS managed,
(a."libraryId" IS NOT NULL AND a."backupChecksum" IS NULL AND a."contentChecksum" IS NULL)::boolean AS initial_checksum,
COALESCE((SELECT path FROM public.fork_iphone_source_snapshot WHERE "sourceId"=COALESCE(a."backupSourceId",a.id) AND checksum=a."contentChecksum"),a."originalPath")::text AS source_path,
COALESCE(a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END)::bytea AS source_checksum,
i.status,i.signature,i.kind,i.format,i.fingerprint,i."fileSHA1",i."fileSHA256"
FROM public.asset a LEFT JOIN public.fork_content_index i ON i."assetId"=a.id AND i."fingerprintVersion"=$1
WHERE a.type='IMAGE' AND a.status='active' AND a."deletedAt" IS NULL AND NOT a."isOffline"
AND i.status='ready' AND i.kind=sqlc.arg(candidate_kind)::text AND i.format=sqlc.arg(candidate_format)::text AND i.fingerprint=sqlc.arg(candidate_fingerprint)::text
AND NOT EXISTS(SELECT 1 FROM public.fork_asset_version v JOIN public.fork_content_object o ON o.id=v."contentId" WHERE v."assetId"=a.id AND v.current AND o.state='ready');

-- 临时照片门禁沿用同一代数行；写入事务另核对照片覆盖，不设置全库 ready。
-- name: PhotoInventoryGeneration :one
SELECT generation FROM public.fork_content_catalog WHERE "fingerprintVersion"=1;
-- name: LockPhotoInventoryGeneration :one
SELECT generation FROM public.fork_content_catalog WHERE "fingerprintVersion"=1 FOR UPDATE;

-- 完整摘要命中后读取历史方法；只在服务端完整读取上传字节之后使用，不对客户端暴露目录。
-- name: RecordedContentMethods :many
SELECT DISTINCT kind,format,fingerprint FROM (
 SELECT i.kind,i.format,i.fingerprint FROM public.fork_content_index i
 WHERE i."fingerprintVersion"=1 AND i.status='ready' AND i."fileSHA256"=$1
 UNION ALL
 SELECT o.kind,o.format,o.fingerprint FROM public.fork_asset_version v JOIN public.fork_content_object o ON o.id=v."contentId"
 WHERE v."fileSHA256"=$1 AND o."fingerprintVersion"=1 AND o.state='ready'
) recorded LIMIT 2;

-- 失败记录也保留最后成功的方法，重算不能借失败状态偷偷升级算法。
-- name: RecordedInventoryMethod :one
SELECT kind,format,fingerprint FROM public.fork_content_index
WHERE "assetId"=$1 AND "fingerprintVersion"=1 AND "fileSHA256"=$2 AND kind IS NOT NULL;

-- 图片与视频分别核验覆盖；候选必须属于已开放的媒体类型。
-- name: MediaInventoryPendingCount :one
SELECT count(*) FROM public.asset a LEFT JOIN public.fork_content_index i ON i."assetId"=a.id AND i."fingerprintVersion"=$1
WHERE a.type::text=sqlc.arg(media_type)::text AND a.status='active' AND a."deletedAt" IS NULL AND (i.status IS DISTINCT FROM 'ready' OR i.signature IS NULL OR (i.signature::jsonb ->> 'file') IS NULL OR octet_length(i."fileSHA1") IS DISTINCT FROM 20 OR i.kind IS NULL OR i.format IS NULL OR i.fingerprint IS NULL OR a."isOffline" OR octet_length(i."fileSHA256") IS DISTINCT FROM 32
 OR (i.signature::jsonb ->> 'path') IS DISTINCT FROM COALESCE((SELECT path FROM public.fork_iphone_source_snapshot WHERE "sourceId"=COALESCE(a."backupSourceId",a.id) AND checksum=a."contentChecksum"),a."originalPath")
 OR (COALESCE(a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END) IS NOT NULL
 AND i."fileSHA1" IS DISTINCT FROM COALESCE(a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END)))
AND NOT EXISTS (SELECT 1 FROM public.fork_asset_version v JOIN public.fork_content_object o ON o.id=v."contentId" WHERE v."assetId"=a.id AND v.current AND o.state='ready' AND o."fingerprintVersion"=$1);


-- name: MediaLegacyContentInventory :many
SELECT a.id,a."ownerId",a."updateId",a."isOffline",(a."backupMetadata" IS NOT NULL)::boolean AS has_recovery,(a."libraryId" IS NULL AND a."backupChecksum" IS NULL)::boolean AS managed,
(a."libraryId" IS NOT NULL AND a."backupChecksum" IS NULL AND a."contentChecksum" IS NULL)::boolean AS initial_checksum,
COALESCE((SELECT path FROM public.fork_iphone_source_snapshot WHERE "sourceId"=COALESCE(a."backupSourceId",a.id) AND checksum=a."contentChecksum"),a."originalPath")::text AS source_path,
COALESCE(a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END)::bytea AS source_checksum,
i.status,i.signature,i.kind,i.format,i.fingerprint,i."fileSHA1",i."fileSHA256"
FROM public.asset a LEFT JOIN public.fork_content_index i ON i."assetId"=a.id AND i."fingerprintVersion"=$1
WHERE a.type::text=sqlc.arg(media_type)::text AND a.status='active' AND a."deletedAt" IS NULL AND NOT a."isOffline"
AND i.status='ready' AND i.kind=sqlc.arg(candidate_kind)::text AND i.format=sqlc.arg(candidate_format)::text AND i.fingerprint=sqlc.arg(candidate_fingerprint)::text
AND NOT EXISTS(SELECT 1 FROM public.fork_asset_version v JOIN public.fork_content_object o ON o.id=v."contentId" WHERE v."assetId"=a.id AND v.current AND o.state='ready');


-- name: MediaPossessionVersion :one
SELECT o.*,v."fileSHA1" AS version_sha1,v."fileSHA256" AS version_sha256,v."fileSize",v.recovery
FROM public.fork_asset_version v JOIN public.fork_content_object o ON o.id=v."contentId" JOIN public.asset a ON a.id=v."assetId"
WHERE a.type::text=sqlc.arg(media_type)::text AND v."fileSHA256"=$1 AND v."fileSize"=$2 AND o.state='ready' ORDER BY v.current DESC LIMIT 1;


-- name: MediaPossessionInventory :many
SELECT a.id,a."ownerId",a."updateId",a."isOffline",(a."backupMetadata" IS NOT NULL)::boolean AS has_recovery,(a."libraryId" IS NULL AND a."backupChecksum" IS NULL)::boolean AS managed,
(a."libraryId" IS NOT NULL AND a."backupChecksum" IS NULL AND a."contentChecksum" IS NULL)::boolean AS initial_checksum,
COALESCE((SELECT path FROM public.fork_iphone_source_snapshot WHERE "sourceId"=COALESCE(a."backupSourceId",a.id) AND checksum=a."contentChecksum"),a."originalPath")::text AS source_path,
COALESCE(a."backupChecksum",CASE WHEN a."libraryId" IS NULL THEN a.checksum ELSE a."contentChecksum" END)::bytea AS source_checksum,
i.status,i.signature,i.kind,i.format,i.fingerprint,i."fileSHA1",i."fileSHA256"
FROM public.asset a LEFT JOIN public.fork_content_index i ON i."assetId"=a.id AND i."fingerprintVersion"=$1
WHERE a.type::text=sqlc.arg(media_type)::text AND a.status='active' AND a."deletedAt" IS NULL AND NOT a."isOffline"
AND i.status='ready' AND i."fileSHA256"=sqlc.arg(file_sha256)::bytea
AND NOT EXISTS(SELECT 1 FROM public.fork_asset_version v JOIN public.fork_content_object o ON o.id=v."contentId" WHERE v."assetId"=a.id AND v.current AND o.state='ready') ORDER BY a.id LIMIT 1;
