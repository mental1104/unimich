import { Kysely, sql } from 'kysely';
import { createHash, randomBytes, randomUUID } from 'node:crypto';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { setTimeout as sleep } from 'node:timers/promises';
import sharp from 'sharp';
import { AssetFileType, AssetType, AssetVisibility, ChecksumAlgorithm, RawExtractedFormat } from 'src/enum.js';
import {
  AnalysisError,
  groupReviewPrompt,
  pipelineVersion,
  promptVersion,
  schemaVersion,
  type PhotoReview,
  type VideoReview,
} from 'src/media-ai/contract.js';
import { auditCoverage } from 'src/media-ai/coverage-audit.js';
import { auditGroupInputs } from 'src/media-ai/group-input-audit.js';
import { MediaAiGrouping } from 'src/media-ai/grouping.js';
import { auditGroups } from 'src/media-ai/groups-audit.js';
import { recheckLegacyExact } from 'src/media-ai/legacy-exact.js';
import { MediaSampler } from 'src/media-ai/media.js';
import { auditPilot } from 'src/media-ai/pilot-audit.js';
import type { VisionProvider, VisionReply, VisionRequest } from 'src/media-ai/provider.js';
import { MediaAiRepository, fingerprint, taskName } from 'src/media-ai/repository.js';
import { auditResults } from 'src/media-ai/results-audit.js';
import { MediaAiRunner } from 'src/media-ai/runner.js';
import { LoggingRepository } from 'src/repositories/logging.repository.js';
import { MediaRepository } from 'src/repositories/media.repository.js';
import type { DB } from 'src/schema/index.js';
import { getKyselyConfig } from 'src/utils/database.js';

const task = taskName('photo');
const dimension = {
  score: 3,
  reason: 'Clear subject',
  evidence: ['Subject edges'],
  confidence: 0.8,
  issues: [],
  suggestions: [],
};
const review: PhotoReview = {
  summary: 'Synthetic composition',
  sceneType: 'still_life',
  tags: ['test'],
  recommendation: 'keep',
  confidence: 0.8,
  observations: ['A square'],
  inferences: [],
  genres: ['everyday'],
  content: { subjects: ['A square'], action: 'Static', environment: 'Simple', narrative: 'None', unusualElements: [] },
  technical: dimension,
  aesthetic: dimension,
  keeper: dimension,
  focus: dimension,
  exposure: dimension,
  composition: dimension,
  lightColor: dimension,
  editing: {
    worthwhile: null,
    crop: 'None',
    tonalRecovery: 'Unknown',
    color: 'None',
    monochrome: 'Optional',
    localAdjustments: [],
    irreversibleIssues: [],
  },
};

/** 使用仓库迁移后的真实 PostgreSQL 检查重启、并发与人工决定边界。 */
describe('media AI repository', () => {
  let db: Kysely<DB>;
  let catalog: MediaAiRepository;

  /** 初始化本 spec 的独立数据库。 */
  beforeAll(() => {
    db = new Kysely<DB>(getKyselyConfig({ connectionType: 'url', url: process.env.IMMICH_TEST_POSTGRES_URL! }));
    catalog = new MediaAiRepository(db);
  });

  /** 释放连接，容器由 medium 测试环境管理。 */
  afterAll(async () => {
    await db.destroy();
  });

  /**
  @param exactDuplicate 是否给所有图片相同的文件内容校验和。
  @param count 需要的图片数，至少两份。
  @returns 一位合成用户及图片 UUID，磁盘无需存在文件。
  */
  async function fixtures(exactDuplicate = false, count = 2) {
    const { id: clusterGroupId } = await db
      .insertInto('cluster_group')
      .values({ name: null })
      .returning('id')
      .executeTakeFirstOrThrow();
    const { id: ownerId } = await db
      .insertInto('user')
      .values({
        clusterGroupId,
        email: randomUUID() + '@example.test',
        name: 'Media AI test',
        pinCode: null,
        deletedAt: null,
        oauthId: null,
        avatarColor: null,
        quotaSizeInBytes: null,
      })
      .returning('id')
      .executeTakeFirstOrThrow();
    const now = new Date();
    const checksum = randomBytes(20);
    const assets = await db
      .insertInto('asset')
      .values(
        Array.from({ length: count }, () => ({
          ownerId,
          type: AssetType.Image,
          originalPath: '/fixture.jpg',
          originalFileName: 'fixture.jpg',
          checksum: randomBytes(20),
          contentChecksum: exactDuplicate ? checksum : null,
          checksumAlgorithm: ChecksumAlgorithm.sha1File,
          visibility: AssetVisibility.Timeline,
          fileCreatedAt: now,
          fileModifiedAt: now,
          localDateTime: now,
        })),
      )
      .returning('id')
      .execute();
    return { ownerId, id: assets[0].id, second: assets[1].id, ids: assets.map(({ id }) => id) };
  }

  /** 活动游标要检出无任务及未知状态；在途、失败、跳过或游标后的未入队项各自计数。 */
  it('accounts for coverage gaps without crossing the owner or stage scope', async () => {
    const { ownerId, ids } = await fixtures(false, 14);
    const { id: outside } = await fixtures();
    const [
      missing,
      unexpected,
      queued,
      running,
      failed,
      skipped,
      completed,
      later,
      hiddenPhoto,
      locked,
      offline,
      deleted,
      archivedVideo,
      hiddenVideo,
    ] = ids.toSorted();
    await db
      .updateTable('asset')
      .set({ visibility: AssetVisibility.Hidden })
      .where('id', 'in', [hiddenPhoto, hiddenVideo])
      .execute();
    await db.updateTable('asset').set({ visibility: AssetVisibility.Locked }).where('id', '=', locked).execute();
    await db.updateTable('asset').set({ isOffline: true }).where('id', '=', offline).execute();
    await db.updateTable('asset').set({ deletedAt: new Date() }).where('id', '=', deleted).execute();
    await db
      .updateTable('asset')
      .set({ type: AssetType.Video })
      .where('id', 'in', [archivedVideo, hiddenVideo])
      .execute();
    await db
      .updateTable('asset')
      .set({ visibility: AssetVisibility.Archive })
      .where('id', '=', archivedVideo)
      .execute();
    await db
      .insertInto('fork_asset_task_status')
      .values([
        { assetId: unexpected, taskName: task, status: 'unknown' },
        { assetId: queued, taskName: task, status: 'queued' },
        { assetId: running, taskName: task, status: 'running' },
        { assetId: failed, taskName: task, status: 'failed' },
        { assetId: skipped, taskName: task, status: 'skipped' },
        { assetId: completed, taskName: task, status: 'completed' },
        { assetId: outside, taskName: task, status: 'completed' },
        { assetId: hiddenPhoto, taskName: taskName('group'), status: 'completed' },
      ])
      .execute();
    await catalog.saveScanPosition(ownerId, task, 'test', completed);
    await catalog.saveScanPosition(ownerId, taskName('group'), 'test', missing);
    await catalog.saveScanPosition(ownerId, taskName('video'), 'test', later);

    const coverage = await auditCoverage(db, ownerId, false);
    expect(coverage.photo).toEqual({
      eligible: 8,
      scanned: 7,
      notQueued: 2,
      queued: 1,
      running: 1,
      completed: 1,
      failed: 1,
      skipped: 1,
      unknownStatus: 1,
      untrackedBehindCheckpoint: 2,
      published: 0,
      completedWithoutResult: 1,
      completedWithDifferentRevision: 0,
      complete: false,
    });
    expect(coverage.video).toMatchObject({ eligible: 1, scanned: 0, untrackedBehindCheckpoint: 0 });
    expect(coverage.group).toMatchObject({
      eligible: 8,
      scanned: 1,
      untrackedBehindCheckpoint: 1,
      completed: 0,
      published: null,
      complete: false,
    });
    const withHidden = await auditCoverage(db, ownerId, true);
    expect(withHidden.photo.eligible).toBe(9);
    expect(withHidden.video.eligible).toBe(2);
    expect(withHidden.group).toEqual(coverage.group);
  });

  /** 全量结束清掉游标后，真实提交的任务仍能验收；旧结果、重新排队和缺失的结果均不能算完成。 */
  it('certifies coverage after the checkpoint is cleared only when task and result agree', async () => {
    const { ownerId, id, second } = await fixtures();
    for (const assetId of [id, second]) {
      const asset = (await catalog.asset(assetId, ownerId))!;
      const revision = catalog.revision(asset, 'photo', 'fixture:fixture');
      await catalog.enqueue([{ id: assetId, revision }], task);
      const claim = (await catalog.claim(ownerId, task, [assetId]))!;
      expect(
        await catalog.complete(claim, asset, {
          assetId,
          analysisProfile: 'photo',
          sourceChecksum: 'fixture',
          sourceRevision: claim.revision,
          schemaVersion,
          pipelineVersion,
          promptVersion,
          provider: 'fixture',
          modelId: 'fixture',
          inputManifest: {
            mediaType: 'photo',
            frames: [{ source: 'original', width: 32, height: 24, sha256: 'a'.repeat(64) }],
          },
          inputFingerprint: 'fixture',
          summary: review.summary,
          sceneType: review.sceneType,
          tags: review.tags,
          recommendation: review.recommendation,
          confidence: review.confidence,
          technicalScore: 3,
          aestheticScore: 3,
          keeperScore: 3,
          elapsedMs: 1,
          result: review,
          analyzedAt: new Date(),
        }),
      ).toBe(true);
      await catalog.enqueue([{ id: assetId, revision }], taskName('group'));
      await catalog.finishGroup((await catalog.claim(ownerId, taskName('group'), [assetId]))!);
    }
    await catalog.saveScanPosition(ownerId, task, 'test', [id, second].sort()[1]);
    await catalog.finishScan(ownerId);
    const complete = await auditCoverage(db, ownerId, false);
    expect(complete.photo).toMatchObject({
      eligible: 2,
      scanned: null,
      untrackedBehindCheckpoint: null,
      completed: 2,
      published: 2,
      complete: true,
    });
    expect(complete.group).toMatchObject({ eligible: 2, scanned: null, completed: 2, published: null, complete: true });
    expect(complete.video).toMatchObject({ eligible: 0, scanned: null, published: 0, complete: true });

    await catalog.enqueue([{ id, revision: 'newer' }], task);
    const recheck = await auditCoverage(db, ownerId, false);
    expect(recheck.photo).toMatchObject({
      queued: 1,
      published: 2,
      completedWithDifferentRevision: 0,
      complete: false,
    });
    // 模拟一次受损恢复：一条终态指向旧结果，另一条终态仍在，结果却不存在。
    await db
      .updateTable('fork_asset_task_status')
      .set({ status: 'completed' })
      .where('assetId', '=', id)
      .where('taskName', '=', task)
      .execute();
    await db.deleteFrom('fork_asset_ai_analysis').where('assetId', '=', second).execute();
    const inconsistent = await auditCoverage(db, ownerId, false);
    expect(inconsistent.photo).toMatchObject({
      scanned: null,
      completed: 2,
      published: 1,
      completedWithDifferentRevision: 1,
      completedWithoutResult: 1,
      complete: false,
    });
  });

  /** 配置填错所有者不能通过一个虚假的空图库验收。 */
  it('rejects completion reports for an unknown owner', async () => {
    await expect(auditCoverage(db, randomUUID(), true)).rejects.toThrow('Media AI catalog owner does not exist');
  });

  /** 分组批宽调整后从相同游标接着处理，不能重领已经完成的种子或越过批末。 */
  it('resumes completed group seeds when the full scan batch size changes', async () => {
    const { ownerId, ids } = await fixtures(false, 13);
    const ordered = ids.toSorted();
    const sampler = new MediaSampler(catalog, new MediaRepository(LoggingRepository.create()));
    const reviewWithoutCandidate = vi.fn().mockRejectedValue(new Error('Unexpected model call'));
    const provider: VisionProvider = {
      id: 'fixture',
      model: 'fixture',
      review: reviewWithoutCandidate,
      /** 模型替身没有外部连接。 */
      close() {},
    };
    const scope = { ownerId, directory: '/unused', includeHidden: false, signal: new AbortController().signal };
    await db.connection().execute(async (connection) => {
      const group = new MediaAiGrouping(catalog, sampler, provider, scope);
      const first = group.batches(4, connection);
      try {
        const firstPage = await first.next();
        expect(firstPage.done).toBe(false);
        expect(await catalog.groupProgress(ownerId)).toMatchObject({ scanned: 4, pending: 9 });
      } finally {
        await first.return();
      }
      const checkpoint = await db
        .selectFrom('fork_asset_ai_scan')
        .select(['revision', 'afterId'])
        .where('ownerId', '=', ownerId)
        .where('taskName', '=', taskName('group'))
        .executeTakeFirstOrThrow();
      expect(checkpoint.afterId).toBe(ordered[3]);

      const restarted = new MediaAiGrouping(catalog, sampler, provider, scope);
      const wider = restarted.batches(8, connection);
      try {
        const resumedPage = await wider.next();
        expect(resumedPage.done).toBe(false);
        expect(await catalog.groupProgress(ownerId)).toMatchObject({ scanned: 12, pending: 1 });
        expect(await catalog.scanPosition(ownerId, taskName('group'), checkpoint.revision)).toBe(ordered[11]);
        const finalPage = await wider.next();
        expect(finalPage.done).toBe(false);
        const drained = await wider.next();
        expect(drained.done).toBe(true);
      } finally {
        await wider.return();
      }
    });
    const saved = await db
      .selectFrom('fork_asset_task_status')
      .select(['assetId', 'attempts', 'status'])
      .where('assetId', 'in', ids)
      .where('taskName', '=', taskName('group'))
      .orderBy('assetId')
      .execute();
    expect(saved).toEqual(ordered.map((assetId) => ({ assetId, attempts: 1, status: 'completed' })));
    expect(reviewWithoutCandidate).not.toHaveBeenCalled();
  });

  /** 已扫种子可补查新成员，原游标、原用户决定以及未变化的评审不被重写。 */
  it('rechecks selected completed group seeds without advancing the full scan cursor', async () => {
    const { ownerId, ids } = await fixtures();
    const { id: outside } = await fixtures();
    const [anchor, untouched] = ids.toSorted();
    const directory = await mkdtemp(path.join(tmpdir(), 'media-ai-group-recheck-'));
    try {
      const filename = path.join(directory, 'fixture.png');
      await sharp({ create: { width: 32, height: 24, channels: 3, background: 'green' } })
        .png()
        .toFile(filename);
      const duplicateId = randomUUID();
      await db.updateTable('asset').set({ originalPath: filename, duplicateId }).where('id', 'in', ids).execute();
      const observedSizes: number[] = [];
      const provider: VisionProvider = {
        id: 'fixture',
        model: 'fixture',
        /** 记录候选成员数，模型替身返回有效分组，方便断言实际比较次数。 */
        review<T>({ images, schema }: VisionRequest<T>): Promise<VisionReply<T>> {
          observedSizes.push(images.length);
          const result = schema.parse({
            accepted: true,
            confidence: 0.8,
            reason: 'Related fixtures',
            members: images.map((_, imageIndex) => ({
              imageIndex,
              rank: imageIndex + 1,
              recommendation: imageIndex === 0 ? 'primary_keep' : 'alternative_keep',
              selectionReason: 'Fixture choice',
              comparison: ['Fixture comparison'],
            })),
          });
          return Promise.resolve({ result, inputTokens: null, outputTokens: null });
        },
        /** 模型替身没有连接。 */
        close() {},
      };
      const sampler = new MediaSampler(catalog, new MediaRepository(LoggingRepository.create()));
      const grouping = new MediaAiGrouping(catalog, sampler, provider, {
        ownerId,
        directory,
        includeHidden: false,
        signal: new AbortController().signal,
      });
      await grouping.run();
      const group = await db
        .selectFrom('fork_asset_ai_group')
        .select('id')
        .where('ownerId', '=', ownerId)
        .executeTakeFirstOrThrow();
      const before = await catalog.groupProgress(ownerId);
      expect(before).toMatchObject({ scanned: 2 });
      expect(observedSizes).toEqual([2]);
      const reviewedAt = new Date();
      await db
        .updateTable('fork_asset_ai_group_member')
        .set({ userDecision: 'keep', reviewedAt })
        .where('groupId', '=', group.id)
        .where('assetId', '=', untouched)
        .execute();
      const now = new Date();
      const { checksum } = await db
        .selectFrom('asset')
        .select('checksum')
        .where('id', '=', anchor)
        .executeTakeFirstOrThrow();
      const later = 'ffffffff-ffff-4fff-8fff-000000000017';
      const sameFile = 'ffffffff-ffff-4fff-8fff-000000000018';
      await db
        .insertInto('asset')
        .values(
          [later, sameFile].map((id) => ({
            id,
            ownerId,
            duplicateId: id === later ? duplicateId : null,
            contentChecksum: id === sameFile ? checksum : null,
            originalPath: filename,
            originalFileName: 'fixture.png',
            checksum: randomBytes(20),
            checksumAlgorithm: ChecksumAlgorithm.sha1File,
            type: AssetType.Image,
            visibility: AssetVisibility.Timeline,
            fileCreatedAt: now,
            fileModifiedAt: now,
            localDateTime: now,
          })),
        )
        .execute();
      await db.connection().execute(async (connection) => {
        expect(await grouping.recheck([anchor, outside], connection)).toMatchObject({
          requested: 2,
          eligible: 1,
          requeued: 1,
          states: [{ status: 'completed', count: 1 }],
        });
        expect(observedSizes).toEqual([2, 3]);
        await grouping.recheck([anchor], connection);
        expect(observedSizes).toEqual([2, 3]);
      });
      expect(await catalog.groupProgress(ownerId)).toMatchObject({ total: 4, scanned: 2, pending: 2 });
      const existing = await db
        .selectFrom('fork_asset_ai_group_member')
        .select(['assetId', 'userDecision', 'reviewedAt'])
        .where('groupId', '=', group.id)
        .where('active', '=', true)
        .orderBy('assetId')
        .execute();
      expect(existing.map(({ assetId }) => assetId)).toEqual([anchor, untouched, later]);
      expect(existing[1]).toMatchObject({ assetId: untouched, userDecision: 'keep', reviewedAt });
      expect(
        await db
          .selectFrom('fork_asset_ai_group')
          .select('kind')
          .where('ownerId', '=', ownerId)
          .orderBy('kind')
          .execute(),
      ).toEqual([{ kind: 'exact_duplicate' }, { kind: 'visual_duplicate' }]);
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  });

  /** 扩大视频页后，续跑使用同一代次；既有视频评审不因分页改变而重复调用。 */
  it('resumes saved video results across a change in full scan batch size', async () => {
    const { ownerId, ids } = await fixtures(false, 10);
    const directory = await mkdtemp(path.join(tmpdir(), 'media-ai-video-pages-'));
    try {
      const filename = path.join(directory, 'fixture.mp4');
      await writeFile(filename, 'Video fixture for media identity');
      await db
        .updateTable('asset')
        .set({ type: AssetType.Video, originalPath: filename })
        .where('id', 'in', ids)
        .execute();
      const output: VideoReview = {
        summary: 'A stationary object',
        sceneType: 'object',
        tags: ['object'],
        recommendation: 'keep',
        confidence: 0.8,
        observations: ['Object at the center'],
        inferences: [],
        segments: [
          {
            index: 0,
            subjects: ['Object'],
            action: 'No visible change',
            motion: 'Not assessed with one frame',
            stability: { ...dimension, score: null },
            focus: dimension,
            exposure: dimension,
            composition: dimension,
            editingValue: dimension,
            highlightFrameIndices: [0],
          },
        ],
      };
      const modelUsed = vi.fn();
      const provider: VisionProvider = {
        id: 'fixture',
        model: 'fixture',
        /** 按真实视频契约返回结果，计数以检测续跑时是否重新发出模型评审。 */
        review<T>(request: VisionRequest<T>): Promise<VisionReply<T>> {
          modelUsed();
          return Promise.resolve({ result: request.schema.parse(output), inputTokens: null, outputTokens: null });
        },
        /** 测试不建立模型连接。 */
        close() {},
      };
      const sampler = new MediaSampler(catalog, new MediaRepository(LoggingRepository.create()));
      const prepareVideo = vi.spyOn(sampler, 'video').mockResolvedValue({
        images: [filename],
        manifest: {
          mediaType: 'video',
          durationMs: 1000,
          scanMode: 'scene-cuts',
          frames: [{ source: 'video-frame', width: 32, height: 32, sha256: 'a'.repeat(64), timestampMs: 500 }],
          segments: [{ startMs: 0, endMs: 1000, frameIndices: [0] }],
        },
      });
      const scope = { ownerId, directory, includeHidden: false, signal: new AbortController().signal };
      const runner = new MediaAiRunner(catalog, sampler, [provider, provider, provider], scope);
      const first = runner.batches('video', 3);
      try {
        await first.next();
        expect(await runner.report('video')).toMatchObject({ results: 3, scanned: 3 });
      } finally {
        await first.return();
      }

      const resumed = new MediaAiRunner(catalog, sampler, [provider, provider, provider], scope);
      const wider = resumed.batches('video', 6);
      try {
        await wider.next();
        expect(await resumed.report('video')).toMatchObject({ results: 9, scanned: 9 });
        await wider.next();
        expect(await resumed.report('video')).toMatchObject({ results: 10, scanned: 10, pending: 0 });
      } finally {
        await wider.return();
      }
      expect(prepareVideo).toHaveBeenCalledTimes(10);
      expect(modelUsed).toHaveBeenCalledTimes(10);
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  });

  /** 独立库的验收应分别计数缺失、源版本、算法版本、投影和视频引用问题。 */
  it('audits saved results by owner and visibility without counting missing or old reviews as malformed', async () => {
    const { ownerId, id } = await fixtures();
    const { id: outside } = await fixtures();
    const now = new Date();
    const { id: hidden } = await db
      .insertInto('asset')
      .values({
        ownerId,
        type: AssetType.Video,
        originalPath: '/fixture.mp4',
        originalFileName: 'fixture.mp4',
        checksum: randomBytes(20),
        checksumAlgorithm: ChecksumAlgorithm.sha1File,
        visibility: AssetVisibility.Hidden,
        fileCreatedAt: now,
        fileModifiedAt: now,
        localDateTime: now,
      })
      .returning('id')
      .executeTakeFirstOrThrow();
    const preview = { source: 'original' as const, width: 30, height: 20, sha256: 'a'.repeat(64) };
    const saved = {
      sourceChecksum: 'sha1:fixture',
      schemaVersion,
      pipelineVersion,
      promptVersion,
      provider: 'fixture',
      modelId: 'fixture',
      summary: review.summary,
      sceneType: review.sceneType,
      tags: review.tags,
      recommendation: review.recommendation,
      confidence: review.confidence,
      elapsedMs: 10,
      analyzedAt: now,
    };
    // 字段顺序与采样器一致，数据库将重新排序 JSONB 键；审计不能直接对读取的对象取哈希。
    const fullFrame = { source: preview.source, width: preview.width, height: preview.height, sha256: preview.sha256 };
    const photoInput = {
      mediaType: 'photo' as const,
      frames: [fullFrame, { ...fullFrame, crop: { left: 99, top: 40, width: 30, height: 20 } }],
    };
    const videoInput = {
      mediaType: 'video' as const,
      frames: [{ ...fullFrame, source: 'video-frame' as const, timestampMs: 200 }],
      segments: [{ startMs: 0, endMs: 1000, frameIndices: [0] }],
      durationMs: 1000,
      scanMode: 'scene-cuts' as const,
    };
    const photo = {
      ...saved,
      analysisProfile: 'photo' as const,
      sourceRevision: catalog.revision((await catalog.asset(id, ownerId))!, 'photo', 'fixture:fixture'),
      inputManifest: photoInput,
      inputFingerprint: fingerprint([
        saved.sourceChecksum,
        'photo',
        photoInput,
        'fixture:fixture',
        schemaVersion,
        pipelineVersion,
        promptVersion,
      ]),
      result: { ...review, tags: ['test', 'test'] },
      technicalScore: 3,
      aestheticScore: 3,
      keeperScore: 3,
    };
    const video: VideoReview = {
      summary: review.summary,
      sceneType: review.sceneType,
      tags: review.tags,
      recommendation: review.recommendation,
      confidence: review.confidence,
      observations: review.observations,
      inferences: [],
      segments: [
        {
          index: 0,
          subjects: ['A square'],
          action: 'Static',
          motion: 'Unknown',
          stability: { ...dimension, score: null },
          focus: dimension,
          exposure: dimension,
          composition: dimension,
          editingValue: dimension,
          highlightFrameIndices: [1],
        },
      ],
    };
    // 旧视频结构仍有效，但精彩帧超出实际清单；另一位用户的坏投影不应泄漏进计数。
    await db
      .insertInto('fork_asset_ai_analysis')
      .values([
        { ...photo, assetId: id },
        { ...photo, assetId: outside, technicalScore: 1 },
        {
          ...saved,
          assetId: hidden,
          analysisProfile: 'video',
          sourceRevision: fingerprint([
            (await catalog.asset(hidden, ownerId))!.sourceRevision,
            'video',
            'fixture:fixture',
            schemaVersion,
            pipelineVersion,
            promptVersion,
          ]),
          inputManifest: videoInput,
          inputFingerprint: fingerprint([
            saved.sourceChecksum,
            'video',
            videoInput,
            'fixture:fixture',
            schemaVersion,
            pipelineVersion,
            promptVersion,
          ]),
          result: video,
          technicalScore: null,
          aestheticScore: null,
          keeperScore: null,
        },
      ])
      .execute();
    const visible = await auditResults(db, ownerId, false);
    expect(visible.photo).toEqual({
      eligible: 2,
      checked: 1,
      missing: 1,
      versionMismatch: 0,
      sourceRevisionChecked: 1,
      staleSourceRevision: 0,
      invalidResult: 0,
      projectionErrors: 0,
      manifestErrors: 0,
      fingerprintChecked: 1,
      fingerprintErrors: 0,
      timelineErrors: 0,
      withEvidence: 1,
    });
    expect(visible.video).toMatchObject({ eligible: 0, checked: 0 });
    const allVisible = await auditResults(db, ownerId, true);
    expect(allVisible.video).toEqual({
      eligible: 1,
      checked: 1,
      missing: 0,
      versionMismatch: 1,
      sourceRevisionChecked: 1,
      staleSourceRevision: 0,
      invalidResult: 0,
      projectionErrors: 0,
      manifestErrors: 0,
      fingerprintChecked: 1,
      fingerprintErrors: 0,
      timelineErrors: 1,
      withEvidence: 1,
    });

    // 未编辑的预览进入实际采样范围，用户自己的编辑预览不改变原片评审版本。
    await db
      .insertInto('asset_file')
      .values([
        { assetId: id, type: AssetFileType.FullSize, path: '/fixture-full.jpg', isEdited: false },
        { assetId: hidden, type: AssetFileType.Preview, path: '/edited-video-preview.jpg', isEdited: true },
      ])
      .execute();
    const changed = await auditResults(db, ownerId, true);
    expect(changed.photo).toMatchObject({ checked: 1, staleSourceRevision: 1, fingerprintErrors: 0 });
    expect(changed.video).toMatchObject({ checked: 1, staleSourceRevision: 0, versionMismatch: 1 });

    // 历史采样版本也要按保存代次识别原文件变化，旧结果继续可读。
    await db
      .updateTable('asset')
      .set({ fileModifiedAt: new Date(now.getTime() + 1000) })
      .where('id', '=', hidden)
      .execute();
    const changedOriginal = await auditResults(db, ownerId, true);
    expect(changedOriginal.video).toMatchObject({
      checked: 1,
      versionMismatch: 1,
      staleSourceRevision: 1,
      fingerprintErrors: 0,
    });

    // 合法形状的裁切变化必须命中指纹异常，其他记录的清单格式错误另计。
    await db
      .updateTable('fork_asset_ai_analysis')
      .set({
        inputManifest: {
          ...photoInput,
          frames: [fullFrame, { ...fullFrame, crop: { left: 100, top: 40, width: 30, height: 20 } }],
        },
      })
      .where('assetId', '=', id)
      .execute();
    await db
      .updateTable('fork_asset_ai_analysis')
      .set({ inputManifest: { mediaType: 'video', frames: [] }, technicalScore: 1 })
      .where('assetId', '=', hidden)
      .execute();
    const corrupted = await auditResults(db, ownerId, true);
    expect(corrupted.photo).toMatchObject({ manifestErrors: 0, fingerprintChecked: 1, fingerprintErrors: 1 });
    expect(corrupted.video).toMatchObject({
      checked: 1,
      projectionErrors: 1,
      manifestErrors: 1,
      fingerprintChecked: 0,
      fingerprintErrors: 0,
      timelineErrors: 0,
    });
  });

  /** 同一 RAW 有高分辨率与普通预览时，仅在高分辨率图无法解码时读取内嵌图。 */
  it('tries the embedded RAW preview after an existing full-size preview fails to decode', async () => {
    const { ownerId, id } = await fixtures();
    const directory = await mkdtemp(path.join(tmpdir(), 'media-ai-raw-fallback-'));
    try {
      const raw = path.join(directory, 'fixture.nef');
      const full = path.join(directory, 'full.jpg');
      const preview = path.join(directory, 'preview.jpg');
      const embedded = await sharp({ create: { width: 64, height: 48, channels: 3, background: 'blue' } })
        .jpeg()
        .toBuffer();
      await writeFile(raw, 'RAW fixture with an extractor stub');
      await writeFile(full, 'Damaged preview');
      await writeFile(preview, embedded);
      await db
        .updateTable('asset')
        .set({ originalPath: raw, originalFileName: 'fixture.nef' })
        .where('id', '=', id)
        .execute();
      await db
        .insertInto('asset_file')
        .values([
          { assetId: id, type: AssetFileType.FullSize, path: full },
          { assetId: id, type: AssetFileType.Preview, path: preview },
        ])
        .execute();
      const media = new MediaRepository(LoggingRepository.create());
      const extract = vi
        .spyOn(media, 'extract')
        .mockResolvedValue({ buffer: embedded, format: RawExtractedFormat.Jpeg });
      const sampler = new MediaSampler(catalog, media);
      const asset = (await catalog.asset(id, ownerId))!;

      const first = await sampler.photo(asset, directory);
      expect(first.manifest.frames[0]).toMatchObject({ source: 'embedded-preview', width: 64, height: 48 });
      expect(extract).toHaveBeenCalledExactlyOnceWith(raw);
      await writeFile(full, embedded);
      const second = await sampler.photo(asset, directory);
      expect(second.manifest.frames[0]).toMatchObject({ source: 'fullsize', sha256: first.manifest.frames[0].sha256 });
      expect(extract).toHaveBeenCalledTimes(1);
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  });

  /** 分组计入尚未入队的候选，耗时只取当前范围内已完成且起止时间有效的尝试。 */
  it('reports unqueued group seeds and scopes the full checkpoint separately from the pilot', async () => {
    const { ownerId, id: firstId, second } = await fixtures();
    const [id, later] = [firstId, second].toSorted();
    const { id: outside, ownerId: otherOwnerId } = await fixtures();
    const name = taskName('group');
    await catalog.enqueue(
      [
        { id, revision: 'test' },
        { id: outside, revision: 'test' },
      ],
      name,
    );
    const claim = await catalog.claim(ownerId, name);
    expect(claim).toBeDefined();
    await catalog.finishGroup(claim!);
    await catalog.finishGroup((await catalog.claim(otherOwnerId, name))!);
    const started = new Date('2026-01-01T00:00:00.000Z');
    await db
      .updateTable('fork_asset_task_status')
      .set({ startedAt: started, completedAt: new Date(started.getTime() + 4000) })
      .where('assetId', '=', id)
      .where('taskName', '=', name)
      .execute();
    // 试运行留下的终态不能被当成全量扫描位置。
    expect(await catalog.groupProgress(ownerId)).toMatchObject({ total: 2, pending: 1, scanned: null });
    await catalog.saveScanPosition(ownerId, name, 'test', id);
    expect(await catalog.groupProgress(ownerId)).toEqual({
      total: 2,
      pending: 1,
      scanned: 1,
      timed: 1,
      averageMs: 4000,
      p95Ms: 4000,
      states: [{ status: 'completed', reason: '', count: 1 }],
    });
    expect(await catalog.groupProgress(ownerId, [id])).toEqual({
      total: 1,
      pending: 0,
      scanned: null,
      timed: 1,
      averageMs: 4000,
      p95Ms: 4000,
      states: [{ status: 'completed', reason: '', count: 1 }],
    });
    await db.updateTable('asset').set({ isOffline: true }).where('id', '=', id).execute();
    expect(await catalog.groupProgress(ownerId)).toMatchObject({
      total: 1,
      pending: 1,
      states: [],
      timed: 0,
      averageMs: null,
      p95Ms: null,
    });

    // 取最后一次尝试的起止时间；P95 应按两条真实耗时分布计算。
    await db.updateTable('asset').set({ isOffline: false }).where('id', '=', id).execute();
    await catalog.enqueue([{ id: later, revision: 'test' }], name);
    await catalog.finishGroup((await catalog.claim(ownerId, name))!);
    await db
      .updateTable('fork_asset_task_status')
      .set({ startedAt: started, completedAt: new Date(started.getTime() + 8000) })
      .where('assetId', '=', later)
      .where('taskName', '=', name)
      .execute();
    expect(await catalog.groupProgress(ownerId)).toMatchObject({ timed: 2, averageMs: 6000, p95Ms: 7800 });
  });

  /** 调用计量保留失败和未确认请求，终态写入幂等，结果按图库所有者隔离。 */
  it('counts failed, successful and unconfirmed model submissions independently of asset results', async () => {
    const { ownerId, id, second } = await fixtures();
    const { ownerId: otherOwnerId } = await fixtures();
    const recorder = catalog.callRecorder(ownerId);
    await db.updateTable('asset').set({ type: AssetType.Video }).where('id', '=', second).execute();
    await catalog.enqueue([{ id, revision: 'metering' }], task);
    await catalog.enqueue([{ id, revision: 'metering' }], taskName('group'));
    await catalog.enqueue([{ id: second, revision: 'metering' }], taskName('video'));
    const photo = (await catalog.claim(ownerId, task))!;
    const group = (await catalog.claim(ownerId, taskName('group')))!;
    const video = (await catalog.claim(ownerId, taskName('video')))!;
    const accepted = await recorder.start('photo', 'fixture', 'test', photo);
    const rejected = await recorder.start('group', 'fixture', 'test', group);
    await recorder.start('video', 'fixture', 'test', video);
    await recorder.finish(accepted, 'completed', { inputTokens: 100, outputTokens: 10 });
    await recorder.finish(accepted, 'timeout');
    await recorder.finish(rejected, 'invalid_result', { inputTokens: 80, outputTokens: 5 });
    expect(await catalog.callStats(ownerId)).toMatchObject([
      { profile: 'group', outcome: 'invalid_result', calls: 1, callsWithUsage: 1, inputTokens: 80, outputTokens: 5 },
      { profile: 'photo', outcome: 'completed', calls: 1, callsWithUsage: 1, inputTokens: 100, outputTokens: 10 },
      { profile: 'video', outcome: 'unconfirmed', calls: 1, callsWithUsage: 0, inputTokens: null, averageMs: null },
    ]);
    expect(await catalog.callStats(otherOwnerId)).toEqual([]);
  });

  /** 超时与成功重试关联同一资产，租约变更拒绝旧请求，删资产不影响用量合计。 */
  it('traces calls to retries without retaining deleted asset references', async () => {
    const { ownerId, id } = await fixtures();
    const { ownerId: otherOwnerId } = await fixtures();
    const recorder = catalog.callRecorder(ownerId);
    await catalog.enqueue([{ id, revision: 'trace' }], task);
    const first = (await catalog.claim(ownerId, task))!;
    await expect(catalog.callRecorder(otherOwnerId).start('photo', 'fixture', 'test', first)).rejects.toMatchObject({
      code: 'source_changed',
    });
    await expect(recorder.start('group', 'fixture', 'test', first)).rejects.toMatchObject({ code: 'source_changed' });
    const timedOut = await recorder.start('photo', 'fixture', 'test', first);
    await recorder.finish(timedOut, 'timeout');
    await catalog.fail(first, 'timeout');
    await db
      .updateTable('fork_asset_task_status')
      .set({ queuedAt: sql<Date>`now() - interval '1 second'` })
      .where('assetId', '=', id)
      .where('taskName', '=', task)
      .execute();
    const second = (await catalog.claim(ownerId, task))!;
    await expect(recorder.start('photo', 'fixture', 'test', first)).rejects.toMatchObject({ code: 'source_changed' });
    const succeeded = await recorder.start('photo', 'fixture', 'test', second);
    await recorder.finish(succeeded, 'completed', { inputTokens: 40, outputTokens: 8 });
    const trace = db
      .selectFrom('fork_asset_ai_model_call')
      .select(['assetId', 'taskGeneration', 'taskAttempt', 'outcome', 'inputTokens'])
      .where('ownerId', '=', ownerId)
      .orderBy('taskAttempt');
    expect(await trace.execute()).toEqual([
      { assetId: id, taskGeneration: first.generation, taskAttempt: 1, outcome: 'timeout', inputTokens: null },
      { assetId: id, taskGeneration: second.generation, taskAttempt: 2, outcome: 'completed', inputTokens: 40 },
    ]);
    await db.deleteFrom('asset').where('id', '=', id).execute();
    expect(await trace.execute()).toMatchObject([
      { assetId: null, taskAttempt: 1, outcome: 'timeout' },
      { assetId: null, taskAttempt: 2, outcome: 'completed', inputTokens: 40 },
    ]);
  });

  /** 恢复过期执行并发布同一结果。后续失败不能清除已有评审。 */
  it('claims once, recovers a crashed generation and keeps the prior result when a new attempt fails', async () => {
    const { ownerId, id } = await fixtures();
    const asset = (await catalog.asset(id, ownerId))!;
    await catalog.enqueue([{ id, revision: 'first' }], task);
    const claimed = await Promise.all([catalog.claim(ownerId, task), catalog.claim(ownerId, task)]);
    const prior = claimed.find(Boolean)!;
    expect(claimed.filter(Boolean)).toHaveLength(1);
    expect(prior.revision).toBe('first');

    await db
      .updateTable('fork_asset_task_status')
      .set({ updatedAt: sql<Date>`now() - interval '21 minutes'` })
      .where('assetId', '=', id)
      .execute();
    const recovered = (await new MediaAiRepository(db).claim(ownerId, task))!;
    expect(recovered.generation).toBeGreaterThan(prior.generation);
    expect(recovered.attempts).toBe(2);
    expect(await catalog.complete(prior, asset)).toBe(false);

    expect(
      await catalog.complete(recovered, asset, {
        assetId: id,
        analysisProfile: 'photo',
        sourceRevision: 'first',
        sourceChecksum: 'sha1:test',
        inputFingerprint: 'test',
        schemaVersion,
        pipelineVersion,
        provider: 'fixture',
        modelId: 'fixture',
        promptVersion,
        inputManifest: { mediaType: 'photo', frames: [] },
        summary: review.summary,
        sceneType: review.sceneType,
        tags: review.tags,
        technicalScore: 3,
        aestheticScore: 3,
        keeperScore: 3,
        recommendation: review.recommendation,
        confidence: 0.8,
        result: review,
        elapsedMs: 10,
        inputTokens: null,
        outputTokens: null,
        analyzedAt: new Date(),
      }),
    ).toBe(true);
    await catalog.enqueue([{ id, revision: 'first' }], task);
    expect(await catalog.claim(ownerId, task)).toBeUndefined();
    await catalog.enqueue([{ id, revision: 'second' }], task);
    const next = (await catalog.claim(ownerId, task))!;
    // 指纹发生变化时不能确认复用；相同实际输入则可保留结果并更新目录代次。
    await expect(
      catalog.complete(next, asset, undefined, { inputFingerprint: 'replaced', refreshRevision: true }),
    ).rejects.toMatchObject({ code: 'cached_result_changed' });
    await expect(
      catalog.complete(next, asset, undefined, { inputFingerprint: 'test', refreshRevision: false }),
    ).rejects.toMatchObject({ code: 'cached_result_changed' });
    expect(await catalog.status(ownerId, task)).toMatchObject([{ status: 'running', count: 1 }]);
    expect(await catalog.previous(id, 'photo')).toEqual({ sourceRevision: 'first', inputFingerprint: 'test' });
    expect(await catalog.complete(next, asset, undefined, { inputFingerprint: 'test', refreshRevision: true })).toBe(
      true,
    );

    await catalog.enqueue([{ id, revision: 'third' }], task);
    const failing = (await catalog.claim(ownerId, task))!;
    await catalog.fail(failing, 'invalid_result');
    expect(await catalog.claim(ownerId, task)).toBeUndefined();
    expect(await catalog.previous(id, 'photo')).toEqual({ sourceRevision: 'second', inputFingerprint: 'test' });

    // 模拟读取旧评审后、事务提交前该行消失，确认失败后仍可交回原任务重试。
    await catalog.enqueue([{ id, revision: 'second' }], task);
    const reviewRemoved = (await catalog.claim(ownerId, task))!;
    await db.deleteFrom('fork_asset_ai_analysis').where('assetId', '=', id).execute();
    await expect(
      catalog.complete(reviewRemoved, asset, undefined, { inputFingerprint: 'test', refreshRevision: false }),
    ).rejects.toMatchObject({ code: 'cached_result_changed' });
    expect(await catalog.status(ownerId, task)).toMatchObject([{ status: 'running', count: 1 }]);
    await catalog.fail(reviewRemoved, 'cached_result_changed');
    expect(await catalog.status(ownerId, task)).toEqual([
      { status: 'queued', reason: 'cached_result_changed', count: 1 },
    ]);

    await db.deleteFrom('asset').where('id', '=', id).execute();
    expect(await catalog.previous(id, 'photo')).toBeUndefined();
    expect(await catalog.status(ownerId, task)).toEqual([]);
  });

  /** 扫描下一页时领取已到期的旧页任务，并排除上界外和其他所有者的任务。 */
  it('claims due retries from earlier scanned pages without claiming future pages', async () => {
    const { ownerId, id, second } = await fixtures();
    const { ownerId: otherOwnerId, id: otherId } = await fixtures();
    const [earlier, later] = [id, second].toSorted();
    await catalog.enqueue([{ id: earlier, revision: 'prior' }], task);
    const first = (await catalog.claim(ownerId, task, { throughId: earlier }))!;
    await catalog.fail(first, 'invalid_result');
    await catalog.enqueue(
      [
        { id: later, revision: 'future' },
        { id: otherId, revision: 'other' },
      ],
      task,
    );
    expect(await catalog.claim(ownerId, task, { throughId: earlier })).toBeUndefined();
    expect(await catalog.nextAt(ownerId, task, { throughId: earlier })).toBeInstanceOf(Date);

    await db
      .updateTable('fork_asset_task_status')
      .set({ queuedAt: sql<Date>`now() - interval '1 second'` })
      .where('assetId', '=', earlier)
      .where('taskName', '=', task)
      .execute();
    expect(await catalog.claim(ownerId, task, { throughId: earlier })).toMatchObject({ assetId: earlier, attempts: 2 });
    expect(await catalog.claim(ownerId, task, { throughId: earlier })).toBeUndefined();
    expect(await catalog.claim(ownerId, task, { throughId: later })).toMatchObject({ assetId: later, attempts: 1 });
    expect(await catalog.claim(otherOwnerId, task)).toMatchObject({ assetId: otherId, attempts: 1 });
  });

  /** 再次比较同一组可以更新排序和 AI 推荐，同时保留用户已有的精选决定。 */
  it('updates model recommendations without overwriting a user decision', async () => {
    const { ownerId, id, second } = await fixtures();
    const groupId = randomUUID();
    const task = taskName('group');
    await catalog.enqueue([{ id, revision: 'one' }], task);
    const claim = (await catalog.claim(ownerId, task))!;
    const firstAsset = (await catalog.asset(id, ownerId))!;
    const secondAsset = (await catalog.asset(second, ownerId))!;
    const publication = {
      id: groupId,
      ownerId,
      candidate: { kind: 'exact_duplicate' as const, sources: ['checksum'], ids: [id, second] },
      memberRevisions: new Map([
        [id, firstAsset.sourceRevision],
        [second, secondAsset.sourceRevision],
      ]),
      inputFingerprint: 'one',
      version: 'test',
      provider: { id: 'test', model: 'test' },
      review: { accepted: false, confidence: 0, reason: 'Fixture', members: [] },
    };
    await catalog.saveGroup(claim, publication);
    const reviewedAt = new Date();
    await db
      .updateTable('fork_asset_ai_group_member')
      .set({ userDecision: 'keep', reviewedAt })
      .where('groupId', '=', groupId)
      .where('assetId', '=', id)
      .execute();
    await catalog.saveGroup(claim, {
      ...publication,
      inputFingerprint: 'two',
      review: {
        accepted: true,
        confidence: 1,
        reason: 'Same content',
        members: [
          {
            imageIndex: 0,
            rank: 2,
            recommendation: 'duplicate_candidate',
            selectionReason: 'Same bytes',
            comparison: [],
          },
          {
            imageIndex: 1,
            rank: 1,
            recommendation: 'primary_keep',
            selectionReason: 'Representative',
            comparison: [],
          },
        ],
      },
    });
    expect(
      await db
        .selectFrom('fork_asset_ai_group_member')
        .select(['rank', 'userDecision', 'reviewedAt', 'aiRecommendation'])
        .where('groupId', '=', groupId)
        .where('assetId', '=', id)
        .executeTakeFirst(),
    ).toEqual({
      rank: 2,
      userDecision: 'keep',
      reviewedAt,
      aiRecommendation: 'duplicate_candidate',
    });

    // 只替换非锚点成员的预览，验证仍可见的资产也会使过期评审失效。
    await db
      .insertInto('asset_file')
      .values({ assetId: second, type: AssetFileType.Preview, path: '/new.jpg' })
      .execute();
    await expect(catalog.saveGroup(claim, { ...publication, inputFingerprint: 'stale' })).rejects.toMatchObject({
      code: 'source_changed',
    });
    expect(
      await db
        .selectFrom('fork_asset_ai_group')
        .select(['inputFingerprint', 'accepted'])
        .where('id', '=', groupId)
        .executeTakeFirst(),
    ).toEqual({ inputFingerprint: 'two', accepted: true });
    expect(
      await db
        .selectFrom('fork_asset_ai_group_member')
        .select(['userDecision', 'reviewedAt'])
        .where('groupId', '=', groupId)
        .where('assetId', '=', id)
        .executeTakeFirst(),
    ).toEqual({ userDecision: 'keep', reviewedAt });
  });

  /** 完整内容校验和相同的目录资产直接进入重复组，预览和模型均无需调用。 */
  it('discovers true duplicates through the complete candidate worker', async () => {
    const { ownerId, id, second } = await fixtures(true);
    await db.updateTable('asset').set({ duplicateId: randomUUID() }).where('id', 'in', [id, second]).execute();
    const provider: VisionProvider = {
      id: 'fixture',
      model: 'fixture',
      /** 重复文件不应触发外部模型。 */
      review() {
        throw new Error('Unexpected model call');
      },
      /** 测试没有模型连接。 */
      close() {},
    };
    const sampler = new MediaSampler(catalog, new MediaRepository(LoggingRepository.create()));
    await new MediaAiGrouping(catalog, sampler, provider, {
      ownerId,
      directory: '/unused',
      includeHidden: false,
      signal: new AbortController().signal,
      pilot: new Map([['photo', [id, second]]]),
    }).run();
    const group = await db
      .selectFrom('fork_asset_ai_group')
      .select(['id', 'kind', 'accepted', 'basis'])
      .where('ownerId', '=', ownerId)
      .executeTakeFirstOrThrow();
    expect(group).toMatchObject({
      kind: 'exact_duplicate',
      accepted: true,
      basis: { inputEvidence: { promptVersion, visualFingerprint: null, rounds: [], elapsedMs: expect.any(Number) } },
    });
    const groupCount = await db
      .selectFrom('fork_asset_ai_group')
      .select(sql<number>`count(*)::int`.as('count'))
      .where('ownerId', '=', ownerId)
      .executeTakeFirstOrThrow();
    expect(groupCount.count).toBe(1);
    const members = await db
      .selectFrom('fork_asset_ai_group_member')
      .select(['assetId', 'aiRecommendation'])
      .where('groupId', '=', group.id)
      .orderBy('rank')
      .execute();
    expect(members.map(({ aiRecommendation }) => aiRecommendation)).toEqual(['primary_keep', 'duplicate_candidate']);
    expect(members.map(({ assetId }) => assetId).toSorted()).toEqual([id, second].toSorted());
    expect(await auditPilot(catalog, ownerId, new Map([['photo', [id, second]]]))).toMatchObject({
      groups: { reviewed: 1, accepted: 1, byKind: [{ kind: 'exact_duplicate', reviewed: 1, accepted: 1 }] },
    });
  });

  /** 同一种子的原生视觉组不可解码时，随后发现的同场景组仍发布。 */
  it('keeps comparing other groups when one candidate has unavailable media', async () => {
    const { ownerId, id, second } = await fixtures();
    const [anchor, missing] = [id, second].toSorted();
    const directory = await mkdtemp(path.join(tmpdir(), 'media-ai-group-partial-'));
    try {
      const filename = path.join(directory, 'fixture.jpg');
      await sharp({ create: { width: 40, height: 30, channels: 3, background: 'blue' } })
        .jpeg()
        .toFile(filename);
      const now = new Date();
      await db.updateTable('asset').set({ duplicateId: randomUUID() }).where('id', 'in', [anchor, missing]).execute();
      await db
        .updateTable('asset')
        .set({ originalPath: filename, fileCreatedAt: now })
        .where('id', '=', anchor)
        .execute();
      const { id: related } = await db
        .insertInto('asset')
        .values({
          id: 'fffffff0-0000-4000-a000-000000000002',
          ownerId,
          type: AssetType.Image,
          originalPath: filename,
          originalFileName: 'fixture.jpg',
          checksum: randomBytes(20),
          checksumAlgorithm: ChecksumAlgorithm.sha1File,
          visibility: AssetVisibility.Timeline,
          fileCreatedAt: new Date(now.getTime() + 30_000),
          fileModifiedAt: now,
          localDateTime: now,
        })
        .returning('id')
        .executeTakeFirstOrThrow();
      const embedding = '[1,' + Array.from({ length: 511 }, () => 0).join(',') + ']';
      await db
        .insertInto('smart_search')
        .values([
          { assetId: anchor, embedding },
          { assetId: related, embedding },
        ])
        .execute();
      const provider: VisionProvider = {
        id: 'fixture',
        model: 'fixture',
        /** @param request 唯一可成功准备的同场景候选。@returns 含成员证据的已确认关系。 */
        review<T>({ schema, context }: VisionRequest<T>): Promise<VisionReply<T>> {
          expect(context).toMatchObject({ proposedKind: 'same_scene' });
          return Promise.resolve({
            result: schema.parse({
              confidence: 0.9,
              accepted: true,
              reason: 'Related scene',
              members: [0, 1].map((imageIndex) => ({
                imageIndex,
                rank: imageIndex + 1,
                recommendation: 'review',
                selectionReason: 'Visible comparison',
                comparison: ['Foreground'],
              })),
            }),
            inputTokens: null,
            outputTokens: null,
          });
        },
        /** 模型替身不持有连接。 */
        close() {},
      };
      const sampler = new MediaSampler(catalog, new MediaRepository(LoggingRepository.create()));
      const pilot = new Map<'photo', string[]>([['photo', [anchor, missing, related]]]);
      await new MediaAiGrouping(catalog, sampler, provider, {
        ownerId,
        directory,
        pilot,
        includeHidden: false,
        signal: new AbortController().signal,
      }).run();
      expect(await auditPilot(catalog, ownerId, pilot)).toMatchObject({
        groups: { byKind: [{ kind: 'same_scene', reviewed: 1, accepted: 1 }] },
      });
      const temporalGroup = await db
        .selectFrom('fork_asset_ai_group')
        .select('basis')
        .where('ownerId', '=', ownerId)
        .where('kind', '=', 'same_scene')
        .executeTakeFirstOrThrow();
      expect(temporalGroup.basis.sources).toEqual(['clip_and_capture_context', 'capture_within_60s']);
      expect(await catalog.status(ownerId, taskName('group'), [anchor])).toEqual([
        { status: 'skipped', reason: 'media_unavailable', count: 1 },
      ]);
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  });

  /** 白名单内的两张照片可用 GPS 补足时间证据，且不会把原坐标写入分组依据。 */
  it('finds a pilot neighbour crowded out by closer non-pilot assets', async () => {
    const { ownerId, id, second } = await fixtures();
    const directory = await mkdtemp(path.join(tmpdir(), 'media-ai-pilot-neighbour-'));
    try {
      const filename = path.join(directory, 'fixture.png');
      await sharp({ create: { width: 40, height: 30, channels: 3, background: 'blue' } })
        .png()
        .toFile(filename);
      const now = new Date();
      await db.updateTable('asset').set({ originalPath: filename, fileCreatedAt: now }).where('id', '=', id).execute();
      await db
        .updateTable('asset')
        .set({ originalPath: filename, fileCreatedAt: new Date(now.getTime() - 120_000) })
        .where('id', '=', second)
        .execute();
      await db
        .insertInto('asset_exif')
        .values([
          { assetId: id, latitude: 7, longitude: 8 },
          { assetId: second, latitude: 7.0001, longitude: 8.0001 },
        ])
        .execute();
      const closer = await db
        .insertInto('asset')
        .values(
          Array.from({ length: 24 }, () => ({
            ownerId,
            type: AssetType.Image,
            originalPath: filename,
            originalFileName: 'fixture.png',
            checksum: randomBytes(20),
            checksumAlgorithm: ChecksumAlgorithm.sha1File,
            visibility: AssetVisibility.Timeline,
            fileCreatedAt: now,
            fileModifiedAt: now,
            localDateTime: now,
          })),
        )
        .returning('id')
        .execute();
      const anchor = [id, second].toSorted()[0];
      const vector = '[1,0,' + Array.from({ length: 510 }, () => 0).join(',') + ']';
      const related = '[1,0.2,' + Array.from({ length: 510 }, () => 0).join(',') + ']';
      await db
        .insertInto('smart_search')
        .values(
          [{ id }, { id: second }, ...closer].map(({ id: assetId }) => ({
            assetId,
            embedding: assetId === (anchor === id ? second : id) ? related : vector,
          })),
        )
        .execute();
      let reviews = 0;
      const provider: VisionProvider = {
        id: 'fixture',
        model: 'fixture',
        /** @param request 试运行组的两份视觉输入。@returns 接受关系并给出各自证据。 */
        review<T>(request: VisionRequest<T>): Promise<VisionReply<T>> {
          reviews++;
          expect(request.images).toHaveLength(2);
          return Promise.resolve({
            result: request.schema.parse({
              confidence: 0.9,
              accepted: true,
              reason: 'Related scene',
              members: [0, 1].map((imageIndex) => ({
                imageIndex,
                rank: imageIndex + 1,
                recommendation: 'review',
                selectionReason: 'Visible comparison',
                comparison: ['Foreground'],
              })),
            }),
            inputTokens: null,
            outputTokens: null,
          });
        },
        /** 模型替身没有连接。 */
        close() {},
      };
      const pilot = new Map<'photo', string[]>([['photo', [id, second]]]);
      await new MediaAiGrouping(
        catalog,
        new MediaSampler(catalog, new MediaRepository(LoggingRepository.create())),
        provider,
        {
          ownerId,
          directory,
          signal: new AbortController().signal,
          includeHidden: false,
          pilot,
        },
      ).run();
      expect(reviews).toBe(1);
      const audit = await auditPilot(catalog, ownerId, pilot);
      expect(audit.groups.byKind).toEqual([{ kind: 'same_scene', reviewed: 1, accepted: 1 }]);
      const geographicalGroup = await db
        .selectFrom('fork_asset_ai_group')
        .select('basis')
        .where('ownerId', '=', ownerId)
        .where('kind', '=', 'same_scene')
        .executeTakeFirstOrThrow();
      expect(geographicalGroup.basis.sources).toEqual(['clip_and_capture_context', 'capture_within_10m', 'nearby_gps']);
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  });

  /** 补核必须读取匹配字节，扩展已有组且保留人工决定；再次目录扫描不能把旧成员移出。 */
  it('verifies legacy originals and keeps their group membership across a normal rescan', async () => {
    const {
      ownerId,
      ids: [first, second, missing, mismatch, badCatalog],
    } = await fixtures(false, 5);
    const { id: otherOwnerPhoto } = await fixtures();
    const directory = await mkdtemp(path.join(tmpdir(), 'media-ai-legacy-'));
    try {
      const matching = 'Identical synthetic original';
      const other = 'Source no longer matches the catalog checksum';
      const checksum = createHash('sha1').update(matching).digest();
      const stale = createHash('sha1').update(other).digest();
      for (const [id, content, catalogChecksum] of [
        [first, matching, checksum],
        [second, matching, checksum],
        [missing, matching, null],
        [mismatch, other, null],
        [badCatalog, 'Different bytes', stale],
        [otherOwnerPhoto, matching, checksum],
      ] as const) {
        const originalPath = path.join(directory, id);
        await writeFile(originalPath, content);
        await db
          .updateTable('asset')
          .set({
            originalPath,
            contentChecksum: catalogChecksum,
            checksumAlgorithm: catalogChecksum ? ChecksumAlgorithm.sha1File : ChecksumAlgorithm.sha1Path,
          })
          .where('id', '=', id)
          .execute();
      }
      const signal = new AbortController().signal;
      const reviewCalled = vi.fn().mockRejectedValue(new Error('Unexpected model call'));
      const provider: VisionProvider = { id: 'fixture', model: 'none', review: reviewCalled, close: vi.fn() };
      const grouping = new MediaAiGrouping(
        catalog,
        new MediaSampler(catalog, new MediaRepository(LoggingRepository.create())),
        provider,
        { ownerId, directory, includeHidden: false, signal },
      );
      await db.connection().execute((connection) => grouping.exactDuplicates(connection));
      const existing = await db
        .selectFrom('fork_asset_ai_group')
        .select('id')
        .where('ownerId', '=', ownerId)
        .executeTakeFirstOrThrow();
      const reviewedAt = new Date();
      await db
        .updateTable('fork_asset_ai_group_member')
        .set({ userDecision: 'keep', reviewedAt })
        .where('groupId', '=', existing.id)
        .where('assetId', '=', first)
        .execute();
      expect(await recheckLegacyExact(catalog, ownerId, signal)).toEqual({
        scanned: 2,
        unreadable: 0,
        deferred: 1,
        verified: 1,
        published: 1,
        reused: 0,
      });
      const saved = await db.selectFrom('fork_asset_ai_group').selectAll().where('ownerId', '=', ownerId).execute();
      expect(saved).toHaveLength(1);
      expect(saved[0]).toMatchObject({ id: existing.id, accepted: true, basis: { memberCount: 3 } });
      expect(await recheckLegacyExact(catalog, ownerId, signal)).toMatchObject({ published: 0, reused: 1 });
      await db.deleteFrom('fork_asset_ai_scan').where('ownerId', '=', ownerId).execute();
      await db.connection().execute((connection) => grouping.exactDuplicates(connection));
      expect(await db.selectFrom('fork_asset_ai_group').selectAll().where('ownerId', '=', ownerId).execute()).toEqual(
        saved,
      );
      const members = await db
        .selectFrom('fork_asset_ai_group_member')
        .select(['assetId', 'userDecision', 'reviewedAt'])
        .where('groupId', '=', existing.id)
        .where('active', '=', true)
        .execute();
      expect(members.map(({ assetId }) => assetId).sort()).toEqual([first, second, missing].sort());
      expect(members.find(({ assetId }) => assetId === first)).toMatchObject({ userDecision: 'keep', reviewedAt });
      expect(reviewCalled).not.toHaveBeenCalled();
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  });

  /** 优先阶段无需原片或提供方连接，按虚拟相片的手机原文件匹配旧式 SHA-1 资产。 */
  it('matches a virtual photo with its logical original and excludes its physical backing asset', async () => {
    const { ownerId, id: sourceId, second: virtualId } = await fixtures(true);
    const mobileChecksum = randomBytes(20);
    await db
      .updateTable('asset')
      .set({ backupSourceId: sourceId, backupChecksum: mobileChecksum, backupMetadata: Buffer.from('fixture') })
      .where('id', '=', virtualId)
      .execute();
    const now = new Date();
    const { id: originalId } = await db
      .insertInto('asset')
      .values({
        ownerId,
        originalPath: '/mobile-fixture.jpg',
        originalFileName: 'mobile-fixture.jpg',
        checksum: mobileChecksum,
        checksumAlgorithm: ChecksumAlgorithm.sha1File,
        fileCreatedAt: now,
        fileModifiedAt: now,
        localDateTime: now,
        type: AssetType.Image,
        visibility: AssetVisibility.Timeline,
      })
      .returning('id')
      .executeTakeFirstOrThrow();
    const provider: VisionProvider = {
      id: 'fixture',
      model: 'fixture',
      /** 精确重复按文件证据判定。 */
      review() {
        throw new Error('Unexpected model call');
      },
      /** 测试没有模型连接。 */
      close() {},
    };
    const scope = { ownerId, directory: '/unused', includeHidden: false, signal: new AbortController().signal };
    const sampler = new MediaSampler(catalog, new MediaRepository(LoggingRepository.create()));
    const quotaWaitMs = vi.fn().mockRejectedValue(new Error('Unexpected quota lookup'));
    const grouping = new MediaAiGrouping(catalog, sampler, { ...provider, quotaWaitMs }, scope);
    await db.connection().execute((connection) => grouping.exactDuplicates(connection));
    expect(quotaWaitMs).not.toHaveBeenCalled();
    expect(await catalog.groupProgress(ownerId)).toMatchObject({ scanned: null, states: [] });
    const members = await db
      .selectFrom('fork_asset_ai_group_member as member')
      .innerJoin('fork_asset_ai_group as group', 'group.id', 'member.groupId')
      .select('member.assetId')
      .where('group.ownerId', '=', ownerId)
      .where('group.kind', '=', 'exact_duplicate')
      .execute();
    expect(members.map(({ assetId }) => assetId).toSorted()).toEqual([virtualId, originalId].toSorted());

    // 新实例读取独立游标，继续正常分组时复用同一份记录。
    const saved = await db.selectFrom('fork_asset_ai_group').selectAll().where('ownerId', '=', ownerId).execute();
    const restarted = new MediaAiGrouping(catalog, sampler, provider, scope);
    await db.connection().execute((connection) => restarted.exactDuplicates(connection));
    await restarted.run();
    expect(await db.selectFrom('fork_asset_ai_group').selectAll().where('ownerId', '=', ownerId).execute()).toEqual(
      saved,
    );
  });

  /** 补样使用同一结果，先处理后置照片。重启和常规扫描不会重复调用，也不纳入范围外资产。 */
  it('previews a priority photo without moving the scan checkpoint or reviewing it twice', async () => {
    const { ownerId, id, second } = await fixtures();
    const [ordinary, priority] = [id, second].toSorted();
    const { id: outside, second: hidden } = await fixtures();
    await db
      .updateTable('asset')
      .set({ ownerId, visibility: AssetVisibility.Hidden })
      .where('id', '=', hidden)
      .execute();
    const directory = await mkdtemp(path.join(tmpdir(), 'media-ai-priority-'));
    try {
      const filename = path.join(directory, 'fixture.jpg');
      await sharp({ create: { width: 64, height: 48, channels: 3, background: 'blue' } })
        .jpeg()
        .toFile(filename);
      await db.updateTable('asset').set({ originalPath: filename }).where('id', 'in', [ordinary, priority]).execute();
      let calls = 0;
      const provider: VisionProvider = {
        id: 'fixture',
        model: 'fixture',
        /** @param request 独立照片评审请求。@returns 合法结果，不请求外部服务。 */
        review<T>(request: VisionRequest<T>): Promise<VisionReply<T>> {
          calls++;
          return Promise.resolve({ result: request.schema.parse(review), inputTokens: 20, outputTokens: 10 });
        },
        /** 模型替身不占用连接。 */
        close() {},
      };
      const sampler = new MediaSampler(catalog, new MediaRepository(LoggingRepository.create()));
      const scope = {
        ownerId,
        directory,
        includeHidden: false,
        signal: new AbortController().signal,
        priorityPhotos: [outside, priority, hidden],
      };
      const before = new MediaAiRunner(catalog, sampler, [provider], scope);
      const initial = before.batches('photo', 1);
      expect(await initial.next()).toMatchObject({ done: false });
      await initial.return();
      expect(calls).toBe(1);
      expect(await catalog.previous(priority, 'photo')).toBeDefined();
      expect(await catalog.previous(ordinary, 'photo')).toBeUndefined();
      expect(await catalog.previous(outside, 'photo')).toBeUndefined();
      expect(await catalog.previous(hidden, 'photo')).toBeUndefined();
      expect(await before.report('photo')).toMatchObject({ results: 1, pending: 1, scanned: null });

      // 模拟进程重启后仍保留清单：先复用已提交的补样，随后按原资产顺序推进游标。
      const after = new MediaAiRunner(new MediaAiRepository(db), sampler, [provider], scope);
      const resumed = after.batches('photo', 1);
      try {
        expect(await resumed.next()).toMatchObject({ done: false });
        expect(calls).toBe(1);
        expect(await after.report('photo')).toMatchObject({ scanned: null });
        expect(await resumed.next()).toMatchObject({ done: false });
        expect(await after.report('photo')).toMatchObject({ results: 2, pending: 0, scanned: 1 });
        expect(await resumed.next()).toMatchObject({ done: false });
        expect(await after.report('photo')).toMatchObject({ results: 2, pending: 0, scanned: 2 });
        expect(calls).toBe(2);
      } finally {
        await resumed.return();
      }
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  });

  /** 同批并发、换进程续跑及所有者隔离均通过实际采样和持久化验证。 */
  it('reuses identical full-run inputs once per owner across concurrent workers and a fresh runner', async () => {
    const { ownerId, id, second } = await fixtures(true);
    const { ownerId: otherOwner, id: otherId, second: otherSecond } = await fixtures();
    const directory = await mkdtemp(path.join(tmpdir(), 'media-ai-input-'));
    try {
      const filename = path.join(directory, 'fixture.jpg');
      await sharp({ create: { width: 64, height: 48, channels: 3, background: 'blue' } })
        .jpeg()
        .toFile(filename);
      const { contentChecksum } = await db
        .selectFrom('asset')
        .select('contentChecksum')
        .where('id', '=', id)
        .executeTakeFirstOrThrow();
      await db
        .updateTable('asset')
        .set({ originalPath: filename, contentChecksum })
        .where('id', 'in', [id, second, otherId])
        .execute();
      let calls = 0;
      const provider: VisionProvider = {
        id: 'fixture',
        model: 'fixture',
        /** @param request 包含全量照片评审契约。@returns 可校验的合成评审和计量。 */
        review<T>(request: VisionRequest<T>): Promise<VisionReply<T>> {
          calls++;
          return Promise.resolve({ result: request.schema.parse(review), inputTokens: 20, outputTokens: 10 });
        },
        /** 测试没有模型连接。 */
        close() {},
      };
      const scope = { ownerId, directory, includeHidden: false, signal: new AbortController().signal };
      const sampler = new MediaSampler(catalog, new MediaRepository(LoggingRepository.create()));
      const first = new MediaAiRunner(catalog, sampler, [provider, provider], scope).batches('photo', 10);
      expect(await first.next()).toMatchObject({ done: false });
      await first.return();
      expect(calls).toBe(1);
      const checkpoint = await db
        .selectFrom('fork_asset_ai_scan')
        .selectAll()
        .where('ownerId', '=', ownerId)
        .where('taskName', '=', task)
        .executeTakeFirstOrThrow();
      expect(checkpoint.afterId).toBe([id, second].toSorted().at(-1));
      expect(await catalog.scanPosition(otherOwner, task, checkpoint.revision)).toBe(
        '00000000-0000-0000-0000-000000000000',
      );
      expect(await catalog.scanPosition(ownerId, task, 'changed settings')).toBe(
        '00000000-0000-0000-0000-000000000000',
      );

      const now = new Date();
      const { id: third } = await db
        .insertInto('asset')
        .values({
          id: 'fffffff0-0000-4000-a000-000000000001',
          ownerId,
          type: AssetType.Image,
          originalPath: filename,
          originalFileName: 'fixture.jpg',
          checksum: randomBytes(20),
          checksumAlgorithm: ChecksumAlgorithm.sha1File,
          contentChecksum,
          visibility: AssetVisibility.Timeline,
          fileCreatedAt: now,
          fileModifiedAt: now,
          localDateTime: now,
        })
        .returning('id')
        .executeTakeFirstOrThrow();
      // 有新候选进入目录时，扫描进度仍以已保存的页边界为准。试运行不读取该边界。
      const reporting = new MediaAiRunner(catalog, sampler, [provider], scope);
      expect(await reporting.report('photo')).toMatchObject({ total: 3, pending: 1, scanned: 2 });
      expect(await reporting.report('video')).toMatchObject({ scanned: null });
      const pilotReporting = new MediaAiRunner(catalog, sampler, [provider], {
        ...scope,
        pilot: new Map([['photo', [third]]]),
      });
      expect(await pilotReporting.report('photo')).toMatchObject({ total: 1, pending: 1, scanned: null });
      const resumed = new MediaAiRunner(catalog, sampler, [provider], scope).batches('photo', 10);
      expect(await resumed.next()).toMatchObject({ done: false });
      expect(await catalog.scanPosition(ownerId, task, checkpoint.revision)).toBe(third);
      await resumed.return();
      expect(await catalog.status(ownerId, task)).toMatchObject([
        { status: 'completed', reason: '', count: 1 },
        { status: 'completed', reason: 'shared_input', count: 2 },
      ]);
      const results = await db
        .selectFrom('fork_asset_ai_analysis')
        .select(['inputFingerprint', 'inputTokens'])
        .where('assetId', 'in', [id, second, third])
        .execute();
      expect(results).toHaveLength(3);
      expect(new Set(results.map(({ inputFingerprint }) => inputFingerprint)).size).toBe(1);
      expect(results.filter(({ inputTokens }) => inputTokens === 20)).toHaveLength(1);
      expect(calls).toBe(1);

      const independent = new MediaAiRunner(catalog, sampler, [provider], {
        ...scope,
        ownerId: otherOwner,
      }).batches('photo', 10);
      expect(await independent.next()).toMatchObject({ done: false });
      await independent.return();
      expect(calls).toBe(2);
      expect(await catalog.previous(otherId, 'photo')).toMatchObject({ inputFingerprint: results[0].inputFingerprint });
      await catalog.finishScan(ownerId);
      expect(await catalog.scanPosition(ownerId, task, checkpoint.revision)).toBe(
        '00000000-0000-0000-0000-000000000000',
      );
      // 检查点覆盖已扫描的两个候选，包括缺少实际文件的候选。
      expect(await catalog.scanPosition(otherOwner, task, checkpoint.revision)).toBe(
        [otherId, otherSecond].toSorted().at(-1),
      );

      // 范围变化后已经保存的评审仍可追溯，全量进度只统计当前候选。
      await db.updateTable('asset').set({ isOffline: true }).where('id', '=', third).execute();
      expect(await reporting.report('photo')).toMatchObject({
        total: 2,
        results: 2,
        pending: 0,
        scanned: null,
        states: [
          { status: 'completed', count: 1 },
          { status: 'completed', count: 1 },
        ],
      });
      expect(await catalog.previous(third, 'photo')).toBeDefined();
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  });

  /** 额度关闭时只发布实际指纹命中的候选，未命中的任务留待恢复且不消耗重试。 */
  it('publishes cached results with quota closed and resumes unmatched tasks without spending attempts', async () => {
    const { ownerId, ids } = await fixtures(true, 4);
    const [donor, match, differentPixels, unrelated] = ids.toSorted();
    const directory = await mkdtemp(path.join(tmpdir(), 'media-ai-cache-only-'));
    try {
      const blue = path.join(directory, 'blue.jpg');
      const red = path.join(directory, 'red.jpg');
      await sharp({ create: { width: 64, height: 48, channels: 3, background: 'blue' } })
        .jpeg()
        .toFile(blue);
      await sharp({ create: { width: 64, height: 48, channels: 3, background: 'red' } })
        .jpeg()
        .toFile(red);
      await db.updateTable('asset').set({ originalPath: blue }).where('id', 'in', [donor, match]).execute();
      await db.updateTable('asset').set({ originalPath: red }).where('id', '=', differentPixels).execute();
      await db
        .updateTable('asset')
        .set({ originalPath: red, contentChecksum: randomBytes(20) })
        .where('id', '=', unrelated)
        .execute();
      const calls = vi.fn();
      const provider: VisionProvider = {
        id: 'fixture',
        model: 'fixture',
        /** @param request 合成场景的输出契约。@returns 模拟正常模型的结果。 */
        review<T>(request: VisionRequest<T>): Promise<VisionReply<T>> {
          calls();
          return Promise.resolve({ result: request.schema.parse(review), inputTokens: 2, outputTokens: 1 });
        },
        /** 测试替身无需关闭连接。 */
        close() {},
      };
      const scope = { ownerId, directory, includeHidden: false, signal: new AbortController().signal };
      const backing = new MediaAiRepository(db);
      const sampler = new MediaSampler(backing, new MediaRepository(LoggingRepository.create()));
      const initial = new MediaAiRunner(backing, sampler, [provider], { ...scope, priorityPhotos: [donor] }).batches(
        'photo',
        8,
      );
      expect(await initial.next()).toMatchObject({ done: false });
      await initial.return();
      expect(calls).toHaveBeenCalledTimes(1);

      // 用独立的准入信号终止实际等待，避免测试伪造 PostgreSQL 时间。
      const handoff = new AbortController();
      const fail = backing.fail.bind(backing);
      /** @param args 原租约和错误码。@returns 正常归还后通知测试本页已做过缓存探测。 */
      vi.spyOn(backing, 'fail').mockImplementation(async (...args) => {
        const delay = await fail(...args);
        if (args[0].assetId === differentPixels) handoff.abort();
        return delay;
      });
      const quotaWaitMs = vi.fn().mockResolvedValue(300_000);
      const closed = new MediaAiRunner(backing, sampler, [{ ...provider, quotaWaitMs }], {
        ...scope,
        admissionSignal: AbortSignal.any([handoff.signal, AbortSignal.timeout(3000)]),
      }).batches('photo', 8);
      expect(await closed.next()).toMatchObject({ done: false });
      await closed.return();
      expect(handoff.signal.aborted).toBe(true);
      expect(quotaWaitMs).toHaveBeenCalledTimes(1);
      expect(calls).toHaveBeenCalledTimes(1);
      const savedDonor = await backing.previous(donor, 'photo');
      expect(await backing.previous(match, 'photo')).toMatchObject({ inputFingerprint: savedDonor!.inputFingerprint });
      expect(await backing.previous(differentPixels, 'photo')).toBeUndefined();
      expect(await backing.previous(unrelated, 'photo')).toBeUndefined();
      const taskRows = await db
        .selectFrom('fork_asset_task_status')
        .select(['assetId', 'status', 'attempts'])
        .where('taskName', '=', task)
        .where('assetId', 'in', [match, differentPixels, unrelated])
        .orderBy('assetId')
        .execute();
      expect(taskRows).toEqual([
        { assetId: match, status: 'completed', attempts: 1 },
        { assetId: differentPixels, status: 'queued', attempts: 0 },
        { assetId: unrelated, status: 'queued', attempts: 0 },
      ]);

      const restored = new MediaAiRunner(backing, sampler, [provider], scope).batches('photo', 8);
      expect(await restored.next()).toMatchObject({ done: false });
      await restored.return();
      expect(calls).toHaveBeenCalledTimes(3);
      expect(await backing.status(ownerId, task)).toEqual([
        { status: 'completed', reason: '', count: 3 },
        { status: 'completed', reason: 'shared_input', count: 1 },
      ]);
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  });

  /** 第一次模型限流时，另一通道已经开始的采样不能在结束后发起新的请求。 */
  it('returns an uncached task decoded during a peer rate limit without starting a new model request', async () => {
    const { ownerId, ids } = await fixtures();
    const [first, second] = ids.toSorted();
    const directory = await mkdtemp(path.join(tmpdir(), 'media-ai-cache-guard-'));
    try {
      const filename = path.join(directory, 'fixture.jpg');
      await sharp({ create: { width: 64, height: 48, channels: 3, background: 'blue' } })
        .jpeg()
        .toFile(filename);
      await db.updateTable('asset').set({ originalPath: filename }).where('id', 'in', ids).execute();
      const backing = new MediaAiRepository(db);
      const sampler = new MediaSampler(backing, new MediaRepository(LoggingRepository.create()));
      const sampling = Promise.withResolvers<void>();
      const limited = Promise.withResolvers<void>();
      const handoff = new AbortController();
      const photo = sampler.photo.bind(sampler);
      /** @param args 资产和采样目录。@returns 第二张照片让第一条请求进入退避后再结束采样。 */
      vi.spyOn(sampler, 'photo').mockImplementation(async (...args) => {
        if (args[0].id === second) {
          sampling.resolve();
          await limited.promise;
        }
        return photo(...args);
      });
      const fail = backing.fail.bind(backing);
      /** @param args 原租约和错误码。@returns 原分类处理的等待时间。 */
      vi.spyOn(backing, 'fail').mockImplementation(async (...args) => {
        const delay = await fail(...args);
        if (args[1] === 'rate_limited') limited.resolve();
        if (args[0].assetId === second) handoff.abort();
        return delay;
      });
      const calls: string[] = [];
      const provider: VisionProvider = {
        id: 'fixture',
        model: 'fixture',
        /** @param request 当前请求及任务身份。@returns 第一条制造限流，其余调用用记录识别。 */
        async review<T>(request: VisionRequest<T>) {
          const id = request.attempt!.assetId;
          calls.push(id);
          if (id === first) {
            await sampling.promise;
            throw new AnalysisError('rate_limited');
          }
          handoff.abort();
          return { result: request.schema.parse(review), inputTokens: 2, outputTokens: 1 };
        },
        /** 模型替身无需关闭连接。 */
        close() {},
      };
      const runner = new MediaAiRunner(backing, sampler, [provider, provider], {
        ownerId,
        directory,
        includeHidden: false,
        signal: new AbortController().signal,
        admissionSignal: AbortSignal.any([handoff.signal, AbortSignal.timeout(3000)]),
      }).batches('photo', 8);
      expect(await runner.next()).toMatchObject({ done: false });
      await runner.return();
      expect(handoff.signal.aborted).toBe(true);
      expect(calls).toEqual([first]);
      const tasks = await db
        .selectFrom('fork_asset_task_status')
        .select(['assetId', 'status', 'attempts'])
        .where('taskName', '=', task)
        .where('assetId', 'in', ids)
        .orderBy('assetId')
        .execute();
      expect(tasks).toEqual([
        { assetId: first, status: 'queued', attempts: 1 },
        { assetId: second, status: 'queued', attempts: 0 },
      ]);
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  });

  /** 同一原片校验和仅用于找候选。实际预览画面不同则须分别评审，完全相同的输入仍可复用。 */
  it('reuses only the same sampled pixels among assets with one source checksum', async () => {
    const { ownerId, ids } = await fixtures(true, 3);
    const [first, different, copy] = ids.toSorted();
    const directory = await mkdtemp(path.join(tmpdir(), 'media-ai-preview-identity-'));
    const stop = new AbortController();
    try {
      const blue = path.join(directory, 'blue.jpg');
      const green = path.join(directory, 'green.jpg');
      await sharp({ create: { width: 48, height: 32, channels: 3, background: 'blue' } })
        .jpeg()
        .toFile(blue);
      await sharp({ create: { width: 48, height: 32, channels: 3, background: 'green' } })
        .jpeg()
        .toFile(green);
      await db
        .updateTable('asset')
        .set({ originalPath: path.join(directory, 'missing-original.jpg') })
        .where('id', 'in', ids)
        .execute();
      await db
        .insertInto('asset_file')
        .values([
          { assetId: first, type: AssetFileType.Preview, path: blue },
          { assetId: different, type: AssetFileType.Preview, path: green },
          { assetId: copy, type: AssetFileType.Preview, path: blue },
        ])
        .execute();
      let calls = 0;
      const provider: VisionProvider = {
        id: 'fixture',
        model: 'fixture',
        /** @param request 实际送出的图片及契约。@returns 为每次调用提供可区分的合成结果。 */
        review<T>(request: VisionRequest<T>): Promise<VisionReply<T>> {
          return Promise.resolve({
            result: request.schema.parse({ ...review, summary: `Distinct review ${++calls}` }),
            inputTokens: 20,
            outputTokens: 10,
          });
        },
        /** 此替身没有外部连接。 */
        close() {},
      };
      const runner = new MediaAiRunner(
        catalog,
        new MediaSampler(catalog, new MediaRepository(LoggingRepository.create())),
        [provider],
        { ownerId, directory, includeHidden: false, signal: stop.signal },
      );
      const batches = runner.batches('photo', 3);
      try {
        expect(await batches.next()).toMatchObject({ done: false });
      } finally {
        await batches.return();
      }
      expect(calls).toBe(2);
      const [blueReview, greenReview, reused] = await db
        .selectFrom('fork_asset_ai_analysis')
        .select(['sourceChecksum', 'inputFingerprint', 'inputManifest', 'summary', 'inputTokens'])
        .where('assetId', 'in', ids)
        .orderBy('assetId')
        .execute();
      expect(blueReview.sourceChecksum).toBe(greenReview.sourceChecksum);
      expect(blueReview.inputManifest.frames[0]).toMatchObject({ source: 'preview', width: 48, height: 32 });
      expect(greenReview.inputManifest.frames[0]).toMatchObject({ source: 'preview', width: 48, height: 32 });
      expect(blueReview.inputFingerprint).not.toBe(greenReview.inputFingerprint);
      expect(blueReview.summary).not.toBe(greenReview.summary);
      expect(reused).toMatchObject({
        inputFingerprint: blueReview.inputFingerprint,
        summary: blueReview.summary,
        inputTokens: null,
      });
      expect(await catalog.status(ownerId, task, [copy])).toEqual([
        { status: 'completed', reason: 'shared_input', count: 1 },
      ]);
    } finally {
      stop.abort();
      await rm(directory, { recursive: true, force: true });
    }
  });

  /** 自动切换记录必须独立于手动游标，并能跨实例恢复和随全量完成清除。 */
  it('persists pilot approval for only the matching owner and configuration', async () => {
    const { ownerId, id } = await fixtures();
    const { ownerId: otherOwner } = await fixtures();
    await catalog.saveScanPosition(ownerId, task, 'full', id);
    expect(await catalog.hasPilotApproval(ownerId, 'full')).toBe(false);

    await catalog.savePilotApproval(ownerId, 'sample-a');
    const restarted = new MediaAiRepository(db);
    expect(await restarted.hasPilotApproval(ownerId, 'sample-a')).toBe(true);
    expect(await restarted.hasPilotApproval(ownerId, 'sample-b')).toBe(false);
    expect(await restarted.hasPilotApproval(otherOwner, 'sample-a')).toBe(false);
    expect(await restarted.scanPosition(ownerId, task, 'full')).toBe(id);

    await restarted.finishScan(ownerId);
    expect(await restarted.hasPilotApproval(ownerId, 'sample-a')).toBe(false);
  });

  /** 用真实租约验证交接时单件和组内评审都能提交在途结果，并保留后续任务供重启领取。 */
  it.each(['photo', 'group'] as const)('drains active %s work without taking a new claim', async (profile) => {
    const { ownerId, ids } = await fixtures(false, 4);
    const [first, second, third, fourth] = ids.toSorted();
    const directory = await mkdtemp(path.join(tmpdir(), 'media-ai-handoff-'));
    const stop = new AbortController();
    const handoff = new AbortController();
    const { promise: started, resolve: markStarted } = Promise.withResolvers<boolean>();
    const { promise: finished, resolve: finishReview } = Promise.withResolvers<void>();
    const name = taskName(profile);
    try {
      const filename = path.join(directory, 'fixture.jpg');
      await sharp({ create: { width: 32, height: 24, channels: 3, background: 'blue' } })
        .jpeg()
        .toFile(filename);
      await db
        .updateTable('asset')
        .set({ originalPath: filename, duplicateId: randomUUID() })
        .where('id', 'in', [first, second])
        .execute();
      await db
        .updateTable('asset')
        .set({ originalPath: filename, duplicateId: randomUUID() })
        .where('id', 'in', [third, fourth])
        .execute();
      let calls = 0;
      const provider: VisionProvider = {
        id: 'fixture',
        model: 'fixture',
        /** @param request 当前模型输入和契约。@returns 第一份结果等交接信号后才提交。 */
        async review<T>(request: VisionRequest<T>): Promise<VisionReply<T>> {
          if (++calls === 1) {
            markStarted(true);
            await finished;
            expect(request.signal.aborted).toBe(false);
          }
          const result =
            profile === 'photo'
              ? review
              : {
                  confidence: 0.9,
                  accepted: true,
                  reason: 'Related images',
                  members: [0, 1].map((imageIndex) => ({
                    imageIndex,
                    rank: imageIndex + 1,
                    recommendation: 'review',
                    selectionReason: 'Group comparison',
                    comparison: ['Shape'],
                  })),
                };
          return { result: request.schema.parse(result), inputTokens: null, outputTokens: null };
        },
        /** 模型替身不连接外部。 */
        close() {},
      };
      const scope = { ownerId, directory, includeHidden: false, signal: stop.signal };
      const draining = { ...scope, admissionSignal: AbortSignal.any([stop.signal, handoff.signal]) };
      const sampler = new MediaSampler(catalog, new MediaRepository(LoggingRepository.create()));
      /** @param options 本轮允许领取的范围和交接信号。@returns 完成当前批次或读取到交接信号。 */
      const processBatches = async (options: typeof draining) => {
        if (profile === 'group') {
          await new MediaAiGrouping(catalog, sampler, provider, options).run();
        } else {
          const runner = new MediaAiRunner(catalog, sampler, [provider], options);
          for await (const _batch of runner.batches(profile, 4)) {
            // 逐页读取，和实际执行进程一样驱动生成器。
          }
        }
      };
      const active = processBatches(draining);
      try {
        expect(await Promise.race([started, sleep(2000, false), active.then(() => false)])).toBe(true);
        handoff.abort();
      } finally {
        finishReview();
        await active;
      }
      expect(calls).toBe(1);
      expect(await catalog.status(ownerId, name)).toEqual([
        { status: 'completed', reason: '', count: 1 },
        { status: 'queued', reason: '', count: 3 },
      ]);
      await processBatches({ ...scope, admissionSignal: stop.signal });
      expect(calls).toBe(profile === 'photo' ? 4 : 2);
      expect(await catalog.status(ownerId, name)).toEqual([{ status: 'completed', reason: '', count: 4 }]);
    } finally {
      stop.abort();
      await rm(directory, { recursive: true, force: true });
    }
  });

  /** 有两条通道时，第三份素材在第一份慢请求尚未结束前即可进模型。 */
  it('refills a free inference lane without waiting for the slowest active claim', async () => {
    const { ownerId, id, second } = await fixtures();
    const directory = await mkdtemp(path.join(tmpdir(), 'media-ai-lane-'));
    const controller = new AbortController();
    const { promise: firstMayFinish, resolve: releaseFirst } = Promise.withResolvers<void>();
    const { promise: thirdStarted, resolve: markThirdStarted } = Promise.withResolvers<boolean>();
    try {
      const filename = path.join(directory, 'fixture.jpg');
      await sharp({ create: { width: 32, height: 24, channels: 3, background: 'green' } })
        .jpeg()
        .toFile(filename);
      await db.updateTable('asset').set({ originalPath: filename }).where('id', 'in', [id, second]).execute();
      const now = new Date();
      const { id: third } = await db
        .insertInto('asset')
        .values({
          ownerId,
          type: AssetType.Image,
          originalPath: filename,
          originalFileName: 'fixture.jpg',
          checksum: randomBytes(20),
          checksumAlgorithm: ChecksumAlgorithm.sha1File,
          visibility: AssetVisibility.Timeline,
          fileCreatedAt: now,
          fileModifiedAt: now,
          localDateTime: now,
        })
        .returning('id')
        .executeTakeFirstOrThrow();
      let calls = 0;
      const provider: VisionProvider = {
        id: 'fixture',
        model: 'fixture',
        /** @param request 本轮模型契约。@returns 第一轮等待显式放行，其他轮立即返回有效评审。 */
        async review<T>(request: VisionRequest<T>): Promise<VisionReply<T>> {
          const call = ++calls;
          if (call === 1) await firstMayFinish;
          else if (call === 3) markThirdStarted(true);
          return { result: request.schema.parse(review), inputTokens: null, outputTokens: null };
        },
        /** 模型替身没有外部连接。 */
        close() {},
      };
      const runner = new MediaAiRunner(
        catalog,
        new MediaSampler(catalog, new MediaRepository(LoggingRepository.create())),
        [provider, provider],
        {
          ownerId,
          directory,
          includeHidden: false,
          signal: controller.signal,
          pilot: new Map([['photo', [id, second, third]]]),
        },
      );
      const batches = runner.batches('photo', 3);
      const batch = batches.next();
      try {
        expect(await Promise.race([thirdStarted, sleep(2500, false, { signal: controller.signal })])).toBe(true);
      } finally {
        releaseFirst();
        await batch;
        await batches.return();
      }
      expect(await catalog.status(ownerId, task)).toMatchObject([{ status: 'completed', count: 3 }]);
    } finally {
      controller.abort();
      await rm(directory, { recursive: true, force: true });
    }
  });

  /** 两个原生相似组可以分别占用通道，退出后两组结果均已发布。 */
  it('uses separate inference channels for independent groups', async () => {
    const { ownerId, id, second } = await fixtures();
    const directory = await mkdtemp(path.join(tmpdir(), 'media-ai-parallel-groups-'));
    const { promise: firstMayFinish, resolve: releaseFirst } = Promise.withResolvers<void>();
    const { promise: secondStarted, resolve: markSecondStarted } = Promise.withResolvers<boolean>();
    try {
      const filename = path.join(directory, 'fixture.jpg');
      await sharp({ create: { width: 32, height: 24, channels: 3, background: 'blue' } })
        .jpeg()
        .toFile(filename);
      await db
        .updateTable('asset')
        .set({ duplicateId: randomUUID(), originalPath: filename })
        .where('id', 'in', [id, second])
        .execute();
      const now = new Date();
      const duplicateId = randomUUID();
      const extra = await db
        .insertInto('asset')
        .values(
          Array.from({ length: 2 }, () => ({
            ownerId,
            duplicateId,
            type: AssetType.Image,
            originalPath: filename,
            originalFileName: 'fixture.jpg',
            checksum: randomBytes(20),
            checksumAlgorithm: ChecksumAlgorithm.sha1File,
            visibility: AssetVisibility.Timeline,
            fileCreatedAt: now,
            fileModifiedAt: now,
            localDateTime: now,
          })),
        )
        .returning('id')
        .execute();
      let calls = 0;
      const provider: VisionProvider = {
        id: 'fixture',
        model: 'fixture',
        /** @param request 当前组的结构约定。@returns 第一组等待放行，另一组可先完成。 */
        async review<T>({ schema }: VisionRequest<T>): Promise<VisionReply<T>> {
          if (++calls === 1) await firstMayFinish;
          else markSecondStarted(true);
          return {
            result: schema.parse({
              confidence: 0.9,
              accepted: true,
              reason: 'Related images',
              members: [0, 1].map((imageIndex) => ({
                imageIndex,
                rank: imageIndex + 1,
                recommendation: 'review',
                selectionReason: 'Group comparison',
                comparison: ['Shape'],
              })),
            }),
            inputTokens: null,
            outputTokens: null,
          };
        },
        /** 测试替身没有连接需要关闭。 */
        close() {},
      };
      const sampler = new MediaSampler(catalog, new MediaRepository(LoggingRepository.create()));
      const worker = new MediaAiGrouping(catalog, sampler, [provider, provider], {
        ownerId,
        directory,
        includeHidden: false,
        signal: new AbortController().signal,
        pilot: new Map([['photo', [id, second, ...extra.map(({ id }) => id)]]]),
      });
      const finished = worker.run();
      try {
        expect(await Promise.race([secondStarted, sleep(2500, false), finished.then(() => false)])).toBe(true);
      } finally {
        releaseFirst();
        await finished;
      }
      expect(calls).toBe(2);
      expect(await catalog.status(ownerId, taskName('group'))).toEqual([{ status: 'completed', reason: '', count: 4 }]);
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  });

  /** 大组借用已结束认领的通道，原序保存证据，重跑复用既有评审。 */
  it('publishes every member of a large native duplicate group and reuses the saved comparison', async () => {
    const { ownerId, id, second } = await fixtures();
    const directory = await mkdtemp(path.join(tmpdir(), 'media-ai-ranked-'));
    try {
      const filename = path.join(directory, 'fixture.png');
      await sharp({ create: { width: 40, height: 30, channels: 3, background: 'blue' } })
        .png()
        .toFile(filename);
      const duplicateId = randomUUID();
      const now = new Date();
      await db
        .updateTable('asset')
        .set({ duplicateId, originalPath: filename })
        .where('id', 'in', [id, second])
        .execute();
      const extra = await db
        .insertInto('asset')
        .values(
          Array.from({ length: 14 }, () => ({
            ownerId,
            duplicateId,
            originalPath: filename,
            originalFileName: 'fixture.png',
            checksum: randomBytes(20),
            checksumAlgorithm: ChecksumAlgorithm.sha1File,
            type: AssetType.Image,
            visibility: AssetVisibility.Timeline,
            fileCreatedAt: now,
            fileModifiedAt: now,
            localDateTime: now,
          })),
        )
        .returning('id')
        .execute();
      let calls = 0;
      let rejectMembership = false;
      const exhausted = Promise.withResolvers<boolean>();
      const longRound = Promise.withResolvers<boolean>();
      const shortRound = Promise.withResolvers<boolean>();
      const pooledCatalog = new MediaAiRepository(db);
      const claimSeed = pooledCatalog.claim.bind(pooledCatalog);
      /** @param args 原领取参数。@returns 实际领取结果，页尾空闲时另通知测试。 */
      vi.spyOn(pooledCatalog, 'claim').mockImplementation(async (...args) => {
        const claim = await claimSeed(...args);
        if (!claim) exhausted.resolve(true);
        return claim;
      });
      /** @param request 本批图像与输出契约。@returns 按末位优先生成确定性的测试排序。 */
      const review = async <T>({ images, prompt, schema }: VisionRequest<T>): Promise<VisionReply<T>> => {
        const sequence = ++calls;
        if (sequence === 1) {
          expect(await Promise.race([exhausted.promise, sleep(2000, false)])).toBe(true);
        } else if (sequence <= 3) {
          // 两个成员轮互相等待观察到对方已进入模型，串行时此屏障不会通过。
          const short = images.length === 2;
          (short ? shortRound : longRound).resolve(true);
          expect(await Promise.race([(short ? longRound : shortRound).promise, sleep(2000, false)])).toBe(true);
        }
        expect(prompt).toBe(groupReviewPrompt('visual_duplicate').text);
        const accepted = !rejectMembership || images.length === 8;
        return {
          result: schema.parse({
            confidence: 0.9,
            accepted,
            reason: accepted ? 'Related images' : 'Short batch shows a different scene',
            members: images.map((_, index) => ({
              imageIndex: index,
              rank: images.length - index,
              recommendation:
                index === images.length - 1
                  ? 'primary_keep'
                  : index === images.length - 2
                    ? 'alternative_keep'
                    : 'review',
              selectionReason: 'Visible comparison',
              comparison: ['Shape and detail'],
            })),
          }),
          inputTokens: null,
          outputTokens: null,
        };
      };
      const primaryReview = vi.fn();
      const borrowedReview = vi.fn();
      const provider: VisionProvider = {
        id: 'fixture',
        model: 'fixture',
        /** @param request 本批图像和输出契约。@returns 测试排序；记录首通道的在途请求。 */
        review: async <T>(request: VisionRequest<T>) => {
          primaryReview();
          return review(request);
        },
        /** 只使用模型替身，无连接需要关闭。 */
        close() {},
      };
      const sampler = new MediaSampler(catalog, new MediaRepository(LoggingRepository.create()));
      const scope = {
        ownerId,
        directory,
        includeHidden: false,
        signal: new AbortController().signal,
        pilot: new Map<'photo', string[]>([['photo', [id, second, ...extra.map((row) => row.id)]]]),
      };
      const borrowed: VisionProvider = {
        ...provider,
        /** @param request 本批图像和输出契约。@returns 测试排序；记录另一通道的在途请求。 */
        review: async <T>(request: VisionRequest<T>) => {
          borrowedReview();
          return review(request);
        },
      };
      const worker = new MediaAiGrouping(pooledCatalog, sampler, [provider, borrowed], scope);
      await worker.run();
      expect(calls).toBe(4);
      const laneCalls = [primaryReview.mock.calls.length, borrowedReview.mock.calls.length];
      expect(Math.min(...laneCalls)).toBe(1);
      expect(Math.max(...laneCalls)).toBe(3);
      const group = await db
        .selectFrom('fork_asset_ai_group')
        .select(['id', 'accepted', 'algorithmVersion', 'basis'])
        .where('ownerId', '=', ownerId)
        .executeTakeFirstOrThrow();
      expect(group).toMatchObject({ accepted: true, algorithmVersion: 'media-relations-v2' });
      const evidence = group.basis.inputEvidence!;
      expect(evidence.promptVersion).toBe(groupReviewPrompt('visual_duplicate').version);
      expect(evidence.promptVersion).not.toBe(promptVersion);
      expect(evidence.visualFingerprint).toMatch(/^[0-9a-f]{64}$/);
      expect(evidence.elapsedMs).toBeGreaterThanOrEqual(0);
      expect(await auditGroupInputs(db, ownerId)).toEqual([
        {
          kind: 'visual_duplicate',
          checked: 1,
          missingEvidence: 0,
          malformedEvidence: 0,
          unknownVersion: 0,
          fingerprintChecked: 1,
          sourceRevisionMismatch: 0,
          visualFingerprintMismatch: 0,
        },
      ]);
      expect(evidence.rounds.map(({ round }) => round)).toEqual([
        'membership',
        'membership',
        'membership',
        'finalists',
      ]);
      expect(evidence.rounds.map(({ verdict }) => verdict)).toEqual(
        Array.from({ length: 4 }, () => ({ accepted: true, confidence: 0.9, reason: 'Related images' })),
      );
      const frames = evidence.rounds.flatMap(({ frames }) => frames);
      expect(new Set(frames.map(({ assetId }) => assetId))).toEqual(
        new Set([id, second, ...extra.map((row) => row.id)]),
      );
      for (const { frame } of frames) {
        expect(frame).toEqual({
          source: 'original',
          width: 40,
          height: 30,
          sha256: expect.stringMatching(/^[0-9a-f]{64}$/),
        });
      }
      const rows = await db
        .selectFrom('fork_asset_ai_group_member')
        .select(['rank', 'aiRecommendation', 'selectionReason'])
        .where('groupId', '=', group.id)
        .orderBy('rank')
        .execute();
      expect(rows.map(({ rank }) => rank)).toEqual(Array.from({ length: 16 }, (_, index) => index + 1));
      expect(rows[0]?.aiRecommendation).toBe('primary_keep');
      expect(rows.every((row) => row.selectionReason === 'Visible comparison')).toBe(true);
      expect(await auditGroups(db, ownerId)).toEqual([
        {
          kind: 'visual_duplicate',
          checked: 1,
          confirmed: 1,
          activeMembers: 16,
          withAlternatives: 1,
          memberErrors: 0,
          unavailableMembers: 0,
          rankingErrors: 0,
          missingSelectionEvidence: 0,
          rejectedWithSuggestions: 0,
          missingInputEvidence: 0,
          missingRoundVerdicts: 0,
          malformedRounds: 0,
          verdictGroupsChecked: 1,
          verdictSummaryErrors: 0,
          frameErrors: 0,
        },
      ]);
      // 决选仍包含第二批的首选。丢掉它的成员比较帧时，全部帧的并集仍会覆盖所有成员。
      const [firstRound, secondRound, thirdRound, finalRound] = evidence.rounds;
      const finalist = secondRound.frames.at(-1)!;
      expect(finalRound.frames).toContainEqual(finalist);
      const withoutMembershipFrame = { ...secondRound, frames: secondRound.frames.slice(0, -1) };
      await db
        .updateTable('fork_asset_ai_group')
        .set({
          basis: {
            ...group.basis,
            inputEvidence: { ...evidence, rounds: [firstRound, withoutMembershipFrame, thirdRound, finalRound] },
          },
        })
        .where('id', '=', group.id)
        .execute();
      expect(await auditGroups(db, ownerId)).toMatchObject([{ malformedRounds: 0, frameErrors: 1 }]);

      // 大组的共同参照位置变了时，成员集合仍相同，但比较依据已经不一致。
      const differentReference = { ...secondRound, frames: secondRound.frames.toReversed() };
      await db
        .updateTable('fork_asset_ai_group')
        .set({
          basis: {
            ...group.basis,
            inputEvidence: { ...evidence, rounds: [firstRound, differentReference, thirdRound, finalRound] },
          },
        })
        .where('id', '=', group.id)
        .execute();
      expect(await auditGroups(db, ownerId)).toMatchObject([{ malformedRounds: 0, frameErrors: 1 }]);
      await db.updateTable('fork_asset_ai_group').set({ basis: group.basis }).where('id', '=', group.id).execute();
      await new MediaAiGrouping(catalog, sampler, provider, scope).run();
      expect(calls).toBe(4);

      // 模拟部署前已经保存的旧视觉评审，即使重新选中同一组也不得重发同一成员。
      const assetIds = scope.pilot.get('photo')!.toSorted();
      const revisions = await Promise.all(assetIds.map((assetId) => catalog.asset(assetId, ownerId)));
      const oldInput = fingerprint([
        group.algorithmVersion,
        promptVersion,
        provider.id,
        provider.model,
        ...revisions.map((asset) => [asset!.id, asset!.sourceRevision]),
      ]);
      await db
        .updateTable('fork_asset_ai_group')
        .set({ inputFingerprint: oldInput })
        .where('id', '=', group.id)
        .execute();
      await db
        .deleteFrom('fork_asset_task_status')
        .where('assetId', 'in', assetIds)
        .where('taskName', '=', taskName('group'))
        .execute();
      await new MediaAiGrouping(catalog, sampler, provider, scope).run();
      expect(calls).toBe(4);
      expect(
        await db
          .selectFrom('fork_asset_ai_group')
          .select('inputFingerprint')
          .where('id', '=', group.id)
          .executeTakeFirst(),
      ).toEqual({ inputFingerprint: oldInput });

      // 更换模型版本触发新的比较。各轮判断都留下，关系被拒绝后无需决选。
      rejectMembership = true;
      await new MediaAiGrouping(catalog, sampler, { ...provider, model: 'fixture-reject' }, scope).run();
      expect(calls).toBe(7);
      const rejected = await db
        .selectFrom('fork_asset_ai_group')
        .select(['accepted', 'basis'])
        .where('id', '=', group.id)
        .executeTakeFirstOrThrow();
      expect(rejected).toMatchObject({
        accepted: false,
        basis: { reason: 'Short batch shows a different scene' },
      });
      expect(rejected.basis.inputEvidence?.rounds.map(({ round, verdict }) => ({ round, verdict }))).toEqual([
        { round: 'membership', verdict: { accepted: true, confidence: 0.9, reason: 'Related images' } },
        { round: 'membership', verdict: { accepted: true, confidence: 0.9, reason: 'Related images' } },
        {
          round: 'membership',
          verdict: { accepted: false, confidence: 0.9, reason: 'Short batch shows a different scene' },
        },
      ]);
      expect(await auditGroups(db, ownerId)).toMatchObject([
        { confirmed: 0, rejectedWithSuggestions: 0, verdictGroupsChecked: 1, verdictSummaryErrors: 0 },
      ]);

      // 篡改整组确认状态及置信度，分别确认验收能识别两种独立的不一致。
      await db.updateTable('fork_asset_ai_group').set({ accepted: true }).where('id', '=', group.id).execute();
      expect(await auditGroups(db, ownerId)).toMatchObject([{ verdictGroupsChecked: 1, verdictSummaryErrors: 1 }]);
      await db
        .updateTable('fork_asset_ai_group')
        .set({ accepted: false, confidence: 0.95 })
        .where('id', '=', group.id)
        .execute();
      expect(await auditGroups(db, ownerId)).toMatchObject([{ verdictGroupsChecked: 1, verdictSummaryErrors: 1 }]);

      // 模拟错误数据：已拒绝的关系不应向 Web 提供排名，当前证据清单也不能为空。
      await db
        .updateTable('fork_asset_ai_group_member')
        .set({ rank: 1 })
        .where('groupId', '=', group.id)
        .where('assetId', '=', id)
        .execute();
      await db
        .updateTable('fork_asset_ai_group')
        .set({
          basis: {
            ...rejected.basis,
            inputEvidence: { ...evidence, rounds: [{ round: 'membership', frames: [], elapsedMs: 0 }] },
          },
        })
        .where('id', '=', group.id)
        .execute();
      expect(await auditGroups(db, ownerId)).toMatchObject([
        {
          confirmed: 0,
          rejectedWithSuggestions: 1,
          malformedRounds: 1,
          frameErrors: 1,
          missingInputEvidence: 0,
          missingRoundVerdicts: 1,
          verdictGroupsChecked: 0,
          verdictSummaryErrors: 0,
        },
      ]);
      const { ownerId: outside } = await fixtures();
      expect(await auditGroups(db, outside)).toEqual([]);

      // 同样的异常清单只能计为损坏；旧记录原本没有清单时应独立计数。
      expect(await auditGroupInputs(db, ownerId)).toMatchObject([{ malformedEvidence: 1, fingerprintChecked: 0 }]);
      const { inputEvidence: savedEvidence, ...legacyBasis } = rejected.basis;
      await db.updateTable('fork_asset_ai_group').set({ basis: legacyBasis }).where('id', '=', group.id).execute();
      expect(await auditGroupInputs(db, ownerId)).toMatchObject([{ missingEvidence: 1, fingerprintChecked: 0 }]);
      expect(await auditGroupInputs(db, outside)).toEqual([]);

      // 清单哈希不符但目录未变，与目录源版本变了但历史清单仍完整，必须给出不同诊断。
      expect(savedEvidence).toBeDefined();
      await db
        .updateTable('fork_asset_ai_group')
        .set({ basis: { ...legacyBasis, inputEvidence: { ...savedEvidence!, visualFingerprint: 'f'.repeat(64) } } })
        .where('id', '=', group.id)
        .execute();
      expect(await auditGroupInputs(db, ownerId)).toMatchObject([
        { fingerprintChecked: 1, visualFingerprintMismatch: 1, sourceRevisionMismatch: 0 },
      ]);
      await db.updateTable('fork_asset_ai_group').set({ basis: rejected.basis }).where('id', '=', group.id).execute();
      await db
        .updateTable('asset')
        .set({ fileModifiedAt: new Date(0) })
        .where('id', '=', id)
        .execute();
      expect(await auditGroupInputs(db, ownerId)).toMatchObject([
        { fingerprintChecked: 1, visualFingerprintMismatch: 0, sourceRevisionMismatch: 1 },
      ]);
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  });
});
