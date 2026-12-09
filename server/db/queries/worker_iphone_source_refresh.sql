-- 可信上传的原始恢复证据；显式base64保证空bytea不退化为NULL。
-- name: WorkerIphoneSourceRefreshUpload :one
SELECT jsonb_build_object('originalPath',"originalPath",'checksum',encode(checksum,'base64'),'recovery',encode(recovery,'base64'),'snapshot',snapshot,'recoveredAssetId',"recoveredAssetId") FROM fork_iphone_upload_origin WHERE "assetId"=sqlc.arg(id)::uuid;

-- 固定源后按稳定ID锁定所有引用，包括已删除及离线状态供应用逐项拒绝。
-- name: WorkerIphoneSourceRefreshVersions :many
SELECT (to_jsonb(a)||jsonb_build_object('contentChecksum',encode(a."contentChecksum",'base64'),'backupChecksum',encode(a."backupChecksum",'base64'),'backupMetadata',encode(a."backupMetadata",'base64'),'clientChecksum',encode(a."clientChecksum",'base64')))::jsonb FROM asset a WHERE a."backupSourceId"=sqlc.arg(id)::uuid ORDER BY a.id FOR UPDATE OF a;

-- 证明GUC仅当前事务有效；清空必须发生在源更新后、逐个引用恢复前。
-- name: WorkerIphoneSourceRefreshProof :exec
SELECT set_config('immich.fork_iphone_reference_refresh',sqlc.arg(proof)::text,true);

-- 已验证配方才恢复在线和当前源摘要；不重写客户端身份或备份恢复资料。
-- name: WorkerIphoneSourceRefreshProved :exec
UPDATE asset SET "contentChecksum"=sqlc.arg(checksum)::bytea,"originalPath"=sqlc.arg(path)::text,"isOffline"=false WHERE id=sqlc.arg(id)::uuid AND "backupSourceId"=sqlc.arg(source_id)::uuid AND("isOffline" OR "contentChecksum" IS DISTINCT FROM sqlc.arg(checksum)::bytea OR "originalPath"!=sqlc.arg(path)::text);

-- 只有原状态不同才发出UPDATE，防止触发器产生额外同步版本。
-- name: WorkerIphoneSourceRefreshOffline :exec
UPDATE asset SET "isOffline"=sqlc.arg(offline)::boolean WHERE id=sqlc.arg(id)::uuid AND "backupSourceId"=sqlc.arg(source_id)::uuid AND "isOffline"!=sqlc.arg(offline)::boolean;

-- 在事务结束前重读保留版本的原固定摘要，不能借当前NAS内容替换旧图像。
-- name: WorkerIphoneSourceRefreshRetained :many
SELECT (to_jsonb(a)||jsonb_build_object('contentChecksum',encode(a."contentChecksum",'base64'),'backupChecksum',encode(a."backupChecksum",'base64'),'backupMetadata',encode(a."backupMetadata",'base64'),'clientChecksum',encode(a."clientChecksum",'base64')))::jsonb FROM asset a WHERE a.id=ANY(sqlc.arg(ids)::uuid[]);

-- 仅本次新建私有恢复文件登记新版本；时间及显示属性来自原可信snapshot，不从当前NAS EXIF推断。
-- name: WorkerIphoneSourceRefreshCreateRecovered :exec
INSERT INTO asset(id,"ownerId","libraryId","originalPath","originalFileName","fileCreatedAt","fileModifiedAt",type,"isFavorite",visibility,duration,"livePhotoVideoId","localDateTime",checksum,"checksumAlgorithm","contentChecksum","isExternal")
SELECT sqlc.arg(id)::uuid,sqlc.arg(owner_id)::uuid,sqlc.arg(library_id)::uuid,sqlc.arg(path)::text,
v.s->>'originalFileName',(v.s->>'fileCreatedAt')::timestamptz,(v.s->>'fileModifiedAt')::timestamptz,v.s->>'type',(v.s->>'isFavorite')::boolean,v.s->>'visibility',v.s->>'duration',(v.s->>'livePhotoVideoId')::uuid,coalesce(v.s->>'localDateTime',v.s->>'fileCreatedAt')::timestamptz,
sqlc.arg(path_checksum)::bytea,'sha1-path',sqlc.arg(content_checksum)::bytea,true FROM(SELECT sqlc.arg(snapshot)::jsonb AS s)v;

-- 最初恢复身份永久保存，包括后来已删版本，防止后台复活用户删除的数据。
-- name: WorkerIphoneSourceRefreshRecoveredLock :one
SELECT "recoveredAssetId" FROM fork_iphone_upload_origin WHERE "assetId"=sqlc.arg(id)::uuid FOR UPDATE;

-- 现有恢复身份已由同一事务核验，不能覆盖另一个ID。
-- name: WorkerIphoneSourceRefreshMarkRecovered :exec
UPDATE fork_iphone_upload_origin SET "recoveredAssetId"=sqlc.arg(recovered_id)::uuid WHERE "assetId"=sqlc.arg(id)::uuid;
