import { BadRequestException, Inject, Injectable } from '@nestjs/common';
import { Job, Queue, UnrecoverableError, Worker } from 'bullmq';
import { Kysely, sql } from 'kysely';
import { DateTime } from 'luxon';
import { InjectKysely } from 'nestjs-kysely';
import { open, rename, rm } from 'node:fs/promises';
import { dirname, extname, join, resolve } from 'node:path';
import { IWorker } from 'src/constants.js';
import { OnEvent } from 'src/decorators.js';
import { AssetFileType, AssetType, ChecksumAlgorithm, DatabaseLock, ImmichWorker } from 'src/enum.js';
import { AssetJobRepository } from 'src/repositories/asset-job.repository.js';
import { ConfigRepository } from 'src/repositories/config.repository.js';
import type { ArgOf } from 'src/repositories/event.repository.js';
import { LoggingRepository } from 'src/repositories/logging.repository.js';
import { MetadataRepository } from 'src/repositories/metadata.repository.js';
import { DB } from 'src/schema/index.js';
import { getGameScreenshotCaptureDate } from 'src/utils/game-screenshot-date.js';
import { materializeIphoneBackupImage } from 'src/utils/iphone-backup-image.js';
import { withGlobalContentOriginal } from 'src/utils/global-content.js';
import {
  prepareTimelineFile,
  readOptionalTimelineSidecar,
  timelineFileChecksum,
  timelineFileSignature,
  type TimelineFilePlan,
} from 'src/utils/timeline-date-file.js';
import {
  TIMELINE_DATE_KEY,
  TIMELINE_DATE_TASK,
  TIMELINE_MANUAL_KEY,
  chooseTimelineDate,
  hasEmbeddedCaptureDate,
  readEmbeddedTimelineDate,
  sameTimelineDate,
  timelineDateIdentifier,
  type TimelineDate,
} from 'src/utils/timeline-date.js';

const QUEUE = 'fork-timeline-date-freeze';
// 原片读取与暂存准备最多并行四份；最终发布仍沿用备份身份共用的数据库锁。
const CONCURRENCY = 4;

/** 图片原片归档记录；prepared 可在文件替换后、数据库提交前崩溃时继续恢复。 */
interface FreezeRecord extends Record<string, unknown> {
  version: 1;
  date: TimelineDate;
  phase: 'locked' | 'prepared' | 'embedded';
  plan?: TimelineFilePlan;
}

/** 管理页面只控制本节点，不修改任何官方队列或创建 XMP 旁车。 */
export type TimelineDateCommand = 'start' | 'pause' | 'resume' | 'retry';

/**
日期固化的独立叶子队列：元数据提取后触发，结果不再调度其他照片处理节点。
Redis 保存控制状态及固定资产 jobId，JSONB 保存日期来源和可恢复的文件写入阶段。
*/
@Injectable()
export class TimelineDateService {
  private queue?: Queue<{ id: string }>;
  private worker?: Worker<{ id: string }>;
  private timer?: ReturnType<typeof setInterval>;
  private reconciliation?: Promise<void>;
  private stopping = false;

  /**
  @param role 只有 microservices 进程消费任务。
  @param config 既有 BullMQ 连接配置。
  @param db 当前实例数据库；不运行结构迁移。
  @param tasks 既有逐资产任务状态存储。
  @param metadata 严格读取及暂存文件写入工具。
  @param logger 只输出固定错误码及资产 ID，避免记录私有路径和 EXIF。
  */
  constructor(
    @Inject(IWorker) private role: ImmichWorker,
    private config: ConfigRepository,
    @InjectKysely() private db: Kysely<DB>,
    private tasks: AssetJobRepository,
    private metadata: MetadataRepository,
    private logger: LoggingRepository,
  ) {
    this.logger.setContext(TimelineDateService.name);
  }

  /** 创建四并发独立队列；全局上限约束所有副本，重启保持暂停、回填和原片发布锁。 */
  @OnEvent({ name: 'AppBootstrap' })
  async onBootstrap(): Promise<void> {
    if (process.env.IMMICH_FORK_TIMELINE_DATE_FREEZE_ENABLED === 'false') return;
    const options = this.config.getEnv().bull.config;
    this.queue = new Queue(QUEUE, {
      ...options,
      defaultJobOptions: {
        attempts: 3,
        backoff: { type: 'exponential', delay: 5000 },
        removeOnComplete: { age: 86_400, count: 1000 },
        removeOnFail: false,
        stackTraceLimit: 0,
      },
    });
    this.queue.on('error', () => this.logger.error('Timeline queue connection failed'));
    const redis = await this.queue.getBackend().client;
    // API 和 worker 同时启动时只登记一次启用时刻，之后重启不改变新旧资产边界。
    redis.defineCommand('timelineDateActivate', {
      numberOfKeys: 1,
      lua: "return redis.call('HSETNX', KEYS[1], 'activatedAt', ARGV[1])",
    });
    await redis.runCommand('timelineDateActivate', [this.queue.toKey('control'), new Date().toISOString()]);
    if (this.role !== ImmichWorker.Microservices) return;
    await this.queue.setGlobalConcurrency(CONCURRENCY);
    this.worker = new Worker(QUEUE, (job) => this.run(job), {
      ...options,
      concurrency: CONCURRENCY,
      maxStalledCount: 1,
    });
    this.worker.on('error', () => this.logger.error('Timeline worker connection failed'));
    this.timer = setInterval(() => this.requestReconciliation(), 5000);
    this.requestReconciliation();
  }

  /** 停止发现新任务，等待当前原子写入结束；不删除队列、恢复资料或历史记录。 */
  @OnEvent({ name: 'AppShutdown' })
  async onShutdown(): Promise<void> {
    this.stopping = true;
    clearInterval(this.timer);
    await this.reconciliation;
    await this.worker?.close();
    await this.queue?.close();
  }

  /** @param event 已完成元数据提取的资产事件。@returns 提示发现器接收新图片，不让文件写入阻塞元数据链路。 */
  @OnEvent({ name: 'AssetMetadataExtracted', workers: [ImmichWorker.Microservices] })
  onMetadataExtracted(event: ArgOf<'AssetMetadataExtracted'>): void {
    if (event.assetId) this.requestReconciliation();
  }

  /** 合并重叠事件；失败保留日志，下次巡检重试发现，不清空或恢复管理员暂停的队列。 */
  private requestReconciliation(): void {
    if (this.stopping || this.reconciliation || !this.queue) return;
    this.reconciliation = this.reconcile()
      .catch(() => this.logger.error('Timeline discovery failed'))
      .finally(() => {
        this.reconciliation = undefined;
      });
  }

  /** @returns 在线、未删除的图片查询；视频和共享恢复版本不直接改写底层文件。 */
  private assets() {
    return this.db
      .selectFrom('asset as a')
      .where('a.type', '=', AssetType.Image)
      .where('a.deletedAt', 'is', null)
      .where('a.isOffline', '=', false);
  }

  /**
  每轮最多保留 100 个待执行任务；数据库 queued 记录也参与恢复，封住写状态后入队前的崩溃窗口。
  @returns 本轮发现与入队完成；每张图片有固定 jobId，完成或失败不会被巡检无限重跑。
  */
  async reconcile(): Promise<void> {
    const queue = this.queue;
    if (!queue || this.stopping || (await queue.isPaused())) return;
    const redis = await queue.getBackend().client;
    const control = await redis.hgetall(queue.toKey('control'));
    const pending = await queue.getJobCounts('waiting', 'active', 'delayed');
    const budget = Math.max(0, 100 - pending.waiting - pending.active - pending.delayed);
    if (!budget) return;
    const rows = await this.assets()
      .innerJoin('asset_job_status as j', 'j.assetId', 'a.id')
      .leftJoin('fork_asset_task_status as t', (join) =>
        join.onRef('t.assetId', '=', 'a.id').on('t.taskName', '=', TIMELINE_DATE_TASK),
      )
      .where('j.metadataExtractedAt', 'is not', null)
      .where((eb) =>
        eb.or([eb('t.assetId', 'is', null), eb('t.status', '=', 'queued'), eb('t.status', '=', 'running')]),
      )
      .where((eb) =>
        control.backfill === 'true' ? eb.val(true) : eb('a.createdAt', '>=', new Date(control.activatedAt)),
      )
      .select(['a.id', 't.status'])
      .orderBy('a.createdAt', 'desc')
      .orderBy('a.id')
      .limit(budget)
      .execute();
    for (const row of rows) {
      const existing = await queue.getJob(row.id);
      if (existing) {
        // stalled 超限等错误发生在处理函数外；用原生终态修复账本，避免永久显示 running。
        if ((await existing.getState()) === 'failed') {
          const reason = /^[A-Z_]+$/.test(existing.failedReason) ? existing.failedReason : 'TIMELINE_QUEUE_FAILED';
          await this.tasks.failAssetTask(row.id, TIMELINE_DATE_TASK, reason);
        }
        continue;
      }
      if (!row.status) await this.tasks.queueAssetTasks(TIMELINE_DATE_TASK, [row.id]);
      await queue.add('freeze-date', { id: row.id }, { jobId: row.id });
    }
  }

  /** @returns 本节点真实检查量、已固化量、跳过及失败数；不启动回填，不暴露文件路径和备份内容。 */
  async getProgress() {
    const [rows, total, frozen] = await Promise.all([
      this.db
        .selectFrom('fork_asset_task_status')
        .where('taskName', '=', TIMELINE_DATE_TASK)
        .select(['status', sql<number>`count(*)::integer`.as('count')])
        .groupBy('status')
        .execute(),
      this.assets()
        .select(sql<number>`count(*)::integer`.as('count'))
        .executeTakeFirstOrThrow(),
      this.db
        .selectFrom('asset_metadata')
        .where('key', '=', TIMELINE_DATE_KEY)
        .select(sql<number>`count(*)::integer`.as('count'))
        .executeTakeFirstOrThrow(),
    ]);
    const counts = Object.fromEntries(rows.map((row) => [row.status, Number(row.count)]));
    const paused = this.queue ? await this.queue.isPaused() : false;
    const client = this.queue ? await this.queue.getBackend().client : undefined;
    const control = client && this.queue ? await client.hgetall(this.queue.toKey('control')) : {};
    return {
      enabled: !!this.queue,
      total: Number(total.count),
      frozen: Number(frozen.count),
      completed: counts.completed ?? 0,
      skipped: counts.skipped ?? 0,
      failed: counts.failed ?? 0,
      running: counts.running ?? 0,
      queued: counts.queued ?? 0,
      backfill: control.backfill === 'true',
      activatedAt: control.activatedAt ?? null,
      state: this.queue
        ? paused
          ? 'paused'
          : counts.running
            ? 'running'
            : counts.queued
              ? 'queued'
              : counts.failed
                ? 'failed'
                : 'idle'
        : 'disabled',
    };
  }

  /**
  @param command start 持续扫描存量，pause/resume 仅操作本节点，retry 仅重投最多 100 个失败资产。
  @returns 操作后实时进度；管理员连续点击不会重写已完成文件。
  */
  async command(command: TimelineDateCommand, assetId?: string) {
    const queue = this.queue;
    if (!queue) throw new BadRequestException('Timeline date freeze is disabled');
    if (assetId) {
      if (!['start', 'retry'].includes(command)) throw new BadRequestException('Invalid single asset command');
      const asset = await this.assets().where('a.id', '=', assetId).select('a.id').executeTakeFirst();
      if (!asset) throw new BadRequestException('Image is unavailable');
      const job = await queue.getJob(assetId);
      const state = await job?.getState();
      if (state && ['active', 'waiting', 'delayed'].includes(state)) return this.getProgress();
      if (job) await job.remove();
      await this.tasks.queueAssetTasks(TIMELINE_DATE_TASK, [assetId]);
      await queue.add('freeze-date', { id: assetId }, { jobId: assetId });
      return this.getProgress();
    }
    if (command === 'pause') await queue.pause();
    else {
      if (command === 'start') {
        const client = await queue.getBackend().client;
        await client.hset(queue.toKey('control'), { backfill: 'true' });
      } else if (command === 'retry') {
        const rows = await this.db
          .selectFrom('fork_asset_task_status')
          .select('assetId')
          .where('taskName', '=', TIMELINE_DATE_TASK)
          .where('status', '=', 'failed')
          .limit(100)
          .execute();
        for (const row of rows) {
          const job = await queue.getJob(row.assetId);
          if (job && (await job.getState()) !== 'failed') continue;
          await this.tasks.queueAssetTasks(TIMELINE_DATE_TASK, [row.assetId]);
          if (job) await job.retry('failed');
          else await queue.add('freeze-date', { id: row.assetId }, { jobId: row.assetId });
        }
      }
      await queue.resume();
      this.requestReconciliation();
    }
    return this.getProgress();
  }

  /**
  执行一次图片检查；错误以固定码进入有界重试，不能把失败的文件写入标为完成。
  @param job 固定资产 ID 的原生 BullMQ 任务。
  @returns 完成或明确跳过；写入错误最终保留在失败集合及逐资产状态。
  */
  private async run(job: Job<{ id: string }>): Promise<void> {
    const { id } = job.data;
    await this.tasks.startAssetTask(id, TIMELINE_DATE_TASK);
    try {
      const result = await this.freeze(id);
      if (result === 'skipped') await this.tasks.skipAssetTask(id, TIMELINE_DATE_TASK);
      else await this.tasks.completeAssetTask(id, TIMELINE_DATE_TASK);
    } catch (error) {
      const original = error instanceof Error ? error.message : '';
      const code = (error as NodeJS.ErrnoException).code;
      const message =
        code === 'EROFS' || code === 'EACCES'
          ? 'TIMELINE_FILE_READ_ONLY'
          : /^[A-Z_]+$/.test(original)
            ? original
            : 'TIMELINE_PROCESSING_FAILED';
      const permanent = [
        'TIMELINE_FILE_READ_ONLY',
        'UNSUPPORTED_TIMELINE_FORMAT',
        'TIMELINE_PROTECTED_IDENTITY',
        'UNSAFE_TIMELINE_FILE',
      ].includes(message);
      if (permanent || job.attemptsMade + 1 >= (job.opts.attempts ?? 1))
        await this.tasks.failAssetTask(id, TIMELINE_DATE_TASK, message);
      else await this.tasks.retryAssetTask(id, TIMELINE_DATE_TASK, message);
      throw permanent ? new UnrecoverableError(message) : new Error(message);
    }
  }

  /** @param id 资产 UUID。@param record 固化阶段和恢复证据。@returns 原子 upsert，不覆盖人工日期来源记录。 */
  private async saveRecord(id: string, record: FreezeRecord): Promise<void> {
    await this.db
      .insertInto('asset_metadata')
      .values({ assetId: id, key: TIMELINE_DATE_KEY, value: record })
      .onConflict((oc) => oc.columns(['assetId', 'key']).doUpdateSet({ value: record }))
      .execute();
  }

  /**
  冻结日期后再处理文件；数据库锁与备份账本保留跨重启恢复，已完成文件不重复写入。
  @param id 当前资产 UUID；文件路径只能来自数据库，不能由管理 API 指定。
  @returns 真实有日期的图片被跳过，其余仅在嵌入读回及校验成功后完成。
  */
  async freeze(id: string): Promise<'completed' | 'skipped'> {
    const asset = await this.db
      .selectFrom('asset')
      .leftJoin('asset_exif as e', 'e.assetId', 'asset.id')
      .selectAll('asset')
      .select(['e.dateTimeOriginal', 'e.timeZone', 'e.lockedProperties', 'e.make', 'e.model'])
      .where('asset.id', '=', id)
      .executeTakeFirst();
    if (!asset || asset.type !== AssetType.Image || asset.deletedAt || asset.isOffline) return 'skipped';
    // 引用记录指向别人的底层原片，不能用当前账号日期改写共同文件。
    const saved = await this.db
      .selectFrom('asset_metadata')
      .select(['key', 'value'])
      .where('assetId', '=', id)
      .where('key', 'in', [TIMELINE_DATE_KEY, TIMELINE_MANUAL_KEY])
      .execute();
    let record = saved.find((row) => row.key === TIMELINE_DATE_KEY)?.value as FreezeRecord | undefined;
    if (record) {
      if (record.version !== 1 || !['locked', 'prepared', 'embedded'].includes(record.phase))
        throw new Error('INVALID_TIMELINE_RECORD');
      readEmbeddedTimelineDate({ 'XMP:XMP-dc:Identifier': timelineDateIdentifier(record.date) });
      if (record.plan) {
        const root = resolve(process.env.IMMICH_FORK_TIMELINE_DATE_BACKUP_ROOT || '/data/backups/timeline-date-freeze');
        if (
          !/^[a-f\d]{40}$/.test(record.plan.beforeChecksum) ||
          !/^[a-f\d]{40}$/.test(record.plan.afterChecksum) ||
          record.plan.backup !== join(root, id, record.plan.beforeChecksum + extname(asset.originalPath)) ||
          dirname(record.plan.stage) !== dirname(asset.originalPath) ||
          !/\.immich-timeline-[a-f\d-]+\.[a-z\d]+$/i.test(record.plan.stage)
        )
          throw new Error('INVALID_TIMELINE_RECORD');
      }
    }
    const manual = saved.find((row) => row.key === TIMELINE_MANUAL_KEY)?.value;
    const tags = await this.readAssetTags(asset);
    if ([tags.errors, tags.warnings].some((value) => Array.isArray(value) && value.length > 0))
      throw new Error('TIMELINE_METADATA_WARNING');
    const embedded = readEmbeddedTimelineDate(tags);
    // 已写过的原片若被外部修改，必须重新核验，不能凭数据库 completed 直接认定字节仍有效。
    if (record?.phase === 'embedded') {
      if (
        embedded &&
        sameTimelineDate(embedded, record.date) &&
        (record.plan?.afterChecksum ?? record.embeddedChecksum) === (await timelineFileChecksum(asset.originalPath))
      )
        return 'completed';
      throw new Error('TIMELINE_EMBEDDED_FILE_CHANGED');
    }
    if (!record && !manual && !embedded && hasEmbeddedCaptureDate(tags)) return 'skipped';
    if (!record && !manual && !embedded) {
      const sidecar = await this.db
        .selectFrom('asset_file')
        .select('path')
        .where('assetId', '=', id)
        .where('type', '=', AssetFileType.Sidecar)
        .executeTakeFirst();
      const sidecarTags = sidecar ? await readOptionalTimelineSidecar(sidecar.path, this.metadata) : undefined;
      if (sidecarTags && hasEmbeddedCaptureDate(sidecarTags)) return 'skipped';
    }
    if (!record) {
      const locked = asset.lockedProperties?.includes('dateTimeOriginal');
      const capture = getGameScreenshotCaptureDate(asset.originalFileName, {
        make: asset.make ?? undefined,
        model: asset.model ?? undefined,
      });
      const client = this.queue ? await this.queue.getBackend().client : undefined;
      const activatedAt = client && this.queue ? await client.hget(this.queue.toKey('control'), 'activatedAt') : null;
      const historical = !activatedAt || new Date(asset.createdAt) < new Date(activatedAt);
      record = {
        previous: {
          fileCreatedAt: asset.fileCreatedAt,
          localDateTime: asset.localDateTime,
          dateTimeOriginal: asset.dateTimeOriginal,
          timeZone: asset.timeZone,
          lockedProperties: asset.lockedProperties,
          contentChecksum: asset.contentChecksum?.toString('hex') ?? null,
        },
        version: 1,
        phase: 'locked',
        date: chooseTimelineDate({
          createdAt: new Date(asset.createdAt),
          localDateTime: new Date(asset.localDateTime),
          dateTimeOriginal: asset.dateTimeOriginal,
          timeZone: asset.timeZone,
          historical,
          locked: !!locked,
          filenameLocalIso: capture?.localIso,
          manual,
          embedded,
        }),
      };
      // 日期先入账并加锁，后续 ExifTool 回扫不再采用变化后的 mtime。
      const local = DateTime.fromISO(record.date.instant).setZone(record.date.timeZone);
      await this.db.transaction().execute(async (tx) => {
        const current = await tx
          .selectFrom('asset_exif')
          .select(['dateTimeOriginal', 'lockedProperties'])
          .where('assetId', '=', id)
          .forUpdate()
          .executeTakeFirst();
        if (
          current?.dateTimeOriginal?.getTime() !== asset.dateTimeOriginal?.getTime() ||
          JSON.stringify(current?.lockedProperties) !== JSON.stringify(asset.lockedProperties)
        )
          throw new Error('TIMELINE_DATE_CHANGED');
        await tx
          .insertInto('asset_exif')
          .values({
            assetId: id,
            dateTimeOriginal: local.toJSDate(),
            timeZone: local.toFormat('ZZ'),
            lockedProperties: ['dateTimeOriginal'],
          })
          .onConflict((oc) =>
            oc.column('assetId').doUpdateSet({
              dateTimeOriginal: local.toJSDate(),
              timeZone: local.toFormat('ZZ'),
              lockedProperties: [...new Set([...(current?.lockedProperties ?? []), 'dateTimeOriginal' as const])],
            }),
          )
          .execute();
        await tx
          .updateTable('asset')
          .set({
            fileCreatedAt: local.toJSDate(),
            localDateTime: local.setZone('UTC', { keepLocalTime: true }).toJSDate(),
          })
          .where('id', '=', id)
          .execute();
        await tx
          .insertInto('asset_metadata')
          .values({ assetId: id, key: TIMELINE_DATE_KEY, value: record! })
          .onConflict((oc) => oc.columns(['assetId', 'key']).doNothing())
          .execute();
      });
    }
    if (
      !asset.backupChecksum &&
      !asset.backupSourceId &&
      embedded &&
      record.phase === 'locked' &&
      sameTimelineDate(embedded, record.date)
    ) {
      // 文件复制后采用已经嵌入的时间及来源，不重复写 XMP，也不重新套用本次入库时间。
      const checksum = await timelineFileChecksum(asset.originalPath);
      await this.saveRecord(id, { ...record, phase: 'embedded', embeddedChecksum: checksum, adopted: true });
      return 'completed';
    }
    // 手机原始校验身份和恢复引用需要完整的身份迁移协议；当前节点保留日期，但明确阻塞文件写入。
    const references = await this.db
      .selectFrom('asset')
      .select('id')
      .where((eb) =>
        eb.or([
          eb('backupSourceId', '=', id),
          eb.and([eb('originalPath', '=', asset.originalPath), eb('id', '!=', id)]),
        ]),
      )
      .limit(1)
      .executeTakeFirst();
    const uploadOrigin = await this.db
      .selectFrom('fork_iphone_upload_origin')
      .select('assetId')
      .where('assetId', '=', id)
      .executeTakeFirst();
    if (
      !asset.isExternal ||
      asset.checksumAlgorithm !== ChecksumAlgorithm.sha1Path ||
      asset.backupChecksum ||
      asset.backupSourceId ||
      references ||
      uploadOrigin
    )
      throw new Error('TIMELINE_PROTECTED_IDENTITY');
    if (
      record.phase === 'prepared' &&
      record.plan &&
      (await timelineFileChecksum(asset.originalPath)) === record.plan.afterChecksum
    ) {
      // 替换后事务提交前崩溃：原文件已是先前校验的精确字节，恢复数据库即可，不再触碰文件。
      if ((await timelineFileChecksum(record.plan.backup)) !== record.plan.beforeChecksum)
        throw new Error('TIMELINE_BACKUP_MISMATCH');
      await this.db
        .updateTable('asset')
        .set({ contentChecksum: Buffer.from(record.plan.afterChecksum, 'hex') })
        .where('id', '=', id)
        .execute();
      await this.db
        .updateTable('asset_exif')
        .set({ fileSizeInByte: record.plan.afterSize })
        .where('assetId', '=', id)
        .execute();
      await this.db
        .updateTable('fork_iphone_image_fingerprint')
        .set({
          fileChecksum: Buffer.from(record.plan.afterChecksum, 'hex'),
          signature: await timelineFileSignature(asset.originalPath),
        })
        .where('assetId', '=', id)
        .execute();
      if (manual)
        await this.db
          .updateTable('asset_metadata')
          .set({ value: { ...manual, embeddedFileWritePending: false } })
          .where('assetId', '=', id)
          .where('key', '=', TIMELINE_MANUAL_KEY)
          .execute();
      await this.saveRecord(id, { ...record, phase: 'embedded' });
      return 'completed';
    }
    const plan = await prepareTimelineFile(
      asset.originalPath,
      id,
      record.date,
      this.metadata,
      process.env.IMMICH_FORK_TIMELINE_DATE_BACKUP_ROOT || '/data/backups/timeline-date-freeze',
    );
    record = { ...record, phase: 'prepared', plan };
    await this.saveRecord(id, record);
    try {
      await this.db.transaction().execute(async (tx) => {
        // 与备份发布共用锁，禁止检查后又产生引用；不改变其他队列、上传身份或已有恢复关系。
        await sql`select pg_advisory_xact_lock(${DatabaseLock.ForkIphoneBackup})`.execute(tx);
        const current = await tx
          .selectFrom('asset')
          .select(['originalPath', 'deletedAt', 'isOffline'])
          .where('id', '=', id)
          .forUpdate()
          .executeTakeFirstOrThrow();
        const date = await tx
          .selectFrom('asset_exif')
          .select('dateTimeOriginal')
          .where('assetId', '=', id)
          .forUpdate()
          .executeTakeFirstOrThrow();
        const reference = await tx
          .selectFrom('asset')
          .select('id')
          .where((eb) =>
            eb.or([
              eb('backupSourceId', '=', id),
              eb.and([eb('originalPath', '=', asset.originalPath), eb('id', '!=', id)]),
            ]),
          )
          .limit(1)
          .executeTakeFirst();
        const upload = await tx
          .selectFrom('fork_iphone_upload_origin')
          .select('assetId')
          .where('assetId', '=', id)
          .executeTakeFirst();
        if (
          reference ||
          upload ||
          current.originalPath !== asset.originalPath ||
          current.deletedAt ||
          current.isOffline ||
          DateTime.fromJSDate(date.dateTimeOriginal!).toMillis() !== DateTime.fromISO(record!.date.instant).toMillis()
        )
          throw new Error('TIMELINE_ASSET_CHANGED');
        if ((await timelineFileSignature(asset.originalPath)) !== plan.signature)
          throw new Error('TIMELINE_FILE_CHANGED');
        await rename(plan.stage, asset.originalPath);
        const directory = await open(dirname(asset.originalPath), 'r');
        try {
          await directory.sync();
        } finally {
          await directory.close();
        }
        await tx
          .updateTable('asset')
          .set({ contentChecksum: Buffer.from(plan.afterChecksum, 'hex') })
          .where('id', '=', id)
          .execute();
        await tx.updateTable('asset_exif').set({ fileSizeInByte: plan.afterSize }).where('assetId', '=', id).execute();
        await tx
          .updateTable('fork_iphone_image_fingerprint')
          .set({
            fileChecksum: Buffer.from(plan.afterChecksum, 'hex'),
            signature: await timelineFileSignature(asset.originalPath),
          })
          .where('assetId', '=', id)
          .execute();
        await tx
          .updateTable('asset_metadata')
          .set({ value: { ...record!, phase: 'embedded' } })
          .where('assetId', '=', id)
          .where('key', '=', TIMELINE_DATE_KEY)
          .execute();
        if (manual)
          await tx
            .updateTable('asset_metadata')
            .set({ value: { ...manual, embeddedFileWritePending: false } })
            .where('assetId', '=', id)
            .where('key', '=', TIMELINE_MANUAL_KEY)
            .execute();
      });
    } finally {
      await rm(plan.stage, { force: true });
    }
    return 'completed';
  }

  /** @param asset 数据库原片及可选恢复配方。@returns 对应版本的日期；临时文件总是清理，不修改共同源。 */
  private async readAssetTags(asset: {
    id: string;
    originalPath: string;
    backupChecksum: Buffer | null;
    backupMetadata: Buffer | null;
  }): Promise<Record<string, unknown>> {
    const content = await this.db.selectFrom('fork_asset_version as version')
      .innerJoin('fork_content_object as content', 'content.id', 'version.contentId')
      .select(['content.path', 'content.state', 'content.kind', 'content.fileSHA256 as objectSHA256', 'version.fileSHA256 as versionSHA256', 'version.recovery'])
      .where('version.assetId', '=', asset.id).where('version.current', '=', true).executeTakeFirst();
    if (content) return withGlobalContentOriginal(content, (path) => this.metadata.readTimelineDateTags(path));
    if (!asset.backupChecksum) return this.metadata.readTimelineDateTags(asset.originalPath);
    if (!asset.backupMetadata) throw new Error('TIMELINE_PROTECTED_IDENTITY');
    const restored = await materializeIphoneBackupImage(asset.originalPath, asset.backupMetadata);
    try {
      return await this.metadata.readTimelineDateTags(restored.path);
    } finally {
      await restored.cleanup();
    }
  }
}
