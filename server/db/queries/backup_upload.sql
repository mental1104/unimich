-- name: AcquireBackupUploadLock :exec
SELECT pg_advisory_lock(851);
-- name: ReleaseBackupUploadLock :exec
SELECT pg_advisory_unlock(851);
-- name: BackupPathReserved :one
SELECT EXISTS(SELECT 1 FROM asset WHERE "ownerId"=$1 AND "libraryId"=$2 AND checksum=$3);
-- name: LockBackupUploadAsset :one
SELECT * FROM asset WHERE id=$1 FOR UPDATE;
-- name: CaptureBackupUploadOrigin :exec
INSERT INTO fork_iphone_upload_origin("assetId","originalPath",checksum,recovery,snapshot)VALUES($1,$2,$3,$4,$5);
-- name: CaptureBackupUploadSnapshot :exec
INSERT INTO fork_iphone_source_snapshot("sourceId",checksum,path,signature)VALUES($1,$2,$3,$4);
-- name: RemoveFailedBackupUpload :exec
DELETE FROM asset WHERE id=$1 AND "ownerId"=$2 AND "isExternal"=true;
