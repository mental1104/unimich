-- 原匹配页与事件候选共用同一准入；不包含真实文件路径或指纹在队列payload中。
-- name: WorkerIphoneReferenceMatchPage :many
SELECT a.id,a."updateId",(s."assetId" IS NOT NULL)::boolean AS has_embedding
FROM asset a JOIN library l ON l.id=a."libraryId" JOIN asset_job_status j ON j."assetId"=a.id LEFT JOIN smart_search s ON s."assetId"=a.id
WHERE a."libraryId"=sqlc.arg(library_id)::uuid AND a."ownerId"=l."ownerId" AND l."deletedAt" IS NULL AND a."deletedAt" IS NULL AND NOT a."isOffline" AND a."isExternal" AND a."backupChecksum" IS NULL AND a."contentChecksum" IS NOT NULL AND j."metadataExtractedAt" IS NOT NULL AND a.thumbhash IS NOT NULL
AND EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f.type='preview' AND NOT f."isEdited")
AND (starts_with(a."originalPath",sqlc.arg(historical_prefix)::text) OR(starts_with(a."originalPath",sqlc.arg(root_prefix)::text) AND EXISTS(SELECT 1 FROM fork_iphone_upload_origin u WHERE u."assetId"=a.id AND u."originalPath"=a."originalPath" AND u.checksum=a."contentChecksum")))
AND a."originalPath"~*'[.](jpe?g|png|heic|heif)$' AND(sqlc.narg(after_id)::uuid IS NULL OR a.id>sqlc.narg(after_id)::uuid) ORDER BY a.id LIMIT sqlc.arg(page_limit)::int;

-- 巡检必须重新读取当前在线库归属，不复用启动时缓存。
-- name: WorkerIphoneReferenceLibraryOwner :one
SELECT "ownerId" FROM library WHERE id=sqlc.arg(id)::uuid AND "deletedAt" IS NULL;

-- 原refresh/index候选只做廉价stat；index模式增加缺索引/内容变化条件，refresh只取已有依赖或可信上传。
-- name: WorkerIphoneReferenceSourcePage :many
SELECT a.id,a."originalPath",a."updateId",a."contentChecksum",f.signature AS cached_signature,f."fileChecksum" AS cached_checksum
FROM asset a JOIN library l ON l.id=a."libraryId" LEFT JOIN fork_iphone_image_fingerprint f ON f."assetId"=a.id
WHERE a."ownerId"=sqlc.arg(owner_id)::uuid AND a."libraryId"=sqlc.arg(library_id)::uuid AND l."ownerId"=a."ownerId" AND l."deletedAt" IS NULL AND a."deletedAt" IS NULL AND NOT a."isOffline" AND a."backupChecksum" IS NULL AND a."isExternal" AND a.type='IMAGE' AND NOT starts_with(a."originalPath",sqlc.arg(historical_prefix)::text) AND a."originalPath"~*'[.](jpe?g|png|heic|heif)$'
AND ((sqlc.arg(indexing)::boolean AND a."contentChecksum" IS NOT NULL AND(f."assetId" IS NULL OR f."fileChecksum"!=a."contentChecksum")) OR(NOT sqlc.arg(indexing)::boolean AND(EXISTS(SELECT 1 FROM fork_iphone_upload_origin u WHERE u."assetId"=a.id) OR EXISTS(SELECT 1 FROM asset v WHERE v."backupSourceId"=a.id AND v."deletedAt" IS NULL))))
AND(sqlc.narg(after_id)::uuid IS NULL OR a.id>sqlc.narg(after_id)::uuid) ORDER BY a.id LIMIT sqlc.arg(page_limit)::int;

-- 只读取原AssetV2确认，用其协议游标与SQL微秒时间共同限定清理。
-- name: WorkerIphoneReferenceSessionAck :one
SELECT ack FROM session_sync_checkpoint WHERE "sessionId"=sqlc.arg(id)::uuid AND type='AssetV2';

-- 手机双确认、版本游标、可信路径三者同时满足才允许生产cleanup任务。
-- name: WorkerIphoneReferenceCleanupPage :many
SELECT a.id,a."updateId" FROM asset a JOIN session s ON s.id=sqlc.arg(session_id)::uuid AND s."userId"=a."ownerId"
JOIN session_sync_checkpoint aa ON aa."sessionId"=s.id AND aa.type='AssetV2' JOIN session_sync_checkpoint ca ON ca."sessionId"=s.id AND ca.type='SyncCompleteV1'
WHERE a."libraryId"=sqlc.arg(library_id)::uuid AND a."backupChecksum" IS NOT NULL
AND(starts_with(a."backupOriginalPath",sqlc.arg(historical_prefix)::text) OR(starts_with(a."backupOriginalPath",sqlc.arg(root_prefix)::text) AND EXISTS(SELECT 1 FROM fork_iphone_upload_origin u WHERE u."assetId"=a.id AND u."originalPath"=a."backupOriginalPath" AND u.checksum=a."backupChecksum")))
AND NOT a."isOffline" AND a."deletedAt" IS NULL AND NOT s."isPendingSyncReset" AND aa."updatedAt">=a."updatedAt" AND ca."updatedAt">=a."updatedAt" AND a."updateId"<=sqlc.arg(ack_update_id)::uuid
AND(sqlc.narg(after_id)::uuid IS NULL OR a.id>sqlc.narg(after_id)::uuid) ORDER BY a.id LIMIT sqlc.arg(page_limit)::int;

-- 索引起始范围保持原独立在线源校验；scope=false用于执行前版本判定及读取后快照，不擅自增加额外过滤。
-- name: WorkerIphoneReferenceAsset :one
SELECT a.id,a."ownerId",a."libraryId",a."updateId",a.type,a."originalPath",a."contentChecksum",a."backupChecksum",a."backupSourceId",a."isExternal",a."isOffline",(a."deletedAt" IS NOT NULL)::boolean AS deleted,coalesce(l."importPaths",ARRAY[]::text[])::text[] AS import_paths
FROM asset a LEFT JOIN library l ON l.id=a."libraryId" WHERE a.id=sqlc.arg(id)::uuid
AND(NOT sqlc.arg(scoped)::boolean OR(a."libraryId"=sqlc.arg(library_id)::uuid AND a."ownerId"=l."ownerId" AND l."deletedAt" IS NULL AND a."deletedAt" IS NULL AND NOT a."isOffline" AND a."isExternal" AND a."backupChecksum" IS NULL));

-- 依赖和上传来源只提供是否需要安全刷新；不把该结果当作恢复授权。
-- name: WorkerIphoneReferenceHasDependents :one
SELECT EXISTS(SELECT 1 FROM asset WHERE "backupSourceId"=sqlc.arg(id)::uuid AND "deletedAt" IS NULL)::boolean;
-- name: WorkerIphoneReferenceHasUpload :one
SELECT EXISTS(SELECT 1 FROM fork_iphone_upload_origin WHERE "assetId"=sqlc.arg(id)::uuid)::boolean;
-- name: WorkerIphoneReferenceFingerprint :one
SELECT "assetId","fileChecksum","imageFingerprint",signature,format FROM fork_iphone_image_fingerprint WHERE "assetId"=sqlc.arg(id)::uuid;

-- 两处短事务均使用原851发布锁与asset行锁，不在读ExifTool期间占锁。
-- name: WorkerIphoneReferenceIndexLock :exec
SELECT pg_advisory_xact_lock(851);
-- name: WorkerIphoneReferenceIndexAssetLock :one
SELECT "updateId","originalPath","contentChecksum","backupChecksum","isOffline",("deletedAt" IS NOT NULL)::boolean AS deleted FROM asset WHERE id=sqlc.arg(id)::uuid FOR UPDATE;
-- name: WorkerIphoneReferenceUpdateContent :exec
UPDATE asset SET "contentChecksum"=sqlc.arg(checksum)::bytea WHERE id=sqlc.arg(id)::uuid;
-- name: WorkerIphoneReferenceRecordFingerprint :exec
INSERT INTO fork_iphone_image_fingerprint("assetId","fileChecksum","imageFingerprint",signature,format)VALUES(sqlc.arg(id)::uuid,sqlc.arg(checksum)::bytea,sqlc.arg(image)::text,sqlc.arg(signature)::text,sqlc.arg(format)::text)
ON CONFLICT("assetId")DO UPDATE SET "fileChecksum"=excluded."fileChecksum","imageFingerprint"=excluded."imageFingerprint",signature=excluded.signature,format=excluded.format;

-- 恢复的原始手机版本尚未完成元数据时补排原metadata任务，不以预览或来源日期替代。
-- name: WorkerIphoneReferenceRecoveredMetadata :one
SELECT a.type,(j."metadataExtractedAt" IS NOT NULL)::boolean AS extracted FROM asset a LEFT JOIN asset_job_status j ON j."assetId"=a.id WHERE a.id=sqlc.arg(id)::uuid AND a."deletedAt" IS NULL;

-- 清理能力升级只重放有精确冗余自有pin的旧完成任务，不能重放普通来源或失败任务。
-- name: WorkerIphoneReferenceRedundantSnapshot :one
SELECT EXISTS(SELECT 1 FROM asset a JOIN library l ON l.id=a."libraryId" JOIN fork_iphone_upload_origin u ON u."assetId"=a.id AND u."originalPath"=a."backupOriginalPath" AND u.checksum=a."backupChecksum"
JOIN fork_iphone_source_snapshot own ON own."sourceId"=a.id AND own.checksum=a."backupChecksum"
WHERE a.id=sqlc.arg(id)::uuid AND a."libraryId"=sqlc.arg(library_id)::uuid AND a."ownerId"=l."ownerId" AND a."isExternal" AND a."backupSourceId" IS NOT NULL AND a."backupSourceId"!=a.id AND NOT a."isOffline" AND a."deletedAt" IS NULL AND l."deletedAt" IS NULL)::boolean;
