-- 旁路在 PostgreSQL 内持久化派发与租约。与其余 DAG 节点共用每资产任务账本。
-- 并发为每个 worker 进程的上限。0 表示暂停领取，新上传仍可排队。
CREATE TABLE fork_capture_control (
    stage text PRIMARY KEY CHECK (stage IN ('capture-analysis','capture-histogram')),
    concurrency integer NOT NULL DEFAULT 0 CHECK (concurrency BETWEEN 0 AND 4),
    reconcile boolean NOT NULL DEFAULT false
);
INSERT INTO fork_capture_control(stage) VALUES ('capture-analysis'),('capture-histogram');

CREATE TABLE fork_capture_queue (
    stage text NOT NULL REFERENCES fork_capture_control(stage),
    asset_id uuid NOT NULL REFERENCES asset(id) ON DELETE CASCADE,
    source_revision text NOT NULL,
    target_version integer NOT NULL CHECK (target_version > 0),
    generation integer NOT NULL DEFAULT 1,
    attempts integer NOT NULL DEFAULT 0,
    -- 仅白名单快照或直方图计数，终态释放。历史补提不存放路径或整份 EXIF。
    snapshot bytea CHECK (octet_length(snapshot) BETWEEN 1 AND 16384),
    priority boolean NOT NULL DEFAULT false,
    state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','running','completed','skipped','failed')),
    ready_at timestamptz NOT NULL DEFAULT now(),
    failure text,
    PRIMARY KEY (stage,asset_id)
);
CREATE INDEX fork_capture_ready ON fork_capture_queue(stage,priority DESC,ready_at,asset_id)
    WHERE state IN ('queued','running');

-- 只有旁路队列写入触发，不给既有表加触发器。队列事务回滚时账本一并回滚。
CREATE FUNCTION fork_capture_record_task() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO fork_asset_task_status AS old_task
       ("assetId","taskName",status,generation,attempts,"queuedAt","startedAt","completedAt","failedAt","errorMessage")
    VALUES (NEW.asset_id,NEW.stage,NEW.state,NEW.generation,NEW.attempts,now(),
            CASE WHEN NEW.state='running' THEN now() END,
            CASE WHEN NEW.state IN ('completed','skipped') THEN now() END,
            CASE WHEN NEW.state='failed' THEN now() END,NEW.failure)
    ON CONFLICT ("assetId","taskName") DO UPDATE SET
        status=excluded.status,generation=excluded.generation,attempts=excluded.attempts,
        "queuedAt"=CASE WHEN excluded.status='queued' THEN now() ELSE old_task."queuedAt" END,
        "startedAt"=CASE WHEN excluded.status IN ('running','queued') THEN excluded."startedAt" ELSE old_task."startedAt" END,
        "completedAt"=excluded."completedAt","failedAt"=excluded."failedAt",
        "errorMessage"=excluded."errorMessage","updatedAt"=now();
    RETURN NULL;
END $$;
CREATE TRIGGER fork_capture_task AFTER INSERT OR UPDATE ON fork_capture_queue
FOR EACH ROW EXECUTE FUNCTION fork_capture_record_task();

-- 手工补提和定期对账使用同一发现规则。按资产主键分页，绝不覆盖新上传的快照或在途任务。
CREATE FUNCTION fork_capture_backfill(
    target text, scope text, wanted integer, maker text, camera text, lo uuid, hi uuid)
RETURNS integer LANGUAGE plpgsql AS $$
DECLARE changed integer;
BEGIN
    IF target NOT IN ('capture-analysis','capture-histogram') OR
       scope NOT IN ('all','missing','outdated','failed','reconcile') OR wanted < 1 THEN
        RAISE EXCEPTION 'invalid capture request';
    END IF;
    WITH candidates AS (
        SELECT a.id,fork_capture_revision(a) AS rev,
          CASE WHEN target='capture-analysis' THEN c.source_revision ELSE h.source_revision END AS recorded,
          CASE WHEN target='capture-analysis' THEN c.extractor_version ELSE h.algorithm_version END AS version,
          q.state,q.source_revision AS queued_revision,q.target_version
        FROM asset a
        JOIN asset_job_status j ON j."assetId"=a.id AND j."metadataExtractedAt" IS NOT NULL
        LEFT JOIN asset_exif e ON e."assetId"=a.id
        LEFT JOIN fork_asset_capture c ON target='capture-analysis' AND c.asset_id=a.id
        LEFT JOIN fork_asset_histogram h ON target='capture-histogram' AND h.asset_id=a.id
        LEFT JOIN fork_capture_queue q ON q.asset_id=a.id AND q.stage=target
        WHERE a.id>lo AND a.id<=hi AND a.type='IMAGE' AND a."deletedAt" IS NULL AND NOT a."isOffline"
          AND (maker IS NULL OR lower(e.make)=lower(maker)) AND (camera IS NULL OR lower(e.model)=lower(camera))
          AND (target='capture-analysis' OR EXISTS (
              SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f.type='preview' AND NOT f."isEdited"))
          AND (scope<>'reconcile' OR a."updatedAt"<now()-interval '2 minutes')
          AND (q.state IS NULL OR q.state NOT IN ('queued','running'))
    )
    INSERT INTO fork_capture_queue AS old_job(stage,asset_id,source_revision,target_version)
    SELECT target,id,rev,wanted FROM candidates
    WHERE (recorded IS DISTINCT FROM rev OR version<=wanted)
      AND CASE scope
        WHEN 'all' THEN true
        WHEN 'failed' THEN state='failed'
        WHEN 'missing' THEN recorded IS DISTINCT FROM rev
        WHEN 'outdated' THEN version<wanted OR (recorded IS NOT NULL AND recorded<>rev)
        WHEN 'reconcile' THEN (recorded IS DISTINCT FROM rev OR version<wanted)
         AND (state IS DISTINCT FROM 'failed' OR rev<>queued_revision OR target_version<wanted)
      END
    ORDER BY id
    ON CONFLICT (stage,asset_id) DO UPDATE SET
        state='queued',priority=false,generation=old_job.generation+1,attempts=0,
        ready_at=now(),failure=NULL,snapshot=NULL,source_revision=excluded.source_revision,target_version=wanted
    WHERE old_job.state NOT IN ('queued','running') AND old_job.generation IS NOT DISTINCT FROM
      (SELECT q.generation FROM fork_capture_queue q WHERE q.stage=target AND q.asset_id=excluded.asset_id);
    GET DIAGNOSTICS changed = ROW_COUNT;
    RETURN changed;
END $$;
