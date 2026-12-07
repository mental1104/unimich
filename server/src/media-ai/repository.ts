import { Kysely, sql, type Insertable } from 'kysely';
import { createHash, randomUUID } from 'node:crypto';
import { AssetFileType, AssetType, AssetVisibility, ChecksumAlgorithm } from 'src/enum.js';
import {
  AnalysisError,
  pipelineVersionFor,
  promptVersion,
  schemaVersion,
  type AnalysisProfile,
  type GroupInputEvidence,
  type GroupKind,
  type GroupReview,
} from 'src/media-ai/contract.js';
import type { VisionAttempt, VisionCallRecorder } from 'src/media-ai/provider.js';
import type { DB } from 'src/schema/index.js';

/** 只读目录中的资产、源代次及候选预览，路径仅在进程内使用。 */
export interface MediaAsset {
  id: string;
  type: AssetType;
  ownerId: string;
  originalPath: string;
  originalFileName: string;
  sourceChecksum: string | null;
  sourceRevision: string;
  fileCreatedAt: Date;
  duplicateId: string | null;
  stackId: string | null;
  thumbhash: Buffer | null;
}

/** 已独占的任务尝试，用 generation 防止重签后的旧执行覆盖新结果。 */
export interface Claim extends VisionAttempt {
  taskName: string;
  revision: string;
}

/** 领取范围使用试运行白名单，或全量已经写入队列的最后一个资产键。 */
export type ClaimScope = string[] | { throughId: string };

/** 组发布输入。成员排序来自模型编号，人工决策始终保留在原行。 */
interface GroupPublication {
  id: string;
  ownerId: string;
  candidate: { kind: GroupKind; sources: string[]; ids: string[] };
  memberRevisions: ReadonlyMap<string, string>;
  inputFingerprint: string;
  version: string;
  review: GroupReview | null;
  provider: { id: string; model: string };
  inputEvidence?: GroupInputEvidence;
}

/** 单件任务跳过模型时，提交事务必须复核的旧评审身份。 */
interface ReusedReview {
  inputFingerprint: string;
  /** 目录已变但实际视觉输入相同，允许把旧结果标为当前目录代次。 */
  refreshRevision: boolean;
}

const maxAttempts = 3;
const leaseMs = 20 * 60_000;
const firstAssetId = '00000000-0000-0000-0000-000000000000';
const pilotApproval = 'media-ai-pilot-approved';
/**
选择资产的真实内容校验和，旧路径哈希不作为文件身份。
@param alias 当前 SQL 中资产表的别名。
@returns 内容 SHA-1 字节，目录未保存可信校验和时为空。
*/
export function assetContentChecksum(alias: string) {
  return sql<Buffer | null>`case
    when ${sql.ref(alias + '.backupSourceId')} is not null then ${sql.ref(alias + '.backupChecksum')}
    when ${sql.ref(alias + '.contentChecksum')} is not null then ${sql.ref(alias + '.contentChecksum')}
    when ${sql.ref(alias + '.checksumAlgorithm')}::text = ${ChecksumAlgorithm.sha1File} then ${sql.ref(alias + '.checksum')}
  end`;
}

/** 读取别名 a 的目录源版本。调度、发布和审计必须使用同一组原片及预览字段。 */
export const assetSourceRevision = sql<string>`md5(json_build_array(
  a."ownerId", a.type, a."originalPath", a."fileModifiedAt", a."backupSourceId",
  a."backupChecksum", a."contentChecksum", a.checksum,
  (select json_agg(json_build_array(f.type, f."updatedAt") order by f.type)
     from asset_file f where f."assetId" = a.id and not f."isEdited" and f.type in ('preview', 'fullsize'))
)::text)`;

/**
用固定字段顺序计算版本和模型指纹。
@param values 由可信应用构建且键序稳定的序列。
@returns 十六进制 SHA-256。
*/
export function fingerprint(values: unknown[]): string {
  return createHash('sha256').update(JSON.stringify(values)).digest('hex');
}

/**
@param sourceRevision 当前目录中的原片和预览版本。
@param profile 单件评审的媒体类型。
@param providerKey 提供方和模型的标识。
@param format 本次评审所用的结构、采样和提示版本；核对旧结果时沿用其保存版本。
@returns 调度与已提交结果共用的源版本指纹，与实际图像字节指纹分开。
*/
export function analysisRevision(
  sourceRevision: string,
  profile: AnalysisProfile,
  providerKey: string,
  format: { schemaVersion: number; pipelineVersion: string; promptVersion: string },
): string {
  return fingerprint([
    sourceRevision,
    profile,
    providerKey,
    format.schemaVersion,
    format.pipelineVersion,
    format.promptVersion,
  ]);
}

/**
将 Profile 映射到复用的任务状态表键。
@param profile 当前执行的资产 Profile 或关系发现。
@returns 与其他照片工作队列隔离的键。
*/
export function taskName(profile: AnalysisProfile | 'group'): string {
  return 'media-ai-' + profile;
}

/** 调度使用独立的任务名复用现有状态表。模型调用期间不持有事务或行锁。 */
export class MediaAiRepository {
  /** @param db 目标 PostgreSQL 连接，负责发布与调度。 */
  constructor(readonly db: Kysely<DB>) {}

  /**
  @param ownerId 当前 worker 的图库所有者。
  @returns 只写计量字段的持久化回调，模型结果仍由发布事务保存。
  */
  callRecorder(ownerId: string): VisionCallRecorder {
    return {
      /**
      @param profile 模型请求所属阶段。
      @param provider 实际提供方标识。
      @param model 请求模型标识。
      @param attempt 由同一目录领取的当前租约。
      @returns 本次提交槽位的 UUID；旧租约或其他所有者资产不可发起调用。
      */
      start: async (profile, provider, model, attempt) => {
        const id = randomUUID();
        // 在一个语句中验证所有者、任务阶段和租约；未经确认的旧尝试不能再消耗模型额度。
        const inserted = await sql<{ id: string }>`
          INSERT INTO fork_asset_ai_model_call ("id", "ownerId", "profile", "provider", "modelId", "assetId",
            "taskGeneration", "taskAttempt")
          SELECT ${id}::uuid, a."ownerId", ${profile}, ${provider}, ${model}, a.id, s.generation, s.attempts
          FROM asset a INNER JOIN fork_asset_task_status s ON s."assetId" = a.id
          WHERE a.id = ${attempt.assetId}::uuid AND a."ownerId" = ${ownerId}::uuid
            AND s."taskName" = ${taskName(profile)} AND s.status = 'running'
            AND s.generation = ${attempt.generation} AND s.attempts = ${attempt.attempts}
          RETURNING id
        `.execute(this.db);
        if (inserted.rows.length !== 1) throw new AnalysisError('source_changed');
        return id;
      },
      /**
      @param id 准备提交时生成的 UUID。
      @param outcome 已收到的终态或分类错误。
      @param usage 模型回报的累计用量，未收到时为空。
      */
      finish: async (id, outcome, usage) => {
        await this.db
          .updateTable('fork_asset_ai_model_call')
          .set({
            finishedAt: new Date(),
            outcome,
            inputTokens: usage?.inputTokens ?? null,
            outputTokens: usage?.outputTokens ?? null,
          })
          .where('id', '=', id)
          .where('ownerId', '=', ownerId)
          .where('finishedAt', 'is', null)
          .execute();
      },
    };
  }

  /**
  @param ownerId 当前运行所有者。
  @returns 分阶段的提交量、确认终态、Token 和调用时延。结果不含资产或用户标识。
  */
  async callStats(ownerId: string) {
    const result = await sql`
      SELECT profile, coalesce(outcome, 'unconfirmed') AS outcome, count(*)::integer AS calls,
        count("inputTokens")::integer AS "callsWithUsage", sum("inputTokens") AS "inputTokens",
        sum("outputTokens") AS "outputTokens",
        round(avg(extract(epoch FROM ("finishedAt" - "startedAt")) * 1000))::integer AS "averageMs",
        round(percentile_cont(0.95) WITHIN GROUP (
          ORDER BY extract(epoch FROM ("finishedAt" - "startedAt")) * 1000
        )::numeric)::integer AS "p95Ms"
      FROM "fork_asset_ai_model_call" WHERE "ownerId" = ${ownerId}::uuid
      GROUP BY profile, outcome ORDER BY profile, outcome
    `.execute(this.db);
    return result.rows;
  }

  /**
  用主键游标枚举一个所有者的在线资产，隐藏媒体按运行设置纳入。
  @param ownerId 授权整理的所有者。
  @param profile 需要枚举的媒体类型。
  @param after 上一页最后一个资产 ID。
  @param limit 本页最大数。
  @param includeHidden 是否包含 Motion Photo 视频；锁定项始终排除。
  @returns 排序后的资产页。
  */
  scan(ownerId: string, profile: AnalysisProfile, after: string, limit: number, includeHidden: boolean) {
    return this.scanQuery(ownerId, profile, includeHidden)
      .where('a.id', '>', after)
      .orderBy('a.id')
      .limit(limit)
      .execute();
  }

  /**
  读取补样清单中的照片，并应用与全量扫描相同的所有者和可见性限制。
  @param ownerId 授权整理的所有者。
  @param ids 小批补样资产的 UUID；调用方已限制数量且列表非空。
  @param includeHidden 是否允许当前全量范围的隐藏资产。
  @returns 仍在全量有效范围内的照片。
  */
  priorityPhotos(ownerId: string, ids: readonly string[], includeHidden: boolean) {
    return this.scanQuery(ownerId, 'photo', includeHidden).where('a.id', 'in', ids).orderBy('a.id').execute();
  }

  /**
  @param ownerId 所选图库的所有者。
  @param profile 当前全量阶段的媒体类型。
  @param includeHidden 隐藏资产是否属于全量范围；锁定项始终排除。
  @returns 扫描和补样共用的在线资产查询。
  */
  private scanQuery(ownerId: string, profile: AnalysisProfile, includeHidden: boolean) {
    return this.assetQuery()
      .where('a.ownerId', '=', ownerId)
      .where('a.type', '=', profile === 'photo' ? AssetType.Image : AssetType.Video)
      .where(
        'a.visibility',
        'in',
        includeHidden
          ? [AssetVisibility.Timeline, AssetVisibility.Archive, AssetVisibility.Hidden]
          : [AssetVisibility.Timeline, AssetVisibility.Archive],
      );
  }

  /**
  @param id 资产 UUID。
  @param ownerId 授权整理的所有者。
  @returns 当前在线资产；消失、锁定或已删除时为空。
  */
  asset(id: string, ownerId: string) {
    return this.assetQuery()
      .where('a.id', '=', id)
      .where('a.ownerId', '=', ownerId)
      .where('a.visibility', '!=', AssetVisibility.Locked)
      .executeTakeFirst();
  }

  /**
  查找文件级补核的照片，复用分组所有者及可见性范围。
  @param ownerId 授权整理的所有者。
  @param limit 调用方允许的行数，超限由调用方报告。
  @param checksums 缺省时查无校验和的物理照片；否则仅查命中这些 SHA-1 的目录记录。
  @returns 参与内容核对的最新目录资料，含用于排除虚拟原片的备份标记。
  */
  legacyExactPhotos(ownerId: string, limit: number, checksums?: readonly string[]) {
    let query = this.scanQuery(ownerId, 'photo', false).select('a.backupSourceId');
    const checksum = assetContentChecksum('a');
    if (checksums) {
      if (checksums.length === 0) return Promise.resolve([]);
      query = query.where(
        checksum,
        'in',
        checksums.map((key) => Buffer.from(key, 'hex')),
      );
    } else {
      query = query.where(checksum, 'is', null).where('a.backupSourceId', 'is', null);
    }
    return query.orderBy('a.id').limit(limit).execute();
  }

  /** @returns 只读取候选发现和输入选择所需的目录字段。 */
  private assetQuery() {
    return this.db
      .selectFrom('asset as a')
      .select([
        'a.id',
        'a.type',
        'a.ownerId',
        'a.originalPath',
        'a.originalFileName',
        'a.fileCreatedAt',
        'a.duplicateId',
        'a.stackId',
        'a.thumbhash',
        sql<string | null>`encode(${assetContentChecksum('a')}, 'hex')`.as('sourceChecksum'),
        assetSourceRevision.as('sourceRevision'),
      ])
      .where('a.isOffline', '=', false)
      .where('a.deletedAt', 'is', null);
  }

  /**
  @param id 在线资产 UUID。
  @returns 未编辑的 Immich 高分辨率与预览路径。
  */
  previews(id: string) {
    return this.db
      .selectFrom('asset_file')
      .select(['type', 'path'])
      .where('assetId', '=', id)
      .where('isEdited', '=', false)
      .where('type', 'in', [AssetFileType.FullSize, AssetFileType.Preview])
      .execute();
  }

  /**
  @param asset 当前目录记录。
  @param profile 模型输出契约对应的媒体类型。
  @param providerKey 配置的 provider、模型及影响采样的设置标识。
  @returns 快速扫描使用的源代次，与实际输入字节指纹分开。
  */
  revision(asset: MediaAsset, profile: AnalysisProfile, providerKey: string): string {
    return analysisRevision(asset.sourceRevision, profile, providerKey, {
      schemaVersion,
      pipelineVersion: pipelineVersionFor(profile),
      promptVersion,
    });
  }

  /**
  @param ownerId 当前所有者。
  @param name 全量阶段对应的任务名。
  @param revision 当前配置与评审算法的指纹。
  @returns 最后处理页的位置，首次扫描或配置变化时从最小 UUID 开始。
  */
  async scanPosition(ownerId: string, name: string, revision: string): Promise<string> {
    const saved = await this.db
      .selectFrom('fork_asset_ai_scan')
      .select('afterId')
      .where('ownerId', '=', ownerId)
      .where('taskName', '=', name)
      .where('revision', '=', revision)
      .executeTakeFirst();
    return saved?.afterId ?? firstAssetId;
  }

  /**
  推进全量游标。此页的任务已经入库，延期重试由任务表继续保存。
  @param ownerId 当前所有者。
  @param name 全量阶段对应的任务名。
  @param revision 当前配置与评审算法的指纹。
  @param afterId 此页最后一个资产的 UUID。
  */
  async saveScanPosition(ownerId: string, name: string, revision: string, afterId: string): Promise<void> {
    await this.db
      .insertInto('fork_asset_ai_scan')
      .values({ ownerId, taskName: name, revision, afterId })
      .onConflict((oc) => oc.columns(['ownerId', 'taskName']).doUpdateSet({ revision, afterId }))
      .execute();
  }

  /**
  @param ownerId 当前所有者。
  @param revision 试运行清单、模型和质量门槛的指纹。
  @returns 此配置是否已通过试运行并进入全量。手动全量游标不代表试运行已通过。
  */
  async hasPilotApproval(ownerId: string, revision: string): Promise<boolean> {
    const row = await this.db
      .selectFrom('fork_asset_ai_scan')
      .select('taskName')
      .where('ownerId', '=', ownerId)
      .where('taskName', '=', pilotApproval)
      .where('revision', '=', revision)
      .executeTakeFirst();
    return row !== undefined;
  }

  /**
  保存已经通过试运行的配置，使中断后的自动模式直接进入全量。
  @param ownerId 当前所有者。
  @param revision 试运行清单、模型和质量门槛的指纹。
  */
  async savePilotApproval(ownerId: string, revision: string): Promise<void> {
    await this.saveScanPosition(ownerId, pilotApproval, revision, firstAssetId);
  }

  /**
  全量各阶段均完成后清空检查点，使下一次显式扫描重新检视整个目录。
  @param ownerId 当前所有者，调用方须持有评审进程锁。
  */
  async finishScan(ownerId: string): Promise<void> {
    await this.db.deleteFrom('fork_asset_ai_scan').where('ownerId', '=', ownerId).execute();
  }

  /**
  以一个批次排入新代次。失败终态在相同输入下保持稳定，变更输入可自动进入下一代。
  @param inputs 已从目录枚举的资产和期望代次。
  @param name 状态表任务名。
  */
  async enqueue(inputs: { id: string; revision: string }[], name: string): Promise<void> {
    if (inputs.length === 0) return;
    // 连接仍存在的资产，避免并发永久删除导致整页插入违反外键。
    const batch = sql.join(inputs.map(({ id, revision }) => sql`(${id}::uuid, ${revision}::text)`));
    await this.db
      .insertInto('fork_asset_task_status')
      .columns(['assetId', 'taskName', 'status', 'attempts', 'generation', 'queuedAt', 'updatedAt', 'errorMessage'])
      .expression((eb) =>
        eb
          .selectFrom('asset')
          .select([
            'id',
            sql<string>`${name}`.as('name'),
            sql<string>`'queued'`.as('status'),
            sql<number>`0`.as('attempts'),
            sql<number>`1`.as('generation'),
            sql<Date>`now()`.as('queuedAt'),
            sql<Date>`now()`.as('updatedAt'),
            sql<string>`(SELECT requested.revision || ':' FROM (VALUES ${batch}) requested(id, revision) WHERE requested.id = asset.id)`.as(
              'errorMessage',
            ),
          ])
          .where(
            'id',
            'in',
            inputs.map(({ id }) => id),
          ),
      )
      .onConflict((oc) =>
        oc.columns(['assetId', 'taskName']).doUpdateSet({
          status: 'queued',
          attempts: 0,
          generation: sql<number>`"fork_asset_task_status".generation + 1`,
          queuedAt: sql<Date>`now()`,
          updatedAt: sql<Date>`now()`,
          startedAt: null,
          completedAt: null,
          failedAt: null,
          errorMessage: sql<string>`excluded."errorMessage"`,
        }).where(sql<boolean>`split_part(coalesce("fork_asset_task_status"."errorMessage", ''), ':', 1)
        <> split_part(excluded."errorMessage", ':', 1)`),
      )
      .execute();
  }

  /**
  为指定已完成的旧种子建立新的租约代次，候选关系随后按当前目录重新发现。
  @param ownerId 当前独立评审所有者。
  @param inputs 已核验的照片以及当前全量分组代次。
  @returns 实际重新排队的已完成种子数。运行中或失败的任务不在此处重置。
  */
  async requeueCompletedGroups(ownerId: string, inputs: { id: string; revision: string }[]): Promise<number> {
    if (inputs.length === 0) return 0;
    const batch = sql.join(inputs.map(({ id, revision }) => sql`(${id}::uuid, ${revision}::text)`));
    const result = await sql<{ assetId: string }>`
      UPDATE fork_asset_task_status s
      SET status = 'queued', attempts = 0, generation = s.generation + 1,
        "queuedAt" = now(), "updatedAt" = now(), "startedAt" = NULL, "completedAt" = NULL, "failedAt" = NULL,
        "errorMessage" = requested.revision || ':'
      FROM (VALUES ${batch}) requested(id, revision) JOIN asset a ON a.id = requested.id
      WHERE s."assetId" = a.id AND s."taskName" = ${taskName('group')} AND s.status = 'completed'
        AND a."ownerId" = ${ownerId}::uuid AND a.type = ${AssetType.Image} AND NOT a."isOffline"
        AND a."deletedAt" IS NULL AND a.visibility IN (${AssetVisibility.Timeline}, ${AssetVisibility.Archive})
      RETURNING s."assetId"
    `.execute(this.db);
    return result.rows.length;
  }

  /**
  @param ownerId 扫描指定所有者。
  @param name 当前 Profile 任务名。
  @param scope 试运行白名单或全量已扫描上界，未提供时可处理全部任务。
  @returns 下一份到期任务；无任务时为空。
  */
  async claim(ownerId: string, name: string, scope?: ClaimScope): Promise<Claim | undefined> {
    const inScope = Array.isArray(scope)
      ? sql`s."assetId" = ANY(${'{' + scope.join(',') + '}'}::uuid[])`
      : scope && sql`s."assetId" <= ${scope.throughId}::uuid`;
    const result = await sql<Claim & { status: string }>`
      WITH next AS (
        SELECT s."assetId", s."taskName"
        FROM "fork_asset_task_status" s
        JOIN asset a ON a.id = s."assetId"
        WHERE a."ownerId" = ${ownerId}::uuid AND s."taskName" = ${name}
          ${inScope ? sql`AND ${inScope}` : sql``}
          AND ((s.status = 'queued' AND s."queuedAt" <= now())
            OR (s.status = 'running' AND s."updatedAt" < now() - ${leaseMs} * interval '1 millisecond'))
        ORDER BY s."assetId"
        LIMIT 1 FOR UPDATE OF s SKIP LOCKED
      )
      UPDATE "fork_asset_task_status" s
      SET status = CASE WHEN s.attempts < ${maxAttempts} THEN 'running' ELSE 'failed' END,
        attempts = CASE WHEN s.attempts < ${maxAttempts} THEN s.attempts + 1 ELSE s.attempts END,
        generation = s.generation + 1, "startedAt" = now(), "updatedAt" = now(),
        "failedAt" = CASE WHEN s.attempts >= ${maxAttempts} THEN now() END,
        "errorMessage" = split_part(s."errorMessage", ':', 1) ||
          CASE WHEN s.attempts >= ${maxAttempts} THEN ':lease_expired' ELSE ':' END
      FROM next
      WHERE s."assetId" = next."assetId" AND s."taskName" = next."taskName"
      RETURNING s."assetId", s."taskName", s.generation, s.attempts, s.status,
        split_part(s."errorMessage", ':', 1) AS revision
    `.execute(this.db);
    const row = result.rows[0];
    // 上一执行在最后一次尝试时退出，本次关闭其状态后继续寻找其余任务。
    return row?.status === 'failed' ? this.claim(ownerId, name, scope) : row;
  }

  /**
  @param ownerId 当前运行所有者。
  @param name 当前阶段任务名。
  @param scope 试运行白名单或全量已扫描上界。
  @returns 重试或崩溃租约最早可再次认领的时刻。
  */
  async nextAt(ownerId: string, name: string, scope?: ClaimScope): Promise<Date | null> {
    let query = this.db
      .selectFrom('fork_asset_task_status as s')
      .innerJoin('asset as a', 'a.id', 's.assetId')
      .select(
        sql<Date | null>`min(case when s.status = 'queued' then s."queuedAt"
        else s."updatedAt" + ${leaseMs} * interval '1 millisecond' end)`.as('nextAt'),
      )
      .where('a.ownerId', '=', ownerId)
      .where('s.taskName', '=', name)
      .where('s.status', 'in', ['queued', 'running']);
    if (Array.isArray(scope)) query = query.where('s.assetId', 'in', scope);
    else if (scope) query = query.where('s.assetId', '<=', scope.throughId);
    const row = await query.executeTakeFirst();
    return row?.nextAt ?? null;
  }

  /**
  为本页选出少量已经到期、还没尝试过且可能命中旧结果的任务，不改变租约。
  @param ownerId 当前图库所有者，对照的评审也必须属于此人。
  @param profile 当前照片或视频阶段。
  @param scope 当前已入队的全量范围或补样白名单。
  @param provider 当前提供方标识及模型，须与供体的评审版本一致。
  @returns 最多四个按资产顺序排列的候选；内容校验和只用于选候选，发布前仍须验证实际输入。
  */
  async queuedCacheCandidates(
    ownerId: string,
    profile: AnalysisProfile,
    scope: ClaimScope,
    provider: { id: string; model: string },
  ): Promise<string[]> {
    const inScope = Array.isArray(scope)
      ? sql`s."assetId" = ANY(${'{' + scope.join(',') + '}'}::uuid[])`
      : sql`s."assetId" <= ${scope.throughId}::uuid`;
    const { rows } = await sql<{ id: string }>`
      SELECT a.id FROM fork_asset_task_status s JOIN asset a ON a.id = s."assetId"
      WHERE a."ownerId" = ${ownerId}::uuid AND a."deletedAt" IS NULL AND NOT a."isOffline"
        AND a.visibility <> ${AssetVisibility.Locked}
        AND s."taskName" = ${taskName(profile)} AND s.status = 'queued' AND s.attempts = 0 AND s."queuedAt" <= now()
        AND ${inScope}
        AND EXISTS (
          SELECT 1 FROM fork_asset_ai_analysis r JOIN asset donor ON donor.id = r."assetId"
          WHERE donor."ownerId" = a."ownerId" AND donor."deletedAt" IS NULL AND donor.visibility <> ${AssetVisibility.Locked}
            AND r."analysisProfile" = ${profile} AND r.provider = ${provider.id} AND r."modelId" = ${provider.model}
            AND r."schemaVersion" = ${schemaVersion} AND r."pipelineVersion" = ${pipelineVersionFor(profile)}
            AND r."promptVersion" = ${promptVersion}
            AND (r."assetId" = a.id OR r."sourceChecksum" = 'sha1:' || encode(${assetContentChecksum('a')}, 'hex'))
        )
      ORDER BY a.id LIMIT 4
    `.execute(this.db);
    return rows.map(({ id }) => id);
  }

  /**
  @param claim 当前租约。
  @param db 可在结果事务内使用同一更新条件。
  @returns 只匹配当前运行代的更新构件。
  */
  private running(claim: Claim, db: Kysely<DB>) {
    return db
      .updateTable('fork_asset_task_status')
      .where('assetId', '=', claim.assetId)
      .where('taskName', '=', claim.taskName)
      .where('generation', '=', claim.generation)
      .where('status', '=', 'running');
  }

  /**
  @param claim 当前组比较的租约。
  @returns 仍持有本代任务时更新时间并返回 true。
  */
  async renew(claim: Claim): Promise<boolean> {
    const row = await this.running(claim, this.db)
      .set({ updatedAt: new Date() })
      .returning('assetId')
      .executeTakeFirst();
    return row !== undefined;
  }

  /**
  @param claim 当前租约。
  @param code 分类码，媒体不可用时跳过，其余分类等待有限退避。
  @returns 下次全局等待毫秒数，供限流时减速。
  */
  async fail(claim: Claim, code: AnalysisError['code']): Promise<number> {
    const skip = code === 'media_unavailable' || code === 'source_changed';
    const requeue = code === 'interrupted';
    const retry = !requeue && !skip && claim.attempts < maxAttempts;
    let status = skip ? 'skipped' : 'failed';
    if (requeue || retry) status = 'queued';
    const delay = (code === 'rate_limited' ? 180_000 : 15_000) * 2 ** (claim.attempts - 1);
    await this.running(claim, this.db)
      .set({
        status,
        ...(code === 'interrupted' && { attempts: claim.attempts - 1 }),
        queuedAt: retry ? new Date(Date.now() + delay) : new Date(),
        failedAt: retry || skip || code === 'interrupted' ? null : new Date(),
        completedAt: skip ? new Date() : null,
        updatedAt: new Date(),
        errorMessage: sql<string>`split_part("errorMessage", ':', 1) || ':' || ${code}`,
      })
      .execute();
    return code === 'rate_limited' ? delay : 0;
  }

  /**
  @param assetId 当前资产。
  @param profile 评审契约。
  @returns 最后成功的版本及实际指纹，供模型调用前比较。
  */
  previous(assetId: string, profile: AnalysisProfile) {
    return this.db
      .selectFrom('fork_asset_ai_analysis')
      .select(['sourceRevision', 'inputFingerprint'])
      .where('assetId', '=', assetId)
      .where('analysisProfile', '=', profile)
      .executeTakeFirst();
  }

  /**
  @param ownerId 有权共享此评审的一位资产所有者。
  @param profile 本次媒体类型。
  @param inputFingerprint 原片内容、实际帧和提示词等模型输入的指纹。
  @returns 一份同所有者、同指纹已发布的结果，可用于全量续跑。
  */
  matchingReview(ownerId: string, profile: AnalysisProfile, inputFingerprint: string) {
    return this.db
      .selectFrom('fork_asset_ai_analysis as r')
      .innerJoin('asset as a', 'a.id', 'r.assetId')
      .select('r.result')
      .where('r.inputFingerprint', '=', inputFingerprint)
      .where('r.analysisProfile', '=', profile)
      .where('a.ownerId', '=', ownerId)
      .where('a.deletedAt', 'is', null)
      .where('a.visibility', '!=', AssetVisibility.Locked)
      .orderBy('r.analyzedAt')
      .orderBy('r.assetId')
      .executeTakeFirst();
  }

  /**
  提交结果和终态。先锁当前任务，再检查资产代次，迟到的执行绝不能发布。
  @param claim 任务租约。
  @param asset 调用模型前读取的资产快照。
  @param result 校验后的发布行；为空表示命中旧指纹。
  @param reused 跳过模型时必须提供已比对的旧结果指纹；可请求刷新目录代次。
  @param sharedInput 本次发布从同用户已成功的相同输入复用结果。
  @returns 成功发布或命中时为 true，旧租约或源已变时为 false。
  @throws 复用结果已变化时回滚终态，由调用者依照正常重试策略处理。
  */
  async complete(
    claim: Claim,
    asset: MediaAsset,
    result?: Insertable<DB['fork_asset_ai_analysis']>,
    reused?: ReusedReview,
    sharedInput = false,
  ): Promise<boolean> {
    return this.db.transaction().execute(async (tx) => {
      const state = await this.running(claim, tx)
        .set({
          status: 'completed',
          completedAt: new Date(),
          updatedAt: new Date(),
          failedAt: null,
          errorMessage: sql<string>`split_part("errorMessage", ':', 1) || ${sharedInput ? ':shared_input' : result ? ':' : ':fingerprint_match'}`,
        })
        .returning('assetId')
        .executeTakeFirst();
      if (!state) return false;
      const current = await tx
        .selectFrom('asset as a')
        .select(assetSourceRevision.as('revision'))
        .where('a.id', '=', asset.id)
        .where('a.ownerId', '=', asset.ownerId)
        .where('a.deletedAt', 'is', null)
        .where('a.isOffline', '=', false)
        .where('a.visibility', '!=', AssetVisibility.Locked)
        .forShare('a')
        .executeTakeFirst();
      if (current?.revision !== asset.sourceRevision) {
        await tx
          .updateTable('fork_asset_task_status')
          .where('assetId', '=', claim.assetId)
          .where('taskName', '=', claim.taskName)
          .set({
            status: 'skipped',
            errorMessage: sql<string>`split_part("errorMessage", ':', 1) || ':source_changed'`,
          })
          .execute();
        return false;
      }
      if (result) {
        const { assetId: _assetId, analysisProfile: _profile, createdAt: _createdAt, ...values } = result;
        await tx
          .insertInto('fork_asset_ai_analysis')
          .values(result)
          .onConflict((oc) => oc.columns(['assetId', 'analysisProfile']).doUpdateSet(values))
          .execute();
      } else {
        if (!reused) throw new AnalysisError('cached_result_changed');
        const profile = asset.type === AssetType.Image ? 'photo' : 'video';
        // 任务终态与复用确认必须一起提交；锁住真正命中的评审，防止先前查询和提交间被替换。
        const cached = await tx
          .selectFrom('fork_asset_ai_analysis')
          .select('sourceRevision')
          .where('assetId', '=', asset.id)
          .where('analysisProfile', '=', profile)
          .where('inputFingerprint', '=', reused.inputFingerprint)
          .forUpdate()
          .executeTakeFirst();
        if (!cached || (!reused.refreshRevision && cached.sourceRevision !== claim.revision)) {
          throw new AnalysisError('cached_result_changed');
        }
        if (reused.refreshRevision && cached.sourceRevision !== claim.revision) {
          await tx
            .updateTable('fork_asset_ai_analysis')
            .set({ sourceRevision: claim.revision })
            .where('assetId', '=', asset.id)
            .where('analysisProfile', '=', profile)
            .execute();
        }
      }
      return true;
    });
  }

  /**
  保存关系与成员，发布不改变用户已有决定，移出的成员保留为 inactive。
  @param claim 当前任务租约，用于阻止迟到的工作进程。精确重复预扫描持所有者运行锁时可为空。
  @param publication 本轮候选证据、采样前的成员目录版本和比较结果。
  @throws 成员消失、不可评审或目录版本变化时抛出 source_changed，保留上一份结果。
  */
  async saveGroup(claim: Claim | null, publication: GroupPublication): Promise<void> {
    const { id, ownerId, candidate, memberRevisions, review, inputFingerprint, version, provider, inputEvidence } =
      publication;
    if (!claim && candidate.kind !== 'exact_duplicate') throw new AnalysisError('worker_error');
    await this.db.transaction().execute(async (tx) => {
      if (claim) {
        const state = await this.running(claim, tx)
          .set({ updatedAt: new Date() })
          .returning('assetId')
          .executeTakeFirst();
        if (!state) return;
      }
      const assets = await tx
        .selectFrom('asset as a')
        .select(['a.id', assetSourceRevision.as('revision')])
        .where('a.id', 'in', candidate.ids)
        .where('a.ownerId', '=', ownerId)
        .where('a.isOffline', '=', false)
        .where('a.deletedAt', 'is', null)
        .where('a.visibility', 'in', [AssetVisibility.Archive, AssetVisibility.Timeline])
        .orderBy('a.id')
        .forShare('a')
        .execute();
      // 与单资产发布采用同一目录版本，拒绝模型比较期间替换的原片或预览。
      if (
        assets.length !== candidate.ids.length ||
        assets.some(({ id, revision }) => memberRevisions.get(id) !== revision)
      ) {
        throw new AnalysisError('source_changed');
      }

      const accepted = review?.accepted ?? false;
      const primary = review?.members.find((member) => member.rank === 1)?.imageIndex;
      const representativeAssetId = accepted && primary !== undefined ? candidate.ids[primary] : null;
      const updatedAt = new Date();
      const values = {
        confidence: review?.confidence ?? 0,
        algorithmVersion: version,
        inputFingerprint,
        basis: {
          sources: candidate.sources,
          reason: review?.reason ?? 'Comparison exceeds the configured group size',
          memberCount: candidate.ids.length,
          provider: provider.id,
          modelId: provider.model,
          ...(inputEvidence && { inputEvidence }),
        },
        representativeAssetId,
        accepted,
        updatedAt,
      };
      await tx
        .insertInto('fork_asset_ai_group')
        .values({ id, ownerId, kind: candidate.kind, ...values })
        .onConflict((oc) => oc.column('id').doUpdateSet(values))
        .execute();
      await tx
        .updateTable('fork_asset_ai_group_member')
        .set({ active: false })
        .where('groupId', '=', id)
        .where('assetId', 'not in', candidate.ids)
        .execute();
      const comparison = new Map(review?.members.map((member) => [member.imageIndex, member]));
      await tx
        .insertInto('fork_asset_ai_group_member')
        .values(
          candidate.ids.map((assetId, index) => {
            const member = comparison.get(index);
            return {
              groupId: id,
              assetId,
              active: true,
              rank: accepted ? (member?.rank ?? null) : null,
              role: assetId === representativeAssetId ? ('representative' as const) : ('member' as const),
              aiRecommendation: accepted ? (member?.recommendation ?? null) : null,
              selectionReason: member?.selectionReason ?? null,
              comparisonResult: member ? { evidence: member.comparison } : null,
            };
          }),
        )
        .onConflict((oc) =>
          oc.columns(['groupId', 'assetId']).doUpdateSet((eb) => ({
            rank: eb.ref('excluded.rank'),
            role: eb.ref('excluded.role'),
            active: eb.ref('excluded.active'),
            aiRecommendation: eb.ref('excluded.aiRecommendation'),
            selectionReason: eb.ref('excluded.selectionReason'),
            comparisonResult: eb.ref('excluded.comparisonResult'),
          })),
        )
        .execute();
    });
  }

  /** @param claim 已处理完候选发现与比较的任务租约。 */
  async finishGroup(claim: Claim): Promise<void> {
    await this.running(claim, this.db)
      .set({
        status: 'completed',
        completedAt: new Date(),
        updatedAt: new Date(),
        errorMessage: sql<string>`split_part("errorMessage", ':', 1) || ':'`,
      })
      .execute();
  }

  /**
  @param ownerId 目标所有者。
  @param sample 试运行的照片清单；全量时扫描在线照片和归档照片。
  @returns 候选数、终态与游标覆盖，以及有有效起止时间的成功种子数、平均和 P95 毫秒数。未开始全量扫描时覆盖数为空，无耗时样本时两项耗时为空。
  */
  async groupProgress(ownerId: string, sample?: string[]) {
    const scope = sample
      ? sql`a.id = ANY(${'{' + sample.join(',') + '}'}::uuid[])`
      : sql`NOT a."isOffline" AND a."deletedAt" IS NULL AND a.visibility IN ('timeline', 'archive')`;
    const { rows } = await sql<{
      total: number;
      pending: number;
      scanned: number | null;
      timed: number;
      averageMs: number | null;
      p95Ms: number | null;
      states: { status: string; reason: string | null; count: number }[];
    }>`
      WITH eligible AS MATERIALIZED (
        SELECT a.id FROM asset a
        WHERE a."ownerId" = ${ownerId}::uuid AND a.type = ${AssetType.Image} AND ${scope}
      ), tasks AS (
        SELECT s.status, s."errorMessage", s."startedAt", s."completedAt"
        FROM eligible e JOIN "fork_asset_task_status" s ON s."assetId" = e.id
        WHERE s."taskName" = ${taskName('group')}
      ), states AS (
        SELECT status, split_part("errorMessage", ':', 2) AS reason, count(*)::integer AS count
        FROM tasks GROUP BY 1, 2
      ), elapsed AS (
        -- 一个种子可能比较多组或多轮。只算最后一次成功尝试，从领取到整个种子完成。
        SELECT extract(epoch FROM ("completedAt" - "startedAt")) * 1000 AS ms
        FROM tasks WHERE status = 'completed' AND "completedAt" >= "startedAt"
      ), timing AS (
        SELECT count(*)::integer AS timed, round(avg(ms))::integer AS "averageMs",
          round(percentile_cont(0.95) WITHIN GROUP (ORDER BY ms)::numeric)::integer AS "p95Ms"
        FROM elapsed
      ), totals AS (
        SELECT coalesce(${sample?.length ?? null}::integer, count(*)::integer) AS total FROM eligible
      ), checkpoint AS (
        SELECT "afterId" FROM "fork_asset_ai_scan" WHERE "ownerId" = ${ownerId}::uuid
          AND "taskName" = ${taskName('group')} AND ${sample === undefined}
      )
      SELECT total, total - coalesce((SELECT sum(count)::integer FROM states
        WHERE status IN ('completed', 'failed', 'skipped')), 0) AS pending,
        (SELECT (SELECT count(*)::integer FROM eligible WHERE id <= checkpoint."afterId") FROM checkpoint) AS scanned,
        timed, "averageMs", "p95Ms",
        coalesce((SELECT json_agg(states ORDER BY status, reason) FROM states), '[]'::json) AS states
      FROM totals CROSS JOIN timing
    `.execute(this.db);
    return rows[0];
  }

  /**
  @param ownerId 目标所有者。
  @param name 状态表任务名。
  @param ids 试运行统计可限定至此次明确选择的资产。
  @returns 终态、分类及数量，供无私人信息的运维输出使用。
  */
  status(ownerId: string, name: string, ids?: string[]) {
    const reason = sql<string>`split_part(s."errorMessage", ':', 2)`;
    const query = this.db
      .selectFrom('fork_asset_task_status as s')
      .innerJoin('asset as a', 'a.id', 's.assetId')
      .select(['s.status', reason.as('reason'), sql<number>`count(*)::integer`.as('count')])
      .where('s.taskName', '=', name)
      .where('a.ownerId', '=', ownerId)
      .groupBy(['s.status', reason]);
    return (ids ? query.where('s.assetId', 'in', ids) : query).execute();
  }
}
