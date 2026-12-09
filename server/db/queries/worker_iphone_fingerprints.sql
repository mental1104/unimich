-- 原candidates只取目标未删库的在线外部资产且指纹为空；不擅自按status或备份版本过滤，保留type/path/id顺序。
-- name: WorkerIphoneFingerprintCandidates :many
SELECT jsonb_build_object('ID',a.id,'OriginalPath',a."originalPath",'UpdateID',a."updateId")FROM asset a WHERE a."libraryId"=sqlc.arg(library_id)::uuid AND a."isExternal"=true AND a."deletedAt"IS NULL AND a."isOffline"=false AND a."contentChecksum"IS NULL AND EXISTS(SELECT 1 FROM library l WHERE l.id=sqlc.arg(library_id)::uuid AND l."deletedAt"IS NULL)ORDER BY a.type,a."originalPath",a.id LIMIT sqlc.arg(batch_limit)::int;
-- 原prepare读文件不持锁，写入时以精确UUID updateId、path及在线/未删除条件拒绝过期结果，不能覆盖他人已有指纹。
-- name: PublishWorkerIphoneFingerprint :execrows
UPDATE asset a SET "contentChecksum"=sqlc.arg(checksum)::bytea WHERE a.id=sqlc.arg(asset_id)::uuid AND a."libraryId"=sqlc.arg(library_id)::uuid AND a."originalPath"=sqlc.arg(path)::text AND a."updateId"=sqlc.arg(update_id)::uuid AND a."contentChecksum"IS NULL AND a."deletedAt"IS NULL AND a."isOffline"=false AND EXISTS(SELECT 1 FROM library l WHERE l.id=sqlc.arg(library_id)::uuid AND l."deletedAt"IS NULL);
