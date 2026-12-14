-- name: EnqueueCapture :exec
-- 当元数据保存纠正了 fileModifiedAt 时丢弃旧快照，改为从当前版本读取。
INSERT INTO fork_capture_queue AS q(stage,asset_id,source_revision,target_version,snapshot,priority)
SELECT sqlc.arg(stage)::text,a.id,fork_capture_revision(a)::text,sqlc.arg(target_version)::int,
       CASE WHEN fork_capture_revision(a)=sqlc.arg(revision)::text THEN sqlc.narg(snapshot)::bytea END,true
FROM asset a WHERE a.id=sqlc.arg(asset_id)::uuid AND a.type='IMAGE' AND a."deletedAt" IS NULL AND NOT a."isOffline"
  AND (sqlc.arg(stage)::text='capture-analysis' OR fork_capture_revision(a)=sqlc.arg(revision)::text)
ON CONFLICT (stage,asset_id) DO UPDATE SET
    source_revision=excluded.source_revision,target_version=excluded.target_version,snapshot=excluded.snapshot,
    state='queued',generation=q.generation+1,attempts=0,priority=true,failure=NULL,ready_at=now()
WHERE q.source_revision<>excluded.source_revision OR q.target_version<=excluded.target_version;

-- name: ClaimCapture :one
WITH candidate AS (
    SELECT q.asset_id FROM fork_capture_queue q
    WHERE q.stage=sqlc.arg(stage)::text AND q.state IN ('queued','running') AND q.ready_at<=now()
      AND q.target_version<=sqlc.arg(version)::int
      AND EXISTS (SELECT 1 FROM fork_capture_control cfg WHERE cfg.stage=sqlc.arg(stage)::text
                  AND cfg.concurrency>sqlc.arg(slot)::int)
    ORDER BY q.priority DESC,q.ready_at,q.asset_id LIMIT 1 FOR UPDATE OF q SKIP LOCKED
)
-- 已领取项在租约过期或退避结束后优先恢复，不排在整批历史照片之后。
UPDATE fork_capture_queue t SET state='running',priority=true,attempts=t.attempts+1,ready_at=now()+interval '3 minutes'
FROM candidate WHERE t.stage=sqlc.arg(stage)::text AND t.asset_id=candidate.asset_id
RETURNING t.stage,t.asset_id,t.source_revision,t.target_version,t.generation,t.attempts,t.snapshot;

-- name: CaptureSource :one
SELECT a."originalPath",(a."backupChecksum" IS NOT NULL)::boolean AS backup,
 coalesce(e.make,'')::text AS make,coalesce(e.model,'')::text AS model,
 coalesce((SELECT f.path FROM asset_file f WHERE f."assetId"=a.id AND f.type='preview'
     AND NOT f."isEdited" LIMIT 1),'')::text AS preview
FROM asset a LEFT JOIN asset_exif e ON e."assetId"=a.id
WHERE a.id=sqlc.arg(asset_id)::uuid AND a.type='IMAGE' AND a."deletedAt" IS NULL
 AND NOT a."isOffline" AND fork_capture_revision(a)=sqlc.arg(revision)::text;

-- name: LockCaptureSource :one
SELECT a.id FROM asset a WHERE a.id=sqlc.arg(asset_id)::uuid AND a.type='IMAGE'
 AND a."deletedAt" IS NULL AND NOT a."isOffline" AND fork_capture_revision(a)=sqlc.arg(revision)::text
FOR SHARE OF a;

-- name: FinishCapture :execrows
-- 同时核对代次与租约号。旧进程、过期执行和强制重提不能相互覆盖。
UPDATE fork_capture_queue SET state=sqlc.arg(outcome)::text,failure=nullif(sqlc.arg(reason)::text,''),
    snapshot=CASE WHEN sqlc.arg(outcome)::text='queued' THEN snapshot END,
    ready_at=now()+CASE WHEN attempts=1 THEN interval '30 seconds' ELSE interval '5 minutes' END
WHERE stage=sqlc.arg(stage)::text AND asset_id=sqlc.arg(asset_id)::uuid
 AND state='running' AND generation=sqlc.arg(generation)::int AND attempts=sqlc.arg(attempts)::int
 AND ready_at>now();

-- name: ReconcileCapture :one
SELECT fork_capture_backfill(cfg.stage,'reconcile',sqlc.arg(version)::int,NULL,NULL,
    sqlc.arg(lo)::uuid,sqlc.arg(hi)::uuid)::int
FROM fork_capture_control cfg WHERE cfg.stage=sqlc.arg(stage)::text AND cfg.reconcile AND cfg.concurrency>0;

-- name: BoundCaptureDispatch :exec
SELECT set_config('lock_timeout','250ms',true),set_config('statement_timeout','1000ms',true);
