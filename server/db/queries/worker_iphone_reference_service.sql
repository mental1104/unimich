-- scope读取包括已删除库，业务须明确拒绝deletedAt；不借API默认过滤掩盖删除状态。
-- name: WorkerIphoneReferenceServiceLibrary :one
SELECT to_jsonb(l)FROM library l WHERE l.id=$1;

-- 锁外或当前事务读取完整安全状态，bytea NULL与空值保持区别。
-- name: WorkerIphoneReferenceServiceAsset :one
SELECT (to_jsonb(a)||jsonb_build_object('contentChecksum',encode(a."contentChecksum",'base64'),'backupChecksum',encode(a."backupChecksum",'base64'),'backupMetadata',encode(a."backupMetadata",'base64'),'clientChecksum',encode(a."clientChecksum",'base64')))::jsonb FROM asset a WHERE a.id=$1;

-- 851事务内按B物理源→A逻辑版本顺序锁行，不另建连接。
-- name: WorkerIphoneReferenceServiceLockAsset :one
SELECT (to_jsonb(a)||jsonb_build_object('contentChecksum',encode(a."contentChecksum",'base64'),'backupChecksum',encode(a."backupChecksum",'base64'),'backupMetadata',encode(a."backupMetadata",'base64'),'clientChecksum',encode(a."clientChecksum",'base64')))::jsonb FROM asset a WHERE a.id=$1 FOR UPDATE OF a;

-- 只有服务端可信上传表可证明常规根内来源，公开metadata不可替代。
-- name: WorkerIphoneReferenceServiceUpload :one
SELECT jsonb_build_object('originalPath',u."originalPath",'checksum',encode(u.checksum,'base64'))FROM fork_iphone_upload_origin u WHERE u."assetId"=$1;

-- 任一逻辑版本或物理源存在Sidecar即拒绝共用，不移动LivePhoto视频。
-- name: WorkerIphoneReferenceServiceSidecar :one
SELECT EXISTS(SELECT 1 FROM asset_file WHERE "assetId"=ANY(sqlc.arg(ids)::uuid[])AND type='sidecar');

-- 以精确source/checksum键读取不可变pin证据，不猜测目录归属。
-- name: WorkerIphoneReferenceServiceSnapshot :one
SELECT (to_jsonb(s)||jsonb_build_object('checksum',encode(s.checksum,'base64')))::jsonb FROM fork_iphone_source_snapshot s WHERE s."sourceId"=sqlc.arg(source_id)::uuid AND s.checksum=sqlc.arg(checksum)::bytea;

-- 原有历史或可信常规上传范围，保留SQL LIKE行为和可选UUID分页。
-- name: WorkerIphoneReferenceServiceVersions :many
SELECT (to_jsonb(a)||jsonb_build_object('contentChecksum',encode(a."contentChecksum",'base64'),'backupChecksum',encode(a."backupChecksum",'base64'),'backupMetadata',encode(a."backupMetadata",'base64'),'clientChecksum',encode(a."clientChecksum",'base64')))::jsonb FROM asset a WHERE a."ownerId"=sqlc.arg(owner_id)::uuid AND a."libraryId"=sqlc.arg(library_id)::uuid AND a."backupChecksum"IS NULL AND a."isOffline"=false AND a."deletedAt"IS NULL AND(a."originalPath"LIKE(sqlc.arg(historical_root)::text||'/%')OR(a."originalPath"LIKE(sqlc.arg(root)::text||'/%')AND EXISTS(SELECT 1 FROM fork_iphone_upload_origin u WHERE u."assetId"=a.id AND u."originalPath"=a."originalPath"AND u.checksum=a."contentChecksum")))AND(sqlc.narg(after_id)::uuid IS NULL OR a.id>sqlc.narg(after_id)::uuid)AND(sqlc.narg(version_id)::uuid IS NULL OR a.id=sqlc.narg(version_id)::uuid)ORDER BY a.id LIMIT sqlc.arg(batch_limit)::int;

-- 实际编码指纹优先，校验缓存全文件摘要与当前源；保留原仓库不按type额外过滤。
-- name: WorkerIphoneReferenceServiceImageCandidates :many
SELECT (to_jsonb(a)||jsonb_build_object('contentChecksum',encode(a."contentChecksum",'base64'),'backupChecksum',encode(a."backupChecksum",'base64'),'backupMetadata',encode(a."backupMetadata",'base64'),'clientChecksum',encode(a."clientChecksum",'base64')))::jsonb FROM fork_iphone_image_fingerprint f JOIN asset a ON a.id=f."assetId"JOIN library l ON l.id=a."libraryId"WHERE f."imageFingerprint"=sqlc.arg(image)::text AND f."fileChecksum"=a."contentChecksum"AND a.id!=sqlc.arg(version_id)::uuid AND a."ownerId"=sqlc.arg(owner_id)::uuid AND a."libraryId"=sqlc.arg(library_id)::uuid AND l."ownerId"=a."ownerId"AND l."deletedAt"IS NULL AND a."backupChecksum"IS NULL AND a."deletedAt"IS NULL AND a."isOffline"=false ORDER BY a."createdAt",a.id LIMIT 64;

-- 原±2秒候选最多64个；调用方传JS毫秒精度时间，不擅自加入isExternal或backupSourceId过滤。
-- name: WorkerIphoneReferenceServiceNearby :many
SELECT (to_jsonb(a)||jsonb_build_object('contentChecksum',encode(a."contentChecksum",'base64'),'backupChecksum',encode(a."backupChecksum",'base64'),'backupMetadata',encode(a."backupMetadata",'base64'),'clientChecksum',encode(a."clientChecksum",'base64')))::jsonb FROM asset a WHERE a."ownerId"=sqlc.arg(owner_id)::uuid AND a."libraryId"=sqlc.arg(library_id)::uuid AND a."backupChecksum"IS NULL AND a."isOffline"=false AND a."deletedAt"IS NULL AND a."contentChecksum"IS NOT NULL AND a.type=sqlc.arg(asset_type)::varchar AND a.id!=sqlc.arg(version_id)::uuid AND a."originalPath"NOT LIKE(sqlc.arg(historical_root)::text||'/%')AND a."fileCreatedAt">=sqlc.arg(from_time)::timestamptz AND a."fileCreatedAt"<=sqlc.arg(to_time)::timestamptz ORDER BY a."createdAt",a.id LIMIT 64;

-- 只读已有CLIP特征，不派发或运行模型任务。
-- name: WorkerIphoneReferenceServiceFeature :one
SELECT embedding::text FROM smart_search WHERE "assetId"=$1;

-- 仅视觉回退事务设只读和15秒限时/4 probes，不影响其它连接。
-- name: WorkerIphoneReferenceServiceVisualPolicy :exec
SELECT set_config('statement_timeout','15s',true),set_config('vchordrq.probes','4',true);

-- 只取实际向量距离最近12个，距离阈值与seen去重由业务按原顺序裁决。
-- name: WorkerIphoneReferenceServiceVisual :many
SELECT (to_jsonb(a)||jsonb_build_object('contentChecksum',encode(a."contentChecksum",'base64'),'backupChecksum',encode(a."backupChecksum",'base64'),'backupMetadata',encode(a."backupMetadata",'base64'),'clientChecksum',encode(a."clientChecksum",'base64')))::jsonb AS asset,(s.embedding<=>sqlc.arg(embedding)::vector)::double precision AS distance FROM asset a JOIN smart_search s ON s."assetId"=a.id WHERE a."ownerId"=sqlc.arg(owner_id)::uuid AND a."libraryId"=sqlc.arg(library_id)::uuid AND a."backupChecksum"IS NULL AND a."isOffline"=false AND a."deletedAt"IS NULL AND a."contentChecksum"IS NOT NULL AND a.type=sqlc.arg(asset_type)::varchar AND a.id!=sqlc.arg(version_id)::uuid AND a."originalPath"NOT LIKE(sqlc.arg(historical_root)::text||'/%')ORDER BY distance LIMIT 12;

-- 原事务级851发布/扫描锁，失败回滚释放，不能替换成852控制锁。
-- name: WorkerIphoneReferenceServiceLock :exec
SELECT pg_advisory_xact_lock(851);

-- 源行锁及当前归属已经同事务验证；新键普通插入，不静默覆盖冲突。
-- name: WorkerIphoneReferenceServiceInsertSnapshot :exec
INSERT INTO fork_iphone_source_snapshot("sourceId",checksum,path,signature)VALUES(sqlc.arg(source_id)::uuid,sqlc.arg(checksum)::bytea,sqlc.arg(path)::text,sqlc.arg(signature)::text);

-- 仅同一source/checksum/path刷新由专用工具重新核验的inode签名。
-- name: WorkerIphoneReferenceServiceRefreshSnapshot :execrows
UPDATE fork_iphone_source_snapshot SET signature=sqlc.arg(signature)::text WHERE "sourceId"=sqlc.arg(source_id)::uuid AND checksum=sqlc.arg(checksum)::bytea AND path=sqlc.arg(path)::text;

-- 仅物理源没有stack时创建，仍以原物理源为primary，不创建替代资产身份。
-- name: WorkerIphoneReferenceServiceCreateStack :one
INSERT INTO stack("ownerId","primaryAssetId")VALUES(sqlc.arg(owner_id)::uuid,sqlc.arg(source_id)::uuid)RETURNING id;

-- 只设置当前锁定物理源的stack，保留其余身份列。
-- name: WorkerIphoneReferenceServiceAssignStack :exec
UPDATE asset SET "stackId"=sqlc.arg(stack_id)::uuid WHERE id=sqlc.arg(asset_id)::uuid;

-- 只切换引用相关列；原checksum/client身份及LivePhoto关联由原触发器维持并由业务再次校验。
-- name: WorkerIphoneReferenceServicePublish :one
UPDATE asset a SET "backupChecksum"=sqlc.arg(version_checksum)::bytea,"backupSourceId"=sqlc.arg(source_id)::uuid,"backupOriginalPath"=sqlc.arg(staged_path)::text,"backupMetadata"=sqlc.arg(metadata)::bytea,"contentChecksum"=sqlc.arg(source_checksum)::bytea,"originalPath"=sqlc.arg(source_path)::text,"stackId"=sqlc.arg(stack_id)::uuid WHERE a.id=sqlc.arg(version_id)::uuid RETURNING a.id,a."updateId",a."clientChecksum";

-- 只读取手机用户归属与pending-reset，不读取任何令牌凭据。
-- name: WorkerIphoneReferenceServiceSession :one
SELECT jsonb_build_object('userId',"userId",'isPendingSyncReset',"isPendingSyncReset")FROM session WHERE id=$1;

-- 清理必须同时取得AssetV2与SyncCompleteV1，更新时间下界由调用方按原JS Date截毫秒。
-- name: WorkerIphoneReferenceServiceCheckpoints :many
SELECT to_jsonb(c)FROM session_sync_checkpoint c WHERE c."sessionId"=sqlc.arg(session_id)::uuid AND c.type IN('AssetV2','SyncCompleteV1')AND c."updatedAt">=sqlc.arg(updated_at)::timestamptz;

-- 任何资产仍把暂存路径作为originalPath就拒绝删除，包括离线/软删及其他用户记录。
-- name: WorkerIphoneReferenceServicePathUsed :one
SELECT EXISTS(SELECT 1 FROM asset WHERE "originalPath"=$1);

-- 精确自有pin回收前检查所有恢复使用者，不能因离线/软删除而忽略。
-- name: WorkerIphoneReferenceServiceSnapshotConsumers :one
SELECT EXISTS(SELECT 1 FROM fork_iphone_source_snapshot WHERE path=sqlc.arg(path)::text AND("sourceId"!=sqlc.arg(source_id)::uuid OR checksum!=sqlc.arg(checksum)::bytea)UNION ALL SELECT 1 FROM asset WHERE "backupSourceId"=sqlc.arg(source_id)::uuid AND "contentChecksum"=sqlc.arg(checksum)::bytea UNION ALL SELECT 1 FROM asset WHERE id=sqlc.arg(source_id)::uuid AND "backupSourceId"IS NULL AND "contentChecksum"=sqlc.arg(checksum)::bytea UNION ALL SELECT 1 FROM asset WHERE "originalPath"=sqlc.arg(path)::text);

-- 仅已锁版本及可信来源再次核实后删除精确原键/path/signature；不做目录或通用GC。
-- name: WorkerIphoneReferenceServiceDeleteRedundantSnapshot :execrows
DELETE FROM fork_iphone_source_snapshot WHERE "sourceId"=sqlc.arg(source_id)::uuid AND checksum=sqlc.arg(checksum)::bytea AND path=sqlc.arg(path)::text AND signature=sqlc.arg(signature)::text;

-- 文件已完整无覆盖恢复并固定自有pin后才撤销引用，不改原checksum或LivePhoto链接。
-- name: WorkerIphoneReferenceServiceRestore :exec
UPDATE asset SET "originalPath"=sqlc.arg(path)::text,"contentChecksum"=sqlc.arg(checksum)::bytea,"backupChecksum"=NULL,"backupSourceId"=NULL,"backupOriginalPath"=NULL,"backupMetadata"=NULL,"isOffline"=false WHERE id=sqlc.arg(asset_id)::uuid;

-- 回退成功只同步现有Exif文件大小；没有Exif行不创建猜测信息。
-- name: WorkerIphoneReferenceServiceExifSize :exec
UPDATE asset_exif SET "fileSizeInByte"=sqlc.arg(size)::bigint WHERE "assetId"=sqlc.arg(asset_id)::uuid;
