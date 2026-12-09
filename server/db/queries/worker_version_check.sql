-- 原 SystemMetadataRepository.set，替换整个版本检查状态，不改其他键或加入整体事务。
-- name: SaveWorkerVersionState :exec
INSERT INTO public.system_metadata(key,value)VALUES('version-check-state',sqlc.arg(state)::jsonb)ON CONFLICT(key)DO UPDATE SET value=excluded.value;
