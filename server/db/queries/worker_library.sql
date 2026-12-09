-- 原get默认排除已删库；读取时不改变importPaths或排除规则。
-- name: WorkerLibraryByID :one
SELECT jsonb_build_object('ID',id,'OwnerID',"ownerId",'ImportPaths',"importPaths",'ExclusionPatterns',"exclusionPatterns",'DeletedAt',"deletedAt")FROM library WHERE id=$1 AND "deletedAt"IS NULL;
-- 原ScanQueueAll传withDeleted=true；普通watch只取未删除库，保留createdAt唯一排序。
-- name: WorkerLibraries :many
SELECT jsonb_build_object('ID',id,'OwnerID',"ownerId",'ImportPaths',"importPaths",'ExclusionPatterns',"exclusionPatterns",'DeletedAt',"deletedAt")FROM library WHERE sqlc.arg(with_deleted)::boolean OR "deletedAt"IS NULL ORDER BY "createdAt";
-- 原DeleteCheck只取已删除库，不改资产状态。
-- name: WorkerDeletedLibraries :many
SELECT jsonb_build_object('ID',id,'OwnerID',"ownerId",'ImportPaths',"importPaths",'ExclusionPatterns',"exclusionPatterns",'DeletedAt',"deletedAt")FROM library WHERE "deletedAt"IS NOT NULL ORDER BY "createdAt";
-- 原stream/count包含库中全部状态及版本记录；后续同步查询才排除backupChecksum非NULL版本。
-- name: WorkerLibraryAssetCount :one
SELECT count(*)FROM asset WHERE "libraryId"=$1;
-- 用JSON保持原bytea NULL/空Buffer差异，时间按JS Date.valueOf截为毫秒，未增加library/owner过滤。
-- name: WorkerLibrarySyncAssets :many
SELECT jsonb_build_object('ID',id,'OriginalPath',"originalPath",'Status',status,'LibraryID',"libraryId",'IsOffline',"isOffline",'FileModifiedMS',trunc(extract(epoch FROM "fileModifiedAt")*1000),'ContentChecksum',encode("contentChecksum",'base64'))FROM asset WHERE id=ANY(sqlc.arg(ids)::uuid[])AND "backupChecksum"IS NULL;
-- 原unlink和导入失败补查只按library/path取第一行，不增加backup或external过滤。
-- name: WorkerLibraryPathAsset :one
SELECT jsonb_build_object('ID',id,'OriginalPath',"originalPath",'Status',status,'LibraryID',"libraryId",'IsOffline',"isOffline",'FileModifiedMS',trunc(extract(epoch FROM "fileModifiedAt")*1000),'ContentChecksum',encode("contentChecksum",'base64'))FROM asset WHERE "libraryId"=sqlc.arg(library_id)::uuid AND "originalPath"=sqlc.arg(path)::text LIMIT 1;
-- 目录前缀由边界适配器按原规则转义LIKE元字符，缺folder时才按精确路径列表选择。
-- name: WorkerLibraryDirectoryAssets :many
SELECT id FROM asset WHERE "libraryId"=sqlc.arg(library_id)::uuid AND "isExternal"IS TRUE AND "backupChecksum"IS NULL AND ((sqlc.narg(folder)::text IS NOT NULL AND "originalPath"LIKE sqlc.narg(folder)::text)OR(sqlc.narg(folder)::text IS NULL AND "originalPath"=ANY(sqlc.arg(paths)::text[])));
-- 两路原独立集合查询包含待清理版本的backupOriginalPath；返回后按原输入顺序过滤，保留重复新路径。
-- name: WorkerLibraryExistingPaths :many
SELECT "originalPath"::text AS path FROM asset WHERE "libraryId"=sqlc.arg(library_id)::uuid AND "isExternal"IS TRUE AND "originalPath"=ANY(sqlc.arg(paths)::text[])
UNION ALL SELECT COALESCE("backupOriginalPath",'')::text AS path FROM asset WHERE "libraryId"=sqlc.arg(library_id)::uuid AND "isExternal"IS TRUE AND "backupOriginalPath"=ANY(sqlc.arg(paths)::text[]);
-- 普通createAll按原4000条分块并发调用此SQL；不增加ON CONFLICT吞错，原唯一约束仍决定失败。
-- name: InsertWorkerLibraryAssets :many
INSERT INTO asset("ownerId","libraryId",checksum,"contentChecksum","checksumAlgorithm","originalPath","fileCreatedAt","fileModifiedAt","localDateTime",type,"originalFileName","isExternal","livePhotoVideoId")
SELECT x."OwnerID"::uuid,x."LibraryID"::uuid,decode(x."Checksum",'base64'),decode(x."ContentChecksum",'base64'),'sha1-path',x."OriginalPath",x."ModifiedAt"::timestamptz,x."ModifiedAt"::timestamptz,x."ModifiedAt"::timestamptz,x."Type",x."OriginalFileName",true,NULL::uuid
FROM jsonb_to_recordset(sqlc.arg(assets)::jsonb)AS x("OwnerID"text,"LibraryID"text,"Checksum"text,"ContentChecksum"text,"OriginalPath"text,"ModifiedAt"text,"Type"text,"OriginalFileName"text)RETURNING id;
-- 原目标库发布先设置事务级超时，再取得与手机上传共用851锁；磁盘I/O不得进入此事务。
-- name: ConfigureWorkerLibraryPublication :exec
SELECT set_config('lock_timeout','10s',true),set_config('statement_timeout','30s',true),set_config('idle_in_transaction_session_timeout','30s',true);
-- name: LockWorkerLibraryPublication :exec
SELECT pg_advisory_xact_lock(851);
-- 库并发删除或owner改变时原takeFirstOrThrow终止整批发布。
-- name: CheckWorkerLibraryPublication :one
SELECT id FROM library WHERE id=sqlc.arg(library_id)::uuid AND "ownerId"=sqlc.arg(owner_id)::uuid AND "deletedAt"IS NULL;
-- 原事务按物理源路径幂等，版本记录不是新的待匹配源。
-- name: WorkerLibraryPublishedPath :one
SELECT id,"contentChecksum" FROM asset WHERE "libraryId"=sqlc.arg(library_id)::uuid AND "originalPath"=sqlc.arg(path)::text AND "backupChecksum"IS NULL LIMIT 1;
-- 事务内更新源指纹保留原ID；这里不同于assetRepository.update，不SET同值id。
-- name: UpdateWorkerLibraryPublishedChecksum :exec
UPDATE asset SET "contentChecksum"=sqlc.arg(checksum)::bytea WHERE id=sqlc.arg(id)::uuid;
-- 普通单资产update包含同值id，保留原UPDATE列和源状态触发器，不改checksum/上传身份。
-- name: SetWorkerLibraryAssetChecksum :exec
UPDATE asset SET id=sqlc.arg(id)::uuid,"contentChecksum"=sqlc.narg(checksum)::bytea WHERE id=sqlc.arg(id)::uuid;
-- 库删除先软标记全部资产，再分批生产deleteOnDisk:false；不在这里移除原片。
-- name: MarkWorkerLibraryDeleted :exec
UPDATE asset SET "deletedAt"=sqlc.arg(now)::timestamptz WHERE "libraryId"=sqlc.arg(library_id)::uuid;
-- 只有原资产流为空时才物理删除库行；并发外键约束错误不能吞掉。
-- name: DeleteWorkerLibrary :exec
DELETE FROM library WHERE id=$1;
-- 原unlink只删除资产登记，保留原数据库级联/审计，不调用FileDelete或unlink。
-- name: RemoveWorkerLibraryAsset :exec
DELETE FROM asset WHERE id=$1;
-- 原refreshedAt在walk与排队全部成功后单独提交；库消失时由RETURNING保留no-result错误。
-- name: RefreshWorkerLibrary :one
UPDATE library SET "refreshedAt"=sqlc.arg(now)::timestamptz WHERE id=sqlc.arg(id)::uuid RETURNING id;
-- 空ids由适配器直接返回，不改原内容hash缓存键或JSON。
-- name: WorkerLibraryContentHashes :many
SELECT "assetId",value FROM asset_metadata WHERE key='fork:external-content-sha1-v1'AND "assetId"=ANY(sqlc.arg(ids)::uuid[]);
-- 原upsertMetadata冲突时同值更新key和value，保留原更新时间/同步触发器。
-- name: SaveWorkerLibraryContentHash :exec
INSERT INTO asset_metadata("assetId",key,value)VALUES(sqlc.arg(asset_id)::uuid,'fork:external-content-sha1-v1',sqlc.arg(value)::jsonb)ON CONFLICT("assetId",key)DO UPDATE SET key=excluded.key,value=excluded.value;
