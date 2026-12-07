import { Kysely, sql } from 'kysely';
import { mkdir, readFile, stat, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { setTimeout as sleep } from 'node:timers/promises';
import z from 'zod';
import {
  pipelineVersionFor,
  profiles,
  promptVersion,
  schemaVersion,
  type AnalysisProfile,
} from 'src/media-ai/contract.js';
import { auditCoverage } from 'src/media-ai/coverage-audit.js';
import { auditGroupInputs } from 'src/media-ai/group-input-audit.js';
import { MediaAiGrouping } from 'src/media-ai/grouping.js';
import { auditGroups } from 'src/media-ai/groups-audit.js';
import { recheckLegacyExact } from 'src/media-ai/legacy-exact.js';
import { MediaSampler } from 'src/media-ai/media.js';
import { auditPilot, pilotAuditVersion } from 'src/media-ai/pilot-audit.js';
import { CodexVisionProvider } from 'src/media-ai/provider.js';
import { MediaAiRepository, fingerprint } from 'src/media-ai/repository.js';
import { auditResults } from 'src/media-ai/results-audit.js';
import { MediaAiRunner } from 'src/media-ai/runner.js';
import { runMediaAiBatches } from 'src/media-ai/schedule.js';
import { ConfigRepository } from 'src/repositories/config.repository.js';
import { DatabaseRepository } from 'src/repositories/database.repository.js';
import { LoggingRepository } from 'src/repositories/logging.repository.js';
import { MediaRepository } from 'src/repositories/media.repository.js';
import type { DB } from 'src/schema/index.js';
import { getKyselyConfig } from 'src/utils/database.js';

const pilotSchema = z.strictObject({ photo: z.array(z.uuid()).max(500), video: z.array(z.uuid()).max(500) });
const priorityPhotoSchema = z.array(z.uuid()).max(8);
const groupRecheckSchema = z.array(z.uuid()).min(1).max(32);
const emptyConfig =
  'approval_policy = "never"\nsandbox_mode = "read-only"\nweb_search = "disabled"\n[features]\nshell_tool = false\nview_image = false\napps = false\n';
const catalogScope = z.object({
  MEDIA_AI_OWNER_ID: z.uuid(),
  MEDIA_AI_INCLUDE_HIDDEN: z.enum(['0', '1']).default('0'),
});
const runtime = catalogScope.extend({
  MEDIA_AI_ROOT: z.string().refine(path.isAbsolute),
  MEDIA_AI_MODEL: z.string().min(1),
  MEDIA_AI_CODEX_EXECUTABLE: z.string().min(1).default('codex'),
  MEDIA_AI_CONCURRENCY: z.coerce.number().int().min(1).max(4).default(2),
  MEDIA_AI_PHOTO_CONCURRENCY: z.coerce.number().int().min(1).max(4).optional(),
  // 只改变自动全量每次分组的种子数量；试运行、租约代次和评审内容不受影响。
  MEDIA_AI_FULL_GROUP_BATCH_SIZE: z.enum(['4', '8', '12']).default('4').transform(Number),
  // 视频批宽可填补提前结束的通道，仍沿用基础并发与原采样器。
  MEDIA_AI_FULL_VIDEO_BATCH_SIZE: z.enum(['3', '6']).default('3').transform(Number),
  // 只对 10 位 HEVC 的软件镜头扫描放宽；现有结果及扫描版本不受影响。
  MEDIA_AI_HEVC_SCENE_THREADS: z
    .enum(['1', '2'])
    .default('1')
    .transform((value) => (value === '2' ? 2 : 1)),
  MEDIA_AI_STAY_IDLE: z.enum(['0', '1']).default('0'),
});

/**
创建仅供显式命令使用的数据库连接，过滤含媒体或结果的数据库错误。
@returns 由调用者关闭的数据库连接。
*/
function database(): Kysely<DB> {
  const { database } = new ConfigRepository().getEnv();
  return new Kysely<DB>({
    ...getKyselyConfig(database.config),
    // 目录查询错误的参数也可能包含私有资产标识；统一输出无参数诊断。
    log(event) {
      if (event.level === 'error') console.error('Media AI database query failed');
    },
  });
}

/**
分析命令使用 PostgreSQL 会话锁防止同库同时启动两套调度。
@param db 目标数据库。
@param ownerId 当前指定的资产所有者。
@param run 持锁时运行的工作周期。连接同时保存本轮的会话级重复候选。
*/
async function withWorkerLock(
  db: Kysely<DB>,
  ownerId: string,
  run: (connection: Kysely<DB>) => Promise<void>,
): Promise<void> {
  await db.connection().execute(async (connection) => {
    const result = await sql<{ acquired: boolean }>`
      select pg_try_advisory_lock(hashtextextended(${'media-ai:' + ownerId}, 0)) as acquired
    `.execute(connection);
    if (!result.rows[0]?.acquired) throw new Error('A media AI worker already owns this scope');
    try {
      await run(connection);
    } finally {
      await sql`select pg_advisory_unlock(hashtextextended(${'media-ai:' + ownerId}, 0))`.execute(connection);
    }
  });
}

/**
读取独立工作目录中的少量全量补样照片。缺失时是正常配置，格式错误不阻断全量。
@param root 只供该独立运行使用的绝对目录。
@returns 去重后的照片 UUID，最多八个。
*/
async function readPriorityPhotos(root: string): Promise<string[]> {
  const filename = path.join(root, 'priority-photos.json');
  try {
    const input = await stat(filename);
    if (!input.isFile() || input.size > 4096) throw new Error('Invalid priority photo manifest size');
    return [...new Set(priorityPhotoSchema.parse(JSON.parse(await readFile(filename, 'utf8'))))];
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== 'ENOENT') console.error('Ignoring invalid priority photo manifest');
    return [];
  }
}

/**
执行显式迁移、状态查询或后台评审。服务的 HTTP 和默认启动入口无需改动。
@returns 命令结束时关闭数据库及模型进程；信号会停止认领并归还进行中的任务。
*/
async function main(): Promise<void> {
  const [command, argument] = process.argv.slice(2);
  if (
    ![
      'migrate',
      'pilot',
      'run',
      'status',
      'auto',
      'audit',
      'audit-coverage',
      'audit-results',
      'audit-groups',
      'audit-group-inputs',
      'recheck-groups',
      'recheck-legacy-exact',
    ].includes(command)
  )
    throw new Error(
      'Expected migrate, pilot, run, auto, audit, audit-coverage, audit-results, audit-groups, audit-group-inputs, recheck-groups, recheck-legacy-exact or status',
    );
  if (!process.env.DB_URL) throw new Error('Set DB_URL to the intended PostgreSQL database');
  const db = database();
  try {
    if (command === 'migrate') {
      await new DatabaseRepository(db, LoggingRepository.create(), new ConfigRepository()).runMigrations();
      return;
    }

    // 已入库审计只依赖目录范围，无需媒体挂载或模型配置。
    if (command === 'audit-coverage') {
      if (argument !== undefined && argument !== '--require-complete')
        throw new Error('Expected audit-coverage or audit-coverage --require-complete');
      const { MEDIA_AI_OWNER_ID: ownerId, MEDIA_AI_INCLUDE_HIDDEN: includeHidden } = catalogScope.parse(process.env);
      const coverage = await auditCoverage(db, ownerId, includeHidden === '1');
      console.info(JSON.stringify(coverage));
      if (argument === '--require-complete' && Object.values(coverage).some(({ complete }) => !complete))
        process.exitCode = 1;
      return;
    }
    if (command === 'audit-results') {
      const { MEDIA_AI_OWNER_ID: ownerId, MEDIA_AI_INCLUDE_HIDDEN: includeHidden } = catalogScope.parse(process.env);
      console.info(JSON.stringify(await auditResults(db, ownerId, includeHidden === '1')));
      return;
    }
    if (command === 'audit-groups') {
      const { MEDIA_AI_OWNER_ID: ownerId } = catalogScope.pick({ MEDIA_AI_OWNER_ID: true }).parse(process.env);
      console.info(JSON.stringify(await auditGroups(db, ownerId)));
      return;
    }
    if (command === 'audit-group-inputs') {
      const { MEDIA_AI_OWNER_ID: ownerId } = catalogScope.pick({ MEDIA_AI_OWNER_ID: true }).parse(process.env);
      console.info(JSON.stringify(await auditGroupInputs(db, ownerId)));
      return;
    }
    if (command === 'recheck-legacy-exact') {
      const { MEDIA_AI_OWNER_ID: ownerId } = catalogScope.pick({ MEDIA_AI_OWNER_ID: true }).parse(process.env);
      const stop = new AbortController();
      /** 停止时中断正在读的原片，已完整入库的分组可在下次识别。 */
      const interrupt = () => stop.abort();
      process.on('SIGINT', interrupt);
      process.on('SIGTERM', interrupt);
      try {
        const catalog = new MediaAiRepository(db);
        await withWorkerLock(db, ownerId, async () => {
          const result = await recheckLegacyExact(catalog, ownerId, stop.signal);
          console.info(JSON.stringify({ profile: 'legacy-exact-recheck', ...result }));
          if (result.unreadable > 0 || result.deferred > 0) process.exitCode = 1;
        });
      } finally {
        process.off('SIGINT', interrupt);
        process.off('SIGTERM', interrupt);
      }
      return;
    }
    const config = runtime.parse(process.env);
    const root = config.MEDIA_AI_ROOT;
    let recheckIds: string[] | undefined;
    if (command === 'recheck-groups') {
      if (!argument) throw new Error('Group recheck requires a seed manifest');
      const file = await stat(argument);
      if (!file.isFile() || file.size > 4096) throw new Error('Invalid group recheck manifest size');
      recheckIds = groupRecheckSchema.parse(JSON.parse(await readFile(argument, 'utf8')));
    }
    const input =
      ['pilot', 'auto', 'audit'].includes(command) && argument
        ? pilotSchema.parse(JSON.parse(await readFile(argument, 'utf8')))
        : undefined;
    if (['pilot', 'auto', 'audit'].includes(command) && !input) throw new Error('Pilot requires an asset manifest');
    const pilot =
      input && new Map<AnalysisProfile, string[]>(profiles.map((profile) => [profile, [...new Set(input[profile])]]));
    if (command === 'audit' && pilot) {
      console.info(JSON.stringify(await auditPilot(new MediaAiRepository(db), config.MEDIA_AI_OWNER_ID, pilot)));
      return;
    }
    const codeHome = path.join(root, 'codex');
    const workspace = path.join(root, 'workspace');
    await mkdir(workspace, { recursive: true, mode: 0o700 });
    await mkdir(codeHome, { recursive: true, mode: 0o700 });
    if (command !== 'status') {
      const auth = await stat(path.join(codeHome, 'auth.json')).catch(() => null);
      if (!auth?.isFile()) throw new Error('The dedicated Codex login file is unavailable');
      await writeFile(path.join(codeHome, 'config.toml'), emptyConfig, { mode: 0o600 });
    }

    const stop = new AbortController();
    const handoff = new AbortController();
    const admissionSignal = AbortSignal.any([stop.signal, handoff.signal]);
    /** 收到服务停止信号后停止新任务和当前子进程。 */
    const interrupt = () => stop.abort();
    /** 维护交接只取消额度等待和新任务认领，允许在途评审提交。 */
    const drain = () => handoff.abort();
    process.on('SIGINT', interrupt);
    process.on('SIGTERM', interrupt);
    if (['auto', 'run', 'pilot'].includes(command)) process.on('SIGUSR2', drain);
    const catalog = new MediaAiRepository(db);
    const recorder = catalog.callRecorder(config.MEDIA_AI_OWNER_ID);
    const concurrency = {
      photo: config.MEDIA_AI_PHOTO_CONCURRENCY ?? config.MEDIA_AI_CONCURRENCY,
      video: config.MEDIA_AI_CONCURRENCY,
    };
    const providers = Array.from(
      { length: Math.max(concurrency.photo, concurrency.video) },
      () =>
        new CodexVisionProvider(
          {
            executable: config.MEDIA_AI_CODEX_EXECUTABLE,
            home: codeHome,
            cwd: workspace,
          },
          config.MEDIA_AI_MODEL,
          180_000,
          recorder,
        ),
    );
    const scope = {
      ownerId: config.MEDIA_AI_OWNER_ID,
      directory: workspace,
      includeHidden: config.MEDIA_AI_INCLUDE_HIDDEN === '1',
      concurrency,
      signal: stop.signal,
      admissionSignal,
      pilot,
      priorityPhotos: command === 'run' || command === 'auto' ? await readPriorityPhotos(root) : undefined,
    };
    const sampler = new MediaSampler(
      catalog,
      new MediaRepository(LoggingRepository.create()),
      config.MEDIA_AI_HEVC_SCENE_THREADS,
    );
    const runner = new MediaAiRunner(catalog, sampler, providers, scope);

    /** 查询聚合和阶段进度，不输出资产 ID、路径或结果正文。 */
    let reportingRunner = runner;
    let reportingPilot = pilot;
    const report = async () => {
      const activeRunner = reportingRunner;
      const samplePhotos = reportingPilot?.get('photo');
      for (const profile of profiles) console.info(JSON.stringify(await activeRunner.report(profile)));
      console.info(JSON.stringify({ profile: 'group', ...(await catalog.groupProgress(scope.ownerId, samplePhotos)) }));
      console.info(JSON.stringify({ modelCalls: await catalog.callStats(scope.ownerId) }));
    };
    let finished = false;
    try {
      if (command === 'status') {
        await report();
        return;
      }
      if (recheckIds) {
        const selected = recheckIds;
        await withWorkerLock(db, scope.ownerId, async (connection) => {
          const worker = new MediaAiGrouping(catalog, sampler, providers[0], scope);
          const result = await worker.recheck(selected, connection);
          console.info(JSON.stringify({ profile: 'group-recheck', ...result }));
          if (result.states.some(({ status }) => status === 'failed' || status === 'skipped')) process.exitCode = 1;
        });
        return;
      }
      await withWorkerLock(db, scope.ownerId, async (connection) => {
        const progress = setInterval(() => {
          void report().catch(() => console.error('Could not query media AI progress'));
        }, 60_000);
        try {
          const approval =
            command === 'auto' && pilot
              ? fingerprint([
                  pilotAuditVersion,
                  ...profiles.map((profile) => [profile, pipelineVersionFor(profile), pilot.get(profile)]),
                  schemaVersion,
                  promptVersion,
                  providers[0].id,
                  config.MEDIA_AI_MODEL,
                  scope.includeHidden,
                ])
              : undefined;
          const resumeFull = approval !== undefined && (await catalog.hasPilotApproval(scope.ownerId, approval));
          if (!resumeFull) {
            const grouping = new MediaAiGrouping(catalog, sampler, providers[0], scope);
            await grouping.exactDuplicates(connection);
            await runMediaAiBatches(
              [runner.batches('photo', 12), grouping.batches(4, connection), runner.batches('video', 3)],
              admissionSignal,
            );
            if (!pilot && !admissionSignal.aborted) await catalog.finishScan(scope.ownerId);
            await report();
          }
          if (approval && pilot && !admissionSignal.aborted) {
            if (resumeFull) {
              console.info('Resuming full media AI run from its saved scan positions.');
            } else {
              const audit = await auditPilot(catalog, scope.ownerId, pilot);
              console.info(JSON.stringify({ pilotAudit: audit }));
              if (!audit.passed) {
                console.info('Media AI pilot held for quality review');
                return;
              }
              await catalog.savePilotApproval(scope.ownerId, approval);
              console.info('Media AI pilot passed the database quality gates. Starting the full run.');
            }
            const full = { ...scope, pilot: undefined };
            const fullRunner = new MediaAiRunner(catalog, sampler, providers, full);
            // 额外照片通道不参与分组，维持原先的基础并发配置。
            const fullGrouping = new MediaAiGrouping(
              catalog,
              sampler,
              [providers[0], ...providers.slice(1, config.MEDIA_AI_CONCURRENCY)],
              full,
            );
            reportingRunner = fullRunner;
            reportingPilot = undefined;
            await fullGrouping.exactDuplicates(connection);
            await runMediaAiBatches(
              [
                fullRunner.batches('photo', 24),
                fullGrouping.batches(config.MEDIA_AI_FULL_GROUP_BATCH_SIZE, connection),
                fullRunner.batches('video', config.MEDIA_AI_FULL_VIDEO_BATCH_SIZE),
              ],
              admissionSignal,
            );
            if (!admissionSignal.aborted) await catalog.finishScan(scope.ownerId);
            await report();
          }
        } finally {
          clearInterval(progress);
        }
      });
      finished = true;
    } finally {
      for (const provider of providers) provider.close();
      // 交接释放数据库连接和所有者锁，再保持容器空闲，避免 Docker 自行重启工作进程。
      if (finished && (handoff.signal.aborted || config.MEDIA_AI_STAY_IDLE === '1') && !stop.signal.aborted) {
        await db.destroy();
        if (handoff.signal.aborted) console.info('Media AI drained for maintenance.');
        while (!stop.signal.aborted) await sleep(60_000, undefined, { signal: stop.signal }).catch(() => {});
      }
      process.off('SIGINT', interrupt);
      process.off('SIGTERM', interrupt);
      process.off('SIGUSR2', drain);
    }
  } finally {
    await db.destroy();
  }
}

/** 配置、数据库和媒体错误可含凭据或私人路径，只对外报告命令失败。 */
void main().catch(() => {
  console.error('Media AI command failed. Check the arguments, isolated database, and provider configuration.');
  process.exitCode = 1;
});
