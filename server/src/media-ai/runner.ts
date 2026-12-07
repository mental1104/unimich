import { sql } from 'kysely';
import { mkdtemp, rm } from 'node:fs/promises';
import path from 'node:path';
import { setTimeout as sleep } from 'node:timers/promises';
import { AssetType } from 'src/enum.js';
import {
  AnalysisError,
  photoPrompt,
  photoReview,
  pipelineVersionFor,
  promptVersion,
  schemaVersion,
  videoPrompt,
  videoReview,
  type AnalysisProfile,
} from 'src/media-ai/contract.js';
import { matchesVideoEvidence, mediaIdentity, sourceUnchanged, type MediaSampler } from 'src/media-ai/media.js';
import type { VisionProvider } from 'src/media-ai/provider.js';
import { fingerprint, taskName, type Claim, type ClaimScope, type MediaAiRepository } from 'src/media-ai/repository.js';
import { MediaAiLaneLimits } from 'src/media-ai/schedule.js';

/** 一次后台运行的固定所有者与执行范围。试运行白名单与全量补样清单互相独立。 */
export interface RunScope {
  ownerId: string;
  directory: string;
  includeHidden: boolean;
  signal: AbortSignal;
  /** 暂停领取新任务的信号；在途任务仍由 signal 单独控制。 */
  admissionSignal?: AbortSignal;
  pilot?: Map<AnalysisProfile, string[]>;
  priorityPhotos?: readonly string[];
  concurrency?: Readonly<Record<AnalysisProfile, number>>;
}

/** 顺序运行照片和视频阶段，通道数控制解码和模型并发，限流时同步降速。 */
export class MediaAiRunner {
  private limitedUntil = 0;
  private readonly laneLimits: MediaAiLaneLimits;
  private providerFailures = 0;
  private quotaCheckAt = 0;
  private readonly admissionSignal: AbortSignal;
  private readonly pendingInputs = new Map<string, Promise<void>>();

  /**
  @param catalog 独立结果及队列库。
  @param sampler 只读媒体输入。
  @param providers 一个通道对应一个独立模型连接。
  @param scope 所有者、试运行边界及停止信号。
  */
  constructor(
    private readonly catalog: MediaAiRepository,
    private readonly sampler: MediaSampler,
    private readonly providers: VisionProvider[],
    private readonly scope: RunScope,
  ) {
    this.laneLimits = new MediaAiLaneLimits(providers.length, scope.concurrency);
    this.admissionSignal = scope.admissionSignal ?? scope.signal;
  }

  /**
  @param profile 当前阶段。
  @param pageSize 最多认领的当前扫描页资产数。
  @returns 每页处理后移交控制权，最后消化该阶段有界重试。
  */
  async *batches(profile: AnalysisProfile, pageSize: number): AsyncGenerator<void, void> {
    const { ownerId, includeHidden, pilot, priorityPhotos } = this.scope;
    const signal = this.admissionSignal;
    const provider = this.providers[0];
    const providerKey = provider.id + ':' + provider.model;
    const name = taskName(profile);
    if (pilot) {
      const ids = pilot.get(profile) ?? [];
      for (let offset = 0; offset < ids.length && !signal.aborted; offset += pageSize) {
        const page = ids.slice(offset, offset + pageSize);
        for (const id of page) {
          const asset = await this.catalog.asset(id, ownerId);
          if (asset)
            await this.catalog.enqueue([{ id, revision: this.catalog.revision(asset, profile, providerKey) }], name);
        }
        await this.drain(profile, providerKey, page, false);
        yield;
      }
      await this.drain(profile, providerKey, ids);
      return;
    }

    // 全量补样使用同一结果代次和输入复用；补样的资产键不参与全量分页位置。
    if (profile === 'photo' && priorityPhotos && priorityPhotos.length > 0 && !signal.aborted) {
      const assets = await this.catalog.priorityPhotos(ownerId, priorityPhotos, includeHidden);
      if (assets.length > 0) {
        await this.catalog.enqueue(
          assets.map((asset) => ({ id: asset.id, revision: this.catalog.revision(asset, profile, providerKey) })),
          name,
        );
        await this.drain(
          profile,
          providerKey,
          assets.map(({ id }) => id),
        );
        yield;
      }
    }

    const scanRevision = fingerprint([
      providerKey,
      schemaVersion,
      pipelineVersionFor(profile),
      promptVersion,
      includeHidden,
    ]);
    let after = await this.catalog.scanPosition(ownerId, name, scanRevision);
    while (!signal.aborted) {
      const assets = await this.catalog.scan(ownerId, profile, after, pageSize, includeHidden);
      if (assets.length === 0) break;
      await this.catalog.enqueue(
        assets.map((asset) => ({ id: asset.id, revision: this.catalog.revision(asset, profile, providerKey) })),
        name,
      );
      after = assets.at(-1)!.id;
      // 已到期的旧页重试一起处理，未到期的重试不阻止扫描推进。
      await this.drain(profile, providerKey, { throughId: after }, false);
      if (!signal.aborted) await this.catalog.saveScanPosition(ownerId, name, scanRevision, after);
      yield;
    }
    await this.drain(profile, providerKey, { throughId: after });
  }

  /**
  按通道空闲情况认领本页任务，慢请求不阻挡其他通道继续处理。
  @param profile 本轮媒体 Profile。
  @param providerKey 当前工作的指纹配置。
  @param scope 允许领取的试运行白名单或全量已扫描上界。
  @param waitForRetry 扫描结束后等待已安排的有限重试。
  */
  private async drain(
    profile: AnalysisProfile,
    providerKey: string,
    scope: ClaimScope,
    waitForRetry = true,
  ): Promise<void> {
    const { ownerId } = this.scope;
    const signal = this.admissionSignal;
    const name = taskName(profile);
    const running = new Map<number, Promise<void>>();
    let failure: { error: unknown } | undefined;
    let probedBackoffUntil = 0;
    try {
      while (!signal.aborted && !failure) {
        if (this.limitedUntil > Date.now()) {
          if (running.size > 0) await Promise.race(running.values());
          else {
            // 一页在同一次退避内只探测一次，避免重复解码不命中的素材。
            if (!this.scope.pilot && probedBackoffUntil !== this.limitedUntil) {
              probedBackoffUntil = this.limitedUntil;
              await this.reuseDuringBackoff(profile, providerKey, scope, probedBackoffUntil);
            }
            // 保留原退避的阶段屏障；即使本页缓存都已完成，也不要提早放行其他阶段的请求。
            const wait = this.limitedUntil - Date.now();
            if (wait > 0) await sleep(wait, undefined, { signal }).catch(() => {});
          }
          continue;
        }
        if (running.size >= this.laneLimits.forProfile(profile)) {
          await Promise.race(running.values());
          continue;
        }
        const lane = this.providers.findIndex((_, index) => !running.has(index));
        const provider = this.providers[lane];
        if (Date.now() >= this.quotaCheckAt) {
          const quotaDelay = (await provider.quotaWaitMs?.(signal)) ?? 0;
          this.quotaCheckAt = Date.now() + 120_000;
          if (quotaDelay > 0) {
            console.info(
              JSON.stringify({
                profile,
                state: 'waiting_for_provider_quota',
                nextCheckAt: new Date(Date.now() + quotaDelay),
              }),
            );
            this.limitedUntil = Math.max(this.limitedUntil, Date.now() + quotaDelay);
          }
        }
        if (
          signal.aborted ||
          failure ||
          this.limitedUntil > Date.now() ||
          running.size >= this.laneLimits.forProfile(profile)
        )
          continue;
        const claim = await this.catalog.claim(ownerId, name, scope);
        if (claim) {
          // DB 查询期间也可能出现退避或停止；未启动的租约立即归还，不计尝试次数。
          if (
            signal.aborted ||
            failure ||
            this.limitedUntil > Date.now() ||
            running.size >= this.laneLimits.forProfile(profile)
          ) {
            await this.catalog.fail(claim, 'interrupted');
            continue;
          }
          const job = this.process(profile, claim, provider, providerKey)
            .catch((error: unknown) => {
              failure ??= { error };
            })
            .finally(() => {
              running.delete(lane);
            });
          running.set(lane, job);
          continue;
        }
        if (running.size > 0) {
          await Promise.race(running.values());
          continue;
        }
        const next = waitForRetry ? await this.catalog.nextAt(ownerId, name, scope) : null;
        if (!next) break;
        await sleep(Math.max(250, Math.min(30_000, next.getTime() - Date.now())), undefined, { signal }).catch(
          () => {},
        );
      }
    } finally {
      // 进程退出或数据库故障时等待已启动的通道收尾，再由调用方关闭模型连接。
      await Promise.all(running.values());
    }
    if (failure) throw failure.error;
  }

  /**
  普通调用暂停时用一个通道复采本页少量缓存候选，不启动模型请求。
  @param profile 当前照片或视频阶段。
  @param providerKey 与正常评审一致的指纹配置。
  @param scope 已排进当前阶段的任务范围。
  @param until 已知退避截止时间，到期立即停止领取，回到常规额度检查。
  */
  private async reuseDuringBackoff(
    profile: AnalysisProfile,
    providerKey: string,
    scope: ClaimScope,
    until: number,
  ): Promise<void> {
    const { ownerId } = this.scope;
    const signal = this.admissionSignal;
    const provider = this.providers[0];
    const ids = await this.catalog.queuedCacheCandidates(ownerId, profile, scope, provider);
    for (const id of ids) {
      if (signal.aborted || Date.now() >= until) break;
      const claim = await this.catalog.claim(ownerId, taskName(profile), [id]);
      if (!claim) continue;
      if (signal.aborted) await this.catalog.fail(claim, 'interrupted');
      else await this.process(profile, claim, provider, providerKey, true);
    }
  }

  /**
  准备、推理、校验并原子发布一个资产。任何错误均保留既有结果。
  @param profile 模型输出契约。
  @param claim 当前任务租约。
  @param provider 调用模型的独立通道。
  @param providerKey 用于判定计划版本。
  @param cacheOnly 退避期间只验证旧结果，即使等待结束也不准在本次尝试调用模型。
  */
  private async process(
    profile: AnalysisProfile,
    claim: Claim,
    provider: VisionProvider,
    providerKey: string,
    cacheOnly = false,
  ): Promise<void> {
    const started = Date.now();
    const { ownerId, directory, signal } = this.scope;
    let tmp: string | undefined;
    let releaseInput: (() => void) | undefined;
    try {
      const asset = await this.catalog.asset(claim.assetId, ownerId);
      if (!asset) throw new AnalysisError('media_unavailable');
      const sourceRevision = this.catalog.revision(asset, profile, providerKey);
      if (sourceRevision !== claim.revision) throw new AnalysisError('source_changed');
      const previous = await this.catalog.previous(asset.id, profile);
      if (previous?.sourceRevision === sourceRevision) {
        await this.catalog.complete(claim, asset, undefined, {
          inputFingerprint: previous.inputFingerprint,
          refreshRevision: false,
        });
        return;
      }

      const identity = await mediaIdentity(asset, signal);
      tmp = await mkdtemp(path.join(directory, 'asset-'));
      const { images, manifest, sceneScan } = await (profile === 'photo'
        ? this.sampler.photo(asset, tmp)
        : this.sampler.video(asset, tmp, signal));
      // 记录阶段原因，但不把耗时或失败诊断加入可复用的模型输入。
      if (sceneScan) console.info(JSON.stringify({ event: 'video_scene_scan', ...sceneScan }));
      const frames = manifest.frames.map(({ sha256: _sha256, ...frame }) => frame);
      const pipelineVersion = pipelineVersionFor(profile);
      const inputFingerprint = fingerprint([
        identity.sourceChecksum,
        profile,
        manifest,
        providerKey,
        schemaVersion,
        pipelineVersion,
        promptVersion,
      ]);
      if (previous?.inputFingerprint === inputFingerprint) {
        await this.catalog.complete(claim, asset, undefined, { inputFingerprint, refreshRevision: true });
        return;
      }

      // 试运行保留独立评分；全量时同输入的其他任务等待首份结果提交，再进行数据库查找。
      if (!this.scope.pilot) releaseInput = await this.reserveInput(inputFingerprint);
      if (signal.aborted) throw new AnalysisError('interrupted');
      const stored = releaseInput ? await this.catalog.matchingReview(ownerId, profile, inputFingerprint) : undefined;
      const matching = stored && (profile === 'photo' ? photoReview : videoReview).safeParse(stored.result).data;
      // 解码或等待其他资产提交期间可能开始退避；已获得的缓存仍可发布，未命中则归还任务。
      if (!matching && (cacheOnly || this.limitedUntil > Date.now())) throw new AnalysisError('interrupted');
      const segments = manifest.segments ?? [];
      const context = { frames, segments, scanMode: manifest.scanMode, durationMs: manifest.durationMs };
      // 租约随调用计量保存，模型只接收视觉上下文，试运行与全量沿用同一关联。
      const request = { images, context, signal, attempt: claim };
      const reply = matching
        ? { result: matching, inputTokens: null, outputTokens: null }
        : profile === 'photo'
          ? await provider.review({ ...request, profile, prompt: photoPrompt, schema: photoReview })
          : await provider.review({ ...request, profile, prompt: videoPrompt, schema: videoReview });
      const result = reply.result;
      if (
        'segments' in result &&
        (result.segments.length !== segments.length ||
          result.segments.some(
            (segment, index) => segment.index !== index || !matchesVideoEvidence(segments[index], segment),
          ))
      )
        throw new AnalysisError('invalid_result');

      if (!(await sourceUnchanged(asset, identity))) throw new AnalysisError('source_changed');
      const now = new Date();
      await this.catalog.complete(
        claim,
        asset,
        {
          assetId: asset.id,
          analysisProfile: profile,
          sourceChecksum: identity.sourceChecksum,
          sourceRevision,
          inputFingerprint,
          schemaVersion,
          pipelineVersion,
          promptVersion,
          provider: provider.id,
          modelId: provider.model,
          inputManifest: manifest,
          summary: result.summary,
          sceneType: result.sceneType,
          tags: [...new Set(result.tags)],
          technicalScore: 'technical' in result ? result.technical.score : null,
          aestheticScore: 'aesthetic' in result ? result.aesthetic.score : null,
          keeperScore: 'keeper' in result ? result.keeper.score : null,
          recommendation: result.recommendation,
          confidence: result.confidence,
          result,
          elapsedMs: Date.now() - started,
          inputTokens: reply.inputTokens,
          outputTokens: reply.outputTokens,
          analyzedAt: now,
          updatedAt: now,
        },
        undefined,
        Boolean(matching),
      );
      if (matching) return;
      this.providerFailures = 0;
      this.laneLimits.completed();
    } catch (error) {
      // 仅探测缓存不消耗尝试次数，原队列恢复后仍按正常路径检查和记录真实的媒体错误。
      const code =
        cacheOnly || signal.aborted ? 'interrupted' : error instanceof AnalysisError ? error.code : 'worker_error';
      const delay = await this.catalog.fail(claim, code);
      const providerDown = code === 'provider_unavailable' && ++this.providerFailures >= 3;
      if (delay || providerDown) {
        if (delay) this.quotaCheckAt = 0;
        this.limitedUntil = Math.max(this.limitedUntil, Date.now() + (providerDown ? 300_000 : delay));
        this.laneLimits.backOff();
      }
    } finally {
      releaseInput?.();
      if (tmp) await rm(tmp, { recursive: true, force: true }).catch(() => {});
    }
  }

  /**
  在当前进程内串行处理相同指纹，避免同一批内重复请求外部模型。
  @param fingerprint 实际模型输入指纹，阶段与提供方已纳入计算。
  @returns 发布或失败后释放本次占用并唤醒其他任务的回调。
  */
  private async reserveInput(fingerprint: string): Promise<() => void> {
    let pending = this.pendingInputs.get(fingerprint);
    while (pending) {
      await pending;
      pending = this.pendingInputs.get(fingerprint);
    }
    const { promise, resolve } = Promise.withResolvers<void>();
    this.pendingInputs.set(fingerprint, promise);
    return () => {
      this.pendingInputs.delete(fingerprint);
      resolve();
    };
  }

  /**
  汇总当前运行范围的进度，保留跨运行复用的结果计数及本次全量扫描的检查点。
  @param profile 当前运行阶段。
  @returns 计数、稳定原因、时延和 Token。试运行或尚无全量检查点时，scanned 为空。
  */
  async report(profile: AnalysisProfile) {
    const { ownerId, includeHidden, pilot } = this.scope;
    const sample = pilot?.get(profile);
    const name = taskName(profile);
    const scope = sample
      ? sql`a.id = ANY(${'{' + sample.join(',') + '}'}::uuid[])`
      : sql`NOT a."isOffline" AND a."deletedAt" IS NULL
        AND (a.visibility IN ('timeline', 'archive') OR (${includeHidden} AND a.visibility = 'hidden'))`;
    // 汇总在同一数据库快照内读取；全量状态、结果和分母都只纳入当前可处理的资产。
    const result = await sql<{
      total: number;
      pending: number;
      scanned: number | null;
      states: { status: string; reason: string | null; count: number }[];
      results: number;
      averageMs: number | null;
      p95Ms: number | null;
      inputTokens: string | null;
      outputTokens: string | null;
      averageResultBytes: string | null;
    }>`
      WITH eligible AS MATERIALIZED (
        SELECT a.id FROM asset a WHERE a."ownerId" = ${ownerId}::uuid
          AND a.type = ${profile === 'photo' ? AssetType.Image : AssetType.Video} AND ${scope}
      ), states AS (
        SELECT s.status, split_part(s."errorMessage", ':', 2) AS reason, count(*)::integer AS count
        FROM eligible e JOIN "fork_asset_task_status" s ON s."assetId" = e.id
        WHERE s."taskName" = ${name} GROUP BY 1, 2
      ), totals AS (
        SELECT coalesce(${sample?.length ?? null}::integer, count(*)::integer) AS total FROM eligible
      ), checkpoint AS (
        SELECT "afterId" FROM "fork_asset_ai_scan" WHERE "ownerId" = ${ownerId}::uuid
          AND "taskName" = ${name} AND ${pilot === undefined}
      ), reviews AS (
        SELECT count(*)::integer AS results, round(avg(r."elapsedMs"))::integer AS "averageMs",
          percentile_disc(0.95) WITHIN GROUP (ORDER BY r."elapsedMs") AS "p95Ms",
          sum(r."inputTokens") AS "inputTokens", sum(r."outputTokens") AS "outputTokens",
          round(avg(pg_column_size(r.result))) AS "averageResultBytes"
        FROM eligible e JOIN "fork_asset_ai_analysis" r ON r."assetId" = e.id
        WHERE r."analysisProfile" = ${profile}
      )
      SELECT totals.total, greatest(0, totals.total - coalesce((SELECT sum(count)::integer FROM states
        WHERE status IN ('completed', 'failed', 'skipped')), 0)) AS pending,
        (SELECT (SELECT count(*)::integer FROM eligible WHERE id <= checkpoint."afterId") FROM checkpoint) AS scanned,
        coalesce((SELECT json_agg(states ORDER BY status, reason) FROM states), '[]'::json) AS states,
        reviews.* FROM totals CROSS JOIN reviews
    `.execute(this.catalog.db);
    return { profile, ...result.rows[0] };
  }
}
