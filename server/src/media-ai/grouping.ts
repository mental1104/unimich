import { sql, type Kysely } from 'kysely';
import { mkdir, mkdtemp, rm } from 'node:fs/promises';
import path from 'node:path';
import { setTimeout as sleep } from 'node:timers/promises';
import { AssetType } from 'src/enum.js';
import {
  AnalysisError,
  groupReview,
  groupReviewPrompt,
  promptVersion,
  type GroupInputRound,
  type GroupKind,
  type GroupReview,
  type InputFrame,
} from 'src/media-ai/contract.js';
import { legacyExactSource, mediaAiGroupId } from 'src/media-ai/group-identity.js';
import { rankGroup, reviewMembershipWithIdleLanes } from 'src/media-ai/group-ranking.js';
import { mediaIdentity, sourceUnchanged, type MediaIdentity, type MediaSampler } from 'src/media-ai/media.js';
import type { VisionProvider } from 'src/media-ai/provider.js';
import {
  assetContentChecksum,
  fingerprint,
  taskName,
  type Claim,
  type ClaimScope,
  type MediaAiRepository,
} from 'src/media-ai/repository.js';
import type { RunScope } from 'src/media-ai/runner.js';
import type { DB } from 'src/schema/index.js';

const version = 'media-relations-v1';
const largeGroupVersion = 'media-relations-v2';
const groupTask = taskName('group');
const exactScan = 'media-ai-exact-duplicate';
// 独立图库抽查中，8 个探桶比原生的 1 个命中更多精确近邻。
const fullGroupVectorProbes = 8;

/** 分享一个根据 Immich 原生信号生成的候选组。复制组可超过模型输入上限。 */
interface Candidate {
  key: string;
  kind: GroupKind;
  sources: string[];
  ids: string[];
}

/** 使用已有 checksum、CLIP、原生相似簇和叠片结果发现候选，模型负责语义确认与跨图精选。 */
export class MediaAiGrouping {
  private quotaCheckAt = 0;
  private limitedUntil = 0;
  private readonly pendingComparisons = new Map<string, Promise<void>>();
  private readonly providers: readonly [VisionProvider, ...VisionProvider[]];
  private readonly provider: VisionProvider;
  private readonly admissionSignal: AbortSignal;

  /**
  @param catalog 与评审共用的资产和任务库。
  @param sampler 提供完整画面输入。
  @param providers 一个模型的非空通道集合。
  @param scope 扫描和取消参数。
  */
  constructor(
    private readonly catalog: MediaAiRepository,
    private readonly sampler: MediaSampler,
    providers: VisionProvider | readonly [VisionProvider, ...VisionProvider[]],
    private readonly scope: RunScope,
  ) {
    this.providers = 'review' in providers ? [providers] : providers;
    this.provider = this.providers[0];
    this.admissionSignal = scope.admissionSignal ?? scope.signal;
  }

  /** 完成指定范围的所有分组批次，供独立验收入口使用。 */
  async run(): Promise<void> {
    await this.catalog.db.connection().execute(async (connection) => {
      for await (const _batch of this.batches(250, connection)) {
        // 单阶段调用直接消费全部批次。
      }
    });
  }

  /**
  补查明确给出的旧分组种子，比较范围仍是全量目录，不移动任何扫描游标。
  @param ids 受目录增量影响的旧照片 UUID。
  @param connection 持有当前所有者运行锁的连接。
  @returns 请求、可见范围和重新排队计数，以及指定种子的任务终态。
  */
  async recheck(ids: readonly string[], connection: Kysely<DB>) {
    const { ownerId, pilot } = this.scope;
    const signal = this.admissionSignal;
    if (pilot) throw new AnalysisError('worker_error');
    const seeds = await this.catalog.priorityPhotos(ownerId, [...new Set(ids)], false);
    const selected = seeds.map(({ id }) => id);
    const report = { requested: new Set(ids).size, eligible: selected.length, requeued: 0 };
    if (signal.aborted || selected.length === 0) return { ...report, states: [] };
    try {
      await this.prepareExactGroups(connection);
      if (!signal.aborted) {
        report.requeued = await this.catalog.requeueCompletedGroups(
          ownerId,
          seeds.map((asset) => ({ id: asset.id, revision: this.revision(asset) })),
        );
        await this.drain(connection, selected, true);
      }
      return { ...report, states: await this.catalog.status(ownerId, groupTask, selected) };
    } finally {
      await sql`DROP TABLE IF EXISTS pg_temp.media_ai_exact_group`.execute(connection);
    }
  }

  /**
  优先发布可信文件校验和分组，每页提交游标。此阶段无需媒体解码或提供方额度。
  @param connection 调用方持有该所有者运行锁的数据库连接。
  */
  async exactDuplicates(connection: Kysely<DB>): Promise<void> {
    const { ownerId, pilot } = this.scope;
    const signal = this.admissionSignal;
    if (signal.aborted || pilot) return;
    const revision = fingerprint([version, promptVersion, this.provider.id, this.provider.model]);
    let after = await this.catalog.scanPosition(ownerId, exactScan, revision);
    let checked = 0;
    let changed = 0;
    try {
      await this.prepareExactGroups(connection);
      while (!signal.aborted) {
        const { rows } = await sql<Candidate & { anchor: string }>`
          SELECT anchor, 'exact_duplicate' AS kind, key, ARRAY['source_checksum'] AS sources, ids
          FROM pg_temp.media_ai_exact_group WHERE anchor > ${after}::uuid ORDER BY anchor LIMIT 128
        `.execute(connection);
        if (rows.length === 0) break;
        for (const candidate of rows) {
          if (signal.aborted) return;
          try {
            await this.compare(mediaAiGroupId(ownerId, candidate.kind, candidate.key), candidate, null, this.provider);
          } catch (error) {
            if (!(error instanceof AnalysisError) || error.code !== 'source_changed') throw error;
            // 正常的分组扫描会按新目录复查；这里先保留已有评审并报告变更。
            changed++;
          }
          checked++;
        }
        after = rows.at(-1)!.anchor;
        await this.catalog.saveScanPosition(ownerId, exactScan, revision, after);
      }
    } finally {
      await sql`DROP TABLE IF EXISTS pg_temp.media_ai_exact_group`.execute(connection);
      if (checked > 0) console.info(JSON.stringify({ profile: 'exact_duplicate', checked, sourceChanged: changed }));
    }
  }

  /**
  @param pageSize 一批纳入排查的照片数。
  @param connection 整轮保持的会话连接，存放目录快照的精确重复组。
  @returns 处理每批后移交控制权。
  */
  async *batches(pageSize: number, connection: Kysely<DB>): AsyncGenerator<void, void> {
    if (this.admissionSignal.aborted) return;
    try {
      await this.prepareExactGroups(connection);
      yield* this.discoverBatches(pageSize, connection);
    } finally {
      await sql`DROP TABLE IF EXISTS pg_temp.media_ai_exact_group`.execute(connection);
    }
  }

  /**
  每轮只聚合一次快照中的可信校验和，之后按组首成员查找，避免逐张回扫目录。
  @param connection 评审会话连接，临时表和索引只在该会话可见。
  */
  private async prepareExactGroups(connection: Kysely<DB>): Promise<void> {
    const { ownerId, pilot } = this.scope;
    const allow = pilot?.get('photo');
    const inPilot = allow ? sql`and a.id = any(${'{' + allow.join(',') + '}'}::uuid[])` : sql``;
    await sql`
      CREATE TEMP TABLE media_ai_exact_group AS
      WITH signatures AS (
        SELECT a.id, ${assetContentChecksum('a')} AS checksum
        FROM asset a
        WHERE a."ownerId" = ${ownerId}::uuid AND a.type = 'IMAGE' AND NOT a."isOffline"
          AND a."deletedAt" IS NULL AND a.visibility IN ('timeline', 'archive') ${inPilot}
      ), groups AS (
        SELECT encode(checksum, 'hex') AS key, (array_agg(id ORDER BY id))[1:512] AS ids
        FROM signatures WHERE checksum IS NOT NULL GROUP BY checksum HAVING count(*) > 1
      )
      SELECT ids[1] AS anchor, key, ids FROM groups
    `.execute(connection);
    await sql`CREATE UNIQUE INDEX ON pg_temp.media_ai_exact_group (anchor)`.execute(connection);
  }

  /**
  @param pageSize 一批纳入排查的照片数。
  @param connection 持有精确候选的会话连接。
  @returns 处理每批后移交控制权。比较对象仍按完整所有者或试运行范围选择。
  */
  private async *discoverBatches(pageSize: number, connection: Kysely<DB>): AsyncGenerator<void, void> {
    const { ownerId, pilot } = this.scope;
    const signal = this.admissionSignal;
    const ids = pilot?.get('photo');
    if (pilot) {
      const exact = await sql<{
        anchor: string;
      }>`SELECT anchor FROM pg_temp.media_ai_exact_group ORDER BY anchor`.execute(connection);
      const anchors = new Set(exact.rows.map(({ anchor }) => anchor));
      // 先核验已知重复组，再保留试运行清单内其他分组种子的顺序。
      const sample = [...anchors, ...(ids ?? []).filter((id) => !anchors.has(id))];
      for (let offset = 0; offset < sample.length && !signal.aborted; offset += pageSize) {
        const page = sample.slice(offset, offset + pageSize);
        for (const id of page) {
          const asset = await this.catalog.asset(id, ownerId);
          if (asset) await this.catalog.enqueue([{ id, revision: this.revision(asset) }], groupTask);
        }
        await this.drain(connection, page);
        yield;
      }
      await this.drain(connection, ids ?? [], true);
      return;
    }
    const scanRevision = fingerprint([
      version,
      largeGroupVersion,
      fullGroupVectorProbes,
      promptVersion,
      this.provider.id,
      this.provider.model,
    ]);
    let after = await this.catalog.scanPosition(ownerId, groupTask, scanRevision);
    while (!signal.aborted) {
      const page = await this.catalog.scan(ownerId, 'photo', after, pageSize, false);
      if (page.length === 0) break;
      after = page.at(-1)!.id;
      await this.catalog.enqueue(
        page.map((asset) => ({
          id: asset.id,
          revision: this.revision(asset),
        })),
        groupTask,
      );
      await this.drain(connection, { throughId: after });
      if (!signal.aborted) await this.catalog.saveScanPosition(ownerId, groupTask, scanRevision, after);
      yield;
    }
    await this.drain(connection, { throughId: after }, true);
  }

  /**
  @param asset 输入资产及原生候选状态。
  @returns 关系发现的计划代次。
  */
  private revision(asset: { sourceRevision: string; duplicateId: string | null; stackId: string | null }): string {
    return fingerprint([
      version,
      largeGroupVersion,
      promptVersion,
      this.provider.id,
      this.provider.model,
      this.scope.pilot
        ? fingerprint(['scoped-pilot-neighbours', this.scope.pilot.get('photo') ?? []])
        : ['full', fullGroupVectorProbes],
      asset.sourceRevision,
      asset.duplicateId,
      asset.stackId,
    ]);
  }

  /**
  @param connection 持有精确候选的会话连接。
  @param scope 试运行白名单或全量已扫描上界。
  @param waitForRetry 是否等待已经安排的重试。
  */
  private async drain(connection: Kysely<DB>, scope: ClaimScope, waitForRetry = false): Promise<void> {
    const { ownerId } = this.scope;
    const signal = this.admissionSignal;
    while (!signal.aborted) {
      if (Date.now() >= this.quotaCheckAt) {
        const quotaDelay = (await this.provider.quotaWaitMs?.(signal)) ?? 0;
        this.quotaCheckAt = Date.now() + 120_000;
        if (quotaDelay > 0) {
          console.info(
            JSON.stringify({
              profile: 'group',
              state: 'waiting_for_provider_quota',
              nextCheckAt: new Date(Date.now() + quotaDelay),
            }),
          );
          await sleep(quotaDelay, undefined, { signal }).catch(() => {});
          continue;
        }
      }
      if (signal.aborted) break;
      await this.drainLanes(connection, scope);
      const delay = this.limitedUntil - Date.now();
      if (delay > 0) {
        this.quotaCheckAt = 0;
        await sleep(delay, undefined, { signal }).catch(() => {});
        continue;
      }
      const next = waitForRetry ? await this.catalog.nextAt(ownerId, groupTask, scope) : null;
      if (!next) return;
      await sleep(Math.max(250, Math.min(30_000, next.getTime() - Date.now())), undefined, { signal }).catch(() => {});
    }
  }

  /**
  让空闲通道继续领取同一页的可用任务。完成或故障时等待所有已有租约收尾。
  @param connection 持有精确候选的会话连接。
  @param scope 当前页允许领取的种子范围。
  */
  private async drainLanes(connection: Kysely<DB>, scope: ClaimScope): Promise<void> {
    const { ownerId } = this.scope;
    const signal = this.admissionSignal;
    const idleLanes: VisionProvider[] = [];
    let failed = false;
    /** @param provider 当前通道，在本页内逐个处理已领取的种子。 */
    const run = async (provider: VisionProvider) => {
      try {
        while (!signal.aborted && !failed && this.limitedUntil <= Date.now()) {
          const claim = await this.catalog.claim(ownerId, groupTask, scope);
          if (!claim) return;
          if (failed || signal.aborted) {
            await this.catalog.fail(claim, 'interrupted');
            return;
          }
          await this.evaluate(claim, connection, provider, idleLanes);
        }
      } catch (error) {
        failed = true;
        throw error;
      } finally {
        // 认领循环结束后本页不会继续使用此通道，剩余种子可借它复核独立的成员轮。
        if (!failed) idleLanes.push(provider);
      }
    };
    const results = await Promise.allSettled(this.providers.map((provider) => run(provider)));
    for (const result of results) {
      if (result.status === 'rejected') throw result.reason;
    }
  }

  /**
  比较同一种子的候选关系，并在处理其余候选后记录不可用的媒体。
  @param claim 当前候选发现任务代次。
  @param connection 持有精确候选的会话连接。
  @param provider 此任务占用的模型通道。
  @param idleLanes 同一页可借用且不再认领种子的通道。
  */
  private async evaluate(
    claim: Claim,
    connection: Kysely<DB>,
    provider: VisionProvider,
    idleLanes: VisionProvider[],
  ): Promise<void> {
    const { ownerId, signal } = this.scope;
    try {
      if (signal.aborted || this.limitedUntil > Date.now()) throw new AnalysisError('interrupted');
      const asset = await this.catalog.asset(claim.assetId, ownerId);
      if (!asset) throw new AnalysisError('media_unavailable');
      if (this.revision(asset) !== claim.revision) throw new AnalysisError('source_changed');
      const candidates = await this.candidates(asset.id, connection);
      let missingMedia: AnalysisError | undefined;
      for (const candidate of candidates) {
        if (signal.aborted) throw new AnalysisError('interrupted');
        try {
          await this.compareInOrder(candidate, claim, provider, idleLanes);
        } catch (error) {
          if (!(error instanceof AnalysisError) || error.code !== 'media_unavailable') throw error;
          // 此组缺少画面时仍用本次租约比较剩余组，最后保留种子跳过原因。
          missingMedia = error;
        }
      }
      if (missingMedia) throw missingMedia;
      await this.catalog.finishGroup(claim);
    } catch (error) {
      const code = signal.aborted ? 'interrupted' : error instanceof AnalysisError ? error.code : 'worker_error';
      const delay = await this.catalog.fail(claim, code);
      if (delay) this.limitedUntil = Math.max(this.limitedUntil, Date.now() + delay);
    }
  }

  /**
  @param candidate 当前任务找到的候选组。
  @param claim 当前种子的租约。
  @param provider 已分配给该种子的模型通道。
  @param idleLanes 同一页已退出认领的额外通道。
  @returns 同一组的前一次写入结束后，再检查此候选是否需要比较。
  */
  private async compareInOrder(
    candidate: Candidate,
    claim: Claim,
    provider: VisionProvider,
    idleLanes: VisionProvider[],
  ): Promise<void> {
    const id = mediaAiGroupId(this.scope.ownerId, candidate.kind, candidate.key);
    const previous = this.pendingComparisons.get(id) ?? Promise.resolve();
    // 先登记队尾再异步等待，后续种子的分组读写不会插队。失败的评审由各自任务记录。
    const job = previous.catch(() => {}).then(() => this.compare(id, candidate, claim, provider, idleLanes));
    this.pendingComparisons.set(id, job);
    try {
      await job;
    } finally {
      if (this.pendingComparisons.get(id) === job) this.pendingComparisons.delete(id);
    }
  }

  /**
  收集同所有者、在线且可见的候选。CLIP 相似度只用于提议关系，不直接判定重复。
  @param anchorId 当前照片 UUID。
  @param connection 持有精确候选的会话连接。
  @returns 按稳定优先级排列的候选关系及支持提议的线索类别，不含原始 EXIF。
  */
  private async candidates(anchorId: string, connection: Kysely<DB>): Promise<Candidate[]> {
    const { db } = this.catalog;
    const { ownerId, pilot } = this.scope;
    const allow = pilot?.get('photo');
    const inPilot = allow ? sql`and a.id = any(${'{' + allow.join(',') + '}'}::uuid[])` : sql``;
    const result = await sql<Candidate>`
      WITH anchor AS (
        SELECT "duplicateId", "stackId", "fileCreatedAt" FROM asset WHERE id = ${anchorId}::uuid
      ), strong AS (
        SELECT 'visual_duplicate' AS kind, s."duplicateId"::text AS key, 'immich_duplicate' AS marker, a.id
        FROM anchor s JOIN asset a ON a."duplicateId" = s."duplicateId"
        UNION ALL
        SELECT 'burst_sequence', s."stackId"::text, 'immich_stack_and_time', a.id
        FROM anchor s JOIN asset a ON a."stackId" = s."stackId"
          AND a."fileCreatedAt" between s."fileCreatedAt" - interval '12 seconds' and s."fileCreatedAt" + interval '12 seconds'
      ), filtered AS (
        SELECT strong.* FROM strong JOIN asset a ON a.id = strong.id
        WHERE a."ownerId" = ${ownerId}::uuid AND a.type = 'IMAGE' AND NOT a."isOffline"
          AND a."deletedAt" IS NULL AND a.visibility IN ('timeline', 'archive') ${inPilot}
      )
      SELECT 'exact_duplicate' AS kind, key, ARRAY['source_checksum'] AS sources, ids FROM pg_temp.media_ai_exact_group
      WHERE anchor = ${anchorId}::uuid
      UNION ALL
      SELECT kind, key, ARRAY[marker] AS sources, (array_agg(id ORDER BY id))[1:512] AS ids
      FROM filtered GROUP BY kind, key, marker HAVING count(*) > 1
      ORDER BY 1
    `.execute(connection);
    const candidates = result.rows.filter(({ ids }) => ids[0] === anchorId);
    // 试运行只比较同一白名单内的向量，避免先取全库近邻再截断导致漏掉样本。
    const neighbours = allow
      ? sql`
        WITH scoped AS MATERIALIZED (
          SELECT "assetId", embedding FROM smart_search WHERE "assetId" = any(${'{' + allow.join(',') + '}'}::uuid[])
        )
        SELECT scoped."assetId" AS id, scoped.embedding <=> entry.embedding AS distance
        FROM scoped CROSS JOIN entry WHERE scoped."assetId" > entry.id
        ORDER BY distance, id LIMIT 20
      `
      : sql`
        SELECT ss."assetId" AS id, ss.embedding <=> (SELECT embedding FROM entry) AS distance
        FROM smart_search ss WHERE exists (SELECT 1 FROM entry)
        ORDER BY ss.embedding <=> (SELECT embedding FROM entry) LIMIT 20
      `;
    const near = await db.transaction().execute(async (tx) => {
      // 试运行直接计算白名单内的距离。全量的索引参数仅在本事务生效。
      if (!allow) await sql`set local vchordrq.probes = ${sql.lit(fullGroupVectorProbes)}`.execute(tx);
      return sql<{ id: string; kind: GroupKind; sources: string[] }>`
      WITH entry AS (
        SELECT a.id, a."fileCreatedAt", a.thumbhash, ss.embedding
        FROM asset a JOIN smart_search ss ON ss."assetId" = a.id WHERE a.id = ${anchorId}::uuid
      ), neighbours AS (
        ${neighbours}
      ), matches AS (
        SELECT a.id, n.distance, abs(extract(epoch from a."fileCreatedAt" - entry."fileCreatedAt")) AS seconds,
          a.thumbhash = entry.thumbhash AS same_thumbhash,
          e.make = ref.make AND e.model = ref.model AND e."lensModel" = ref."lensModel" AS same_camera,
          abs(e.latitude - ref.latitude) < .002 AND abs(e.longitude - ref.longitude) < .002 AS nearby_gps,
          regexp_replace(a."originalFileName", '[0-9]+(\.[^.]+)$', '\\1') =
            regexp_replace(original."originalFileName", '[0-9]+(\.[^.]+)$', '\\1') AS similar_name
        FROM neighbours n JOIN asset a ON a.id = n.id CROSS JOIN entry
        JOIN asset original ON original.id = entry.id
        LEFT JOIN asset_exif e on e."assetId" = a.id LEFT JOIN asset_exif ref on ref."assetId" = entry.id
        WHERE a."ownerId" = ${ownerId}::uuid AND a.id > entry.id AND a.type = 'IMAGE' AND NOT a."isOffline"
          AND a."deletedAt" IS NULL AND a.visibility IN ('timeline', 'archive') ${inPilot}
          -- 先排除文件副本，再为每种关系挑最近的候选。
          AND (${assetContentChecksum('a')} = ${assetContentChecksum('original')}) IS NOT TRUE
          AND (original."duplicateId" IS NULL OR original."duplicateId" IS DISTINCT FROM a."duplicateId")
          AND (original."stackId" IS NULL OR original."stackId" IS DISTINCT FROM a."stackId")
      ), classified AS (
        SELECT matches.*, CASE
          WHEN same_thumbhash AND distance <= .08 THEN 'visual_duplicate'
          WHEN seconds <= 4 AND distance <= .15 AND (same_camera OR similar_name) THEN 'burst_sequence'
          WHEN seconds <= 600 AND distance <= .17 AND (nearby_gps OR seconds <= 60) THEN 'same_scene'
          WHEN distance <= .09 THEN 'same_subject'
        END AS kind
        FROM matches
      )
      -- 只记录参与此类候选判定的条件；原始坐标、拍摄时间及相机字段不进入评审结果。
      SELECT DISTINCT ON (kind) id, kind, array_remove(ARRAY[
        'clip_and_capture_context',
        CASE WHEN kind = 'visual_duplicate' THEN 'thumbhash_equal' END,
        CASE WHEN kind = 'burst_sequence' THEN 'capture_within_4s' END,
        CASE WHEN kind = 'burst_sequence' AND same_camera THEN 'same_camera_lens' END,
        CASE WHEN kind = 'burst_sequence' AND similar_name THEN 'similar_filename' END,
        CASE WHEN kind = 'same_scene' THEN
          CASE WHEN seconds <= 60 THEN 'capture_within_60s' ELSE 'capture_within_10m' END
        END,
        CASE WHEN kind = 'same_scene' AND nearby_gps THEN 'nearby_gps' END
      ], NULL) AS sources
      FROM classified WHERE kind IS NOT NULL ORDER BY kind, distance
      `.execute(tx);
    });
    for (const match of near.rows) {
      candidates.push({
        key: anchorId + ':' + match.id,
        kind: match.kind,
        sources: match.sources,
        ids: [anchorId, match.id],
      });
    }
    return candidates;
  }

  /**
  @param id 候选组的持久标识。调用方已取得此组的进程内写入顺序。
  @param candidate 当前候选、关系与成员。
  @param claim 当前已认领的资产任务。持锁的精确重复阶段可直接发布校验和证据。
  @param provider 已分配给该种子的模型通道。
  @param idleLanes 已完成本页认领的通道，缺省时各成员轮顺序执行。
  @throws 原片或成员目录版本变化时抛出 source_changed，交由任务状态记录。
  */
  private async compare(
    id: string,
    candidate: Candidate,
    claim: Claim | null,
    provider: VisionProvider,
    idleLanes: VisionProvider[] = [],
  ): Promise<void> {
    const started = Date.now();
    const { ownerId, directory, signal } = this.scope;
    if (signal.aborted) throw new AnalysisError('interrupted');
    const assets = await Promise.all(candidate.ids.map((id) => this.catalog.asset(id, ownerId)));
    if (assets.some((asset) => !asset || asset.type !== AssetType.Image)) throw new AnalysisError('source_changed');
    // 同一完整内容的副本由校验和组交付。混合了不同内容的候选仍逐张比较。
    const checksum = assets[0]?.sourceChecksum;
    if (
      candidate.kind !== 'exact_duplicate' &&
      checksum &&
      assets.every((asset) => asset?.sourceChecksum === checksum)
    ) {
      return;
    }
    // 若目录在本轮发生变化，旧快照的精确重复证据不能发布。
    if (candidate.kind === 'exact_duplicate' && assets.some((asset) => asset?.sourceChecksum !== candidate.key)) {
      throw new AnalysisError('source_changed');
    }
    const algorithmVersion =
      candidate.kind !== 'exact_duplicate' && candidate.ids.length > 8 ? largeGroupVersion : version;
    const comparison = groupReviewPrompt(candidate.kind);
    const inputParts = [provider.id, provider.model, ...assets.map((asset) => [asset!.id, asset!.sourceRevision])];
    const inputFingerprint = fingerprint([algorithmVersion, comparison.version, ...inputParts]);
    const previous = await this.catalog.db
      .selectFrom('fork_asset_ai_group')
      .select(['inputFingerprint', 'basis'])
      .where('id', '=', id)
      .executeTakeFirst();
    if (previous?.inputFingerprint === inputFingerprint) return;
    // 目录型扫描看不到补核的旧成员，不能用一个不完整的候选覆盖已核对的组。
    if (candidate.kind === 'exact_duplicate' && previous?.basis.sources?.includes(legacyExactSource)) return;
    // 视觉重复的提示词补充只用于新组或已变化的媒体；不重新请求仍有效的旧评审。
    if (
      comparison.version !== promptVersion &&
      previous?.inputFingerprint === fingerprint([algorithmVersion, promptVersion, ...inputParts])
    )
      return;

    const rounds: GroupInputRound[] = [];
    let reply: GroupReview;
    if (candidate.kind === 'exact_duplicate') {
      // 完整原片校验和相同，模型无法从同一字节中选出更好的曝光或构图。
      reply = {
        accepted: true,
        confidence: 1,
        reason: '源文件内容校验和一致',
        members: candidate.ids.map((_, imageIndex) => ({
          imageIndex,
          rank: imageIndex + 1,
          recommendation: imageIndex === 0 ? 'primary_keep' : 'duplicate_candidate',
          selectionReason: '同内容副本，按稳定顺序显示；保留决定由用户作出',
          comparison: ['内容校验和一致'],
        })),
      };
    } else {
      if (!claim) throw new AnalysisError('worker_error');
      const tmp = await mkdtemp(path.join(directory, 'group-'));
      try {
        const sampled = new Map<number, Promise<{ path: string; frame: InputFrame; identity: MediaIdentity }>>();
        /** @param index 当前成员在候选组中的位置。@returns 已采样整图及其原片身份。 */
        const readSample = async (index: number) => {
          const asset = assets[index]!;
          const memberDirectory = path.join(tmp, String(index));
          await mkdir(memberDirectory);
          const identity = await mediaIdentity(asset, signal);
          const prepared = await this.sampler.photo(asset, memberDirectory, false);
          if (!(await sourceUnchanged(asset, identity))) throw new AnalysisError('source_changed');
          return { path: prepared.images[0], frame: prepared.manifest.frames[0], identity };
        };
        let nextRound = 0;
        /**
        @param indices 原候选序号。
        @param round 比较全组关系或其中的首选。
        @param lane 只在本轮内使用的模型通道。
        @returns 经成员索引及排名校验的单轮结果。
        */
        const reviewRound = async (indices: number[], round: GroupInputRound['round'], lane = provider) => {
          // 并行时回包可乱序，证据仍按请求的原批次次序保存。
          const roundIndex = nextRound++;
          if (signal.aborted || this.limitedUntil > Date.now()) throw new AnalysisError('interrupted');
          if (!(await this.catalog.renew(claim))) throw new AnalysisError('source_changed');
          const images: string[] = [];
          const frames: GroupInputRound['frames'] = [];
          for (const index of indices) {
            const asset = assets[index]!;
            let pending = sampled.get(index);
            if (!pending) {
              // 多轮共享共同参照的采样状态，不生成第二份同名文件。
              pending = readSample(index);
              sampled.set(index, pending);
            }
            const sample = await pending;
            images.push(sample.path);
            frames.push({ assetId: asset.id, frame: sample.frame });
          }
          const roundStarted = Date.now();
          const { result } = await lane.review({
            profile: 'group',
            attempt: claim,
            images,
            prompt: comparison.text,
            context: {
              proposedKind: candidate.kind,
              imageCount: images.length,
              ...(assets.length > 8 && { round, membershipReferenceIndex: round === 'membership' ? 0 : null }),
            },
            schema: groupReview,
            signal,
          });
          if (
            result.members.length !== images.length ||
            new Set(result.members.map(({ imageIndex }) => imageIndex)).size !== images.length ||
            new Set(result.members.map(({ rank }) => rank)).size !== images.length ||
            result.members.some(({ imageIndex, rank }) => imageIndex >= images.length || rank > images.length)
          )
            throw new AnalysisError('invalid_result');
          // 整组汇总只保留一个理由，各轮判断仍需与这一轮实际输入对应。
          const { accepted, confidence, reason } = result;
          rounds[roundIndex] = {
            round,
            frames,
            elapsedMs: Date.now() - roundStarted,
            verdict: { accepted, confidence, reason },
          };
          return result;
        };
        /** @param batches 大组独立成员轮的画面序号。@returns 按批次顺序完成的成员比较。 */
        const reviewMembership = (batches: number[][]) =>
          reviewMembershipWithIdleLanes(batches, provider, idleLanes, (indices, lane) =>
            reviewRound(indices, 'membership', lane),
          );
        reply = await rankGroup(assets.length, reviewRound, reviewMembership);
        // 长组比较期间原片可能被替换，发布前再核对实际采样的所有成员。
        for (const [index, pending] of sampled) {
          const sample = await pending;
          if (!(await sourceUnchanged(assets[index]!, sample.identity))) throw new AnalysisError('source_changed');
        }
      } finally {
        await rm(tmp, { recursive: true, force: true }).catch(() => {});
      }
    }
    await this.catalog.saveGroup(claim, {
      id,
      ownerId,
      candidate,
      memberRevisions: new Map(assets.map((asset) => [asset!.id, asset!.sourceRevision])),
      inputFingerprint,
      version: algorithmVersion,
      review: reply,
      provider,
      inputEvidence: {
        promptVersion: comparison.version,
        visualFingerprint:
          rounds.length > 0
            ? fingerprint([inputFingerprint, rounds.map(({ round, frames }) => [round, frames])])
            : null,
        rounds,
        elapsedMs: Date.now() - started,
      },
    });
  }
}
