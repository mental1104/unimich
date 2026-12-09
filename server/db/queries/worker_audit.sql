-- 原保留窗口 MAX_DAYS(30)+1；使用数据库会话时区的日历 interval，不能换成 Go 时间或 UUID 时间。
-- 每张表独立自动提交，后续失败不回滚已经完成的清理。
-- name: CleanupWorkerAuditAlbum :execrows
DELETE FROM public.album_audit WHERE "deletedAt" < now() - interval '31 days';

-- name: CleanupWorkerAuditAlbumUser :execrows
DELETE FROM public.album_user_audit WHERE "deletedAt" < now() - interval '31 days';

-- name: CleanupWorkerAuditAlbumAsset :execrows
DELETE FROM public.album_asset_audit WHERE "deletedAt" < now() - interval '31 days';

-- name: CleanupWorkerAuditAsset :execrows
DELETE FROM public.asset_audit WHERE "deletedAt" < now() - interval '31 days';

-- name: CleanupWorkerAuditAssetFace :execrows
DELETE FROM public.asset_face_audit WHERE "deletedAt" < now() - interval '31 days';

-- name: CleanupWorkerAuditAssetMetadata :execrows
DELETE FROM public.asset_metadata_audit WHERE "deletedAt" < now() - interval '31 days';

-- name: CleanupWorkerAuditAssetEdit :execrows
DELETE FROM public.asset_edit_audit WHERE "deletedAt" < now() - interval '31 days';

-- name: CleanupWorkerAuditMemory :execrows
DELETE FROM public.memory_audit WHERE "deletedAt" < now() - interval '31 days';

-- name: CleanupWorkerAuditMemoryAsset :execrows
DELETE FROM public.memory_asset_audit WHERE "deletedAt" < now() - interval '31 days';

-- name: CleanupWorkerAuditPartner :execrows
DELETE FROM public.partner_audit WHERE "deletedAt" < now() - interval '31 days';

-- name: CleanupWorkerAuditPerson :execrows
DELETE FROM public.person_audit WHERE "deletedAt" < now() - interval '31 days';

-- name: CleanupWorkerAuditPersonGroup :execrows
DELETE FROM public.person_group_audit WHERE "deletedAt" < now() - interval '31 days';

-- name: CleanupWorkerAuditStack :execrows
DELETE FROM public.stack_audit WHERE "deletedAt" < now() - interval '31 days';

-- name: CleanupWorkerAuditUser :execrows
DELETE FROM public.user_audit WHERE "deletedAt" < now() - interval '31 days';

-- name: CleanupWorkerAuditUserMetadata :execrows
DELETE FROM public.user_metadata_audit WHERE "deletedAt" < now() - interval '31 days';

-- name: CleanupWorkerAuditAssetOcr :execrows
DELETE FROM public.asset_ocr_audit WHERE "deletedAt" < now() - interval '31 days';
