import { sql, type Kysely } from 'kysely';
import { AssetType, AssetVisibility } from 'src/enum.js';
import { profiles } from 'src/media-ai/contract.js';
import { taskName } from 'src/media-ai/repository.js';
import type { DB } from 'src/schema/index.js';

const stages = [...profiles, 'group'] as const;

/** 覆盖检查针对单张照片、单个视频或分组种子；已发布关系数由分组审计另行统计。 */
interface StageCoverage {
  eligible: number;
  scanned: number | null;
  notQueued: number;
  queued: number;
  running: number;
  completed: number;
  failed: number;
  skipped: number;
  unknownStatus: number;
  untrackedBehindCheckpoint: number | null;
  published: number | null;
  completedWithoutResult: number | null;
  completedWithDifferentRevision: number | null;
  complete: boolean;
}

/**
在同一个只读快照对照三个阶段的目录、任务、当前结果及游标；无游标时仍核对整个目录。
@param db 独立评审 PostgreSQL 的连接，调用者负责关闭。
@param ownerId 被核对图库的所有者 UUID。
@param includeHidden 是否将隐藏素材纳入单件评审；分组始终只包含时间线与归档中的照片。
@returns 三阶段覆盖。只有所有候选均成功完成、单件已发布匹配任务代次的结果时才为 complete。
@throws 指定所有者不存在时拒绝以空目录作为完成凭据。
*/
export async function auditCoverage(db: Kysely<DB>, ownerId: string, includeHidden: boolean) {
  const visibility = [AssetVisibility.Timeline, AssetVisibility.Archive];
  return db
    .transaction()
    .setAccessMode('read only')
    .setIsolationLevel('repeatable read')
    .execute(async (tx) => {
      const owner = await tx.selectFrom('user').select('id').where('id', '=', ownerId).executeTakeFirst();
      if (!owner) throw new Error('Media AI catalog owner does not exist');
      const coverage = {} as Record<(typeof stages)[number], StageCoverage>;
      for (const stage of stages) {
        const group = stage === 'group';
        const type = stage === 'video' ? AssetType.Video : AssetType.Image;
        const visible = includeHidden && !group ? [...visibility, AssetVisibility.Hidden] : visibility;
        // 在库内汇总，避免将未入队的大量目录记录或 JSONB 内容读入进程。
        const { rows } = await sql<Omit<StageCoverage, 'complete'>>`
          WITH checkpoint AS (
            SELECT "afterId" FROM fork_asset_ai_scan
            WHERE "ownerId" = ${ownerId}::uuid AND "taskName" = ${taskName(stage)}
          )
          SELECT count(*)::integer AS eligible,
            CASE WHEN EXISTS (SELECT 1 FROM checkpoint) THEN
              count(*) FILTER (WHERE a.id <= (SELECT "afterId" FROM checkpoint))::integer END AS scanned,
            count(*) FILTER (WHERE t."assetId" IS NULL)::integer AS "notQueued",
            count(*) FILTER (WHERE t.status = 'queued')::integer AS queued,
            count(*) FILTER (WHERE t.status = 'running')::integer AS running,
            count(*) FILTER (WHERE t.status = 'completed')::integer AS completed,
            count(*) FILTER (WHERE t.status = 'failed')::integer AS failed,
            count(*) FILTER (WHERE t.status = 'skipped')::integer AS skipped,
            count(*) FILTER (WHERE t.status NOT IN ('queued','running','completed','failed','skipped'))::integer
              AS "unknownStatus",
            CASE WHEN EXISTS (SELECT 1 FROM checkpoint) THEN
              count(*) FILTER (WHERE a.id <= (SELECT "afterId" FROM checkpoint) AND
              (t."assetId" IS NULL OR t.status NOT IN ('queued','running','completed','failed','skipped')))::integer END
              AS "untrackedBehindCheckpoint",
            CASE WHEN NOT ${group} THEN count(r."assetId")::integer END AS published,
            CASE WHEN NOT ${group} THEN count(*) FILTER (WHERE t.status = 'completed' AND r."assetId" IS NULL)::integer END
              AS "completedWithoutResult",
            CASE WHEN NOT ${group} THEN count(*) FILTER (WHERE t.status = 'completed' AND r."assetId" IS NOT NULL AND
              r."sourceRevision" IS DISTINCT FROM split_part(t."errorMessage", ':', 1))::integer END
              AS "completedWithDifferentRevision"
          FROM asset a
          LEFT JOIN fork_asset_task_status t ON t."assetId" = a.id AND t."taskName" = ${taskName(stage)}
          LEFT JOIN fork_asset_ai_analysis r ON r."assetId" = a.id AND r."analysisProfile" = ${group ? null : stage}
          WHERE a."ownerId" = ${ownerId}::uuid AND a.type = ${type} AND NOT a."isOffline"
            AND a."deletedAt" IS NULL AND a.visibility IN (${sql.join(visible)})
        `.execute(tx);
        const stats = rows[0];
        // 旧结果允许在重评期间继续展示，但不能替新任务充当完成凭据。
        coverage[stage] = {
          ...stats,
          complete:
            stats.completed === stats.eligible &&
            (group || (stats.completedWithoutResult === 0 && stats.completedWithDifferentRevision === 0)),
        };
      }
      return coverage;
    });
}
