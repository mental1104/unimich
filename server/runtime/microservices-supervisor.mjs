/**
 * Unimich Go API 配套的原版后台角色启动器；仅在原 TypeScript worker 镜像中执行。
 * 复用上游 ConfigRepository、Kysely dialect 与 microservices Worker，不启动 TS API/维护模块。
 * 维护标志或数据库状态未知时停止受理后台工作；原队列、迁移、安装身份及媒体路径保持原实现。
 */
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { Worker } from 'node:worker_threads';

const serverRoot = process.env.UNIMICH_WORKER_SERVER_ROOT || '/usr/src/app/server';
const leaseKey = 'unimich_microservices_active';
// 正常运行每秒核对维护标志；退出/终止事件主动唤醒，不依赖轮询发现线程结束。
const maintenanceCheckMs = 1000;
let stopping = false;
let currentWorker;
let currentExit;
let wake;
let lastState = '';

/** state 只在生命周期转换时输出固定 ASCII 诊断；不输出异常对象、连接参数、Cookie 或 SQL。 */
function state(value) {
  if (lastState !== value) {
    lastState = value;
    console.info(value);
  }
}

/** delay 等待 ms 或进程停止；timer 仅由本次调用拥有并在提前唤醒时回收。 */
async function delay(ms) {
  if (stopping) return;
  await new Promise((resolve) => {
    const finish = () => { clearTimeout(timer); if (wake === finish) wake = undefined; resolve(); };
    const timer = setTimeout(finish, ms);
    wake = finish;
  });
}

/** stop 响应父容器信号，不再创建线程；SIGTERM 的最终回收与数据库释放由 main 的 finally 完成。 */
function stop() {
  stopping = true;
  wake?.();
}
process.once('SIGTERM', stop);
process.once('SIGINT', stop);

/** loadRuntime 从原 worker 安装目录读取固定入口和依赖；失败直接拒绝启动，不回退到原 supervisor。 */
async function loadRuntime() {
  const require = createRequire(join(serverRoot, 'package.json'));
  const [{ ConfigRepository }, { SystemMetadataRepository }, constants] = await Promise.all([
    import(pathToFileURL(join(serverRoot, 'dist/repositories/config.repository.js'))),
    import(pathToFileURL(join(serverRoot, 'dist/repositories/system-metadata.repository.js'))),
    import(pathToFileURL(join(serverRoot, 'dist/enum.js'))),
  ]);
  const environment = new ConfigRepository().getEnv();
  if (environment.workers.length !== 1 || environment.workers[0] !== constants.ImmichWorker.Microservices) {
    throw Error('Microservices-only configuration required');
  }
  const { Kysely, sql } = require('kysely');
  const { createPostgres } = require('@immich/sql-tools');
  const { PostgresJSDialect } = require('kysely-postgres-js');
  // 保留原SQL工厂和连接配置，但由监督器持有客户端；dialect.destroy默认的end()会无限等待残留连接。
  const postgres = createPostgres({ connection: environment.database.config });
  return { db: new Kysely({ dialect: new PostgresJSDialect({ postgres }) }), postgres, sql, SystemMetadataRepository, constants };
}

/** maintenance 读取原系统维护键；首次初始化缺表与上游一样视为正常，其他故障不得冒充可启动。 */
async function maintenance(runtime, connection = runtime.db) {
  try {
    const value = await new runtime.SystemMetadataRepository(connection).get(runtime.constants.SystemMetadataKey.MaintenanceMode);
    return !!value?.isMaintenanceMode;
  } catch (error) {
    if (error?.code === '42P01') return false;
    throw error;
  }
}

/** operationAvailable 在同一连接上试取并释放原 621 锁；数据库恢复中即使快照标志为 false 也不能启动后台。 */
async function operationAvailable(runtime, connection) {
  const result = await runtime.sql`SELECT pg_try_advisory_lock(${runtime.constants.DatabaseLock.MaintenanceOperation}) AS acquired`.execute(connection);
  if (!result.rows[0].acquired) return false;
  await runtime.sql`SELECT pg_advisory_unlock(${runtime.constants.DatabaseLock.MaintenanceOperation})`.execute(connection);
  return true;
}

/** stopCurrent 优先等待原 AppRestart 的正常退出，超时沿用原主控的线程终止方式；不重排或清空队列。 */
async function stopCurrent(grace) {
  if (!currentWorker) return;
  const worker = currentWorker;
  if (grace) {
    let timer;
    try { await Promise.race([currentExit, new Promise((resolve) => { timer = setTimeout(resolve, 2500); })]); }
    finally { clearTimeout(timer); }
  }
  if (currentWorker === worker) await worker.terminate();
  await currentExit;
}

/** workerArguments 去掉启动器自己的 eval/module 输入参数，保留其他 Node 参数，避免在线程中递归执行启动器。 */
function workerArguments() {
  const out = [];
  for (let index = 0; index < process.execArgv.length; index++) {
    const arg = process.execArgv[index];
    if (['-e', '--eval', '-p', '--print', '--input-type'].includes(arg)) { index++; continue; }
    if (arg.startsWith('--input-type=') || arg.startsWith('--eval=')) continue;
    out.push(arg);
  }
  return out;
}

/** runWorker 在持有共享后台租约的 connection 下运行唯一原 microservices 线程。
 * worker 退出后释放租约；Go 维护启动等待独占同一租约，从而在实际恢复前确认后台已停止。
 */
async function runWorker(runtime, connection) {
  const worker = new Worker(join(serverRoot, 'dist/workers/microservices.js'), {
    execArgv: workerArguments(),
  });
  currentWorker = worker;
  let failed = false;
  worker.on('error', () => { failed = true; state('Microservices worker failed'); });
  const exit = new Promise((resolve) => worker.once('exit', (code) => {
    if (currentWorker === worker) currentWorker = undefined;
    resolve(code);
    wake?.();
  }));
  currentExit = exit;
  state('Microservices worker started');
  try {
    while (!stopping && currentWorker === worker) {
      if (await maintenance(runtime, connection)) {
        state('Microservices paused for maintenance');
        await stopCurrent(true);
        return;
      }
      // 不反复给长期未决的 exit Promise 添加 reaction；原 race 每轮都会保留新的等待回调。
      // 维护检查期间线程也可能退出，因此进入等待前再次核对身份，避免错过已发生的唤醒。
      if (!stopping && currentWorker === worker) await delay(maintenanceCheckMs);
    }
    if (stopping) { await stopCurrent(true); return; }
    const code = await exit;
    if (failed || code !== runtime.constants.ExitCode.AppRestart) {
      stopping = true;
      process.exitCode = code || (failed ? 1 : 0);
    }
  } finally {
    if (currentWorker === worker) await stopCurrent(false);
    currentExit = undefined;
  }
}

/** main 串行检查维护状态/原锁后取得共享租约；只有一次通过全部条件才创建后台线程。
 * 原生恢复会终止旧数据库连接，故障时停止本线程并等待新连接，不向原 supervisor 回退。
 */
async function main() {
  const runtime = await loadRuntime();
  state('Microservices supervisor started');
  try {
    while (!stopping) {
      try {
        await runtime.db.connection().execute(async (connection) => {
          if (await maintenance(runtime, connection)) { state('Microservices paused for maintenance'); return; }
          if (!(await operationAvailable(runtime, connection))) { state('Microservices waiting for database recovery'); return; }
          const result = await runtime.sql`SELECT pg_try_advisory_lock_shared(hashtext(${leaseKey})) AS acquired`.execute(connection);
          if (!result.rows[0].acquired) return;
          try {
            if (!stopping && !(await maintenance(runtime, connection))) await runWorker(runtime, connection);
          } finally {
            await runtime.sql`SELECT pg_advisory_unlock_shared(hashtext(${leaseKey}))`.execute(connection);
          }
        });
      } catch {
        state('Microservices database unavailable; waiting');
        await stopCurrent(false);
      }
      await delay(250);
    }
  } finally {
    await stopCurrent(false);
    // 业务线程已退出、共享租约已在上层finally释放后，才有界关闭监督器自己的连接池。
    // end在正常关闭时立即完成；5秒上限只回收本进程残留连接，不强杀worker或其他数据库会话。
    state('Microservices database connections closing');
    await runtime.postgres.end({ timeout: 5 });
    await runtime.db.destroy();
    state('Microservices supervisor stopped');
  }
}

main().catch(() => {
  console.error('Microservices supervisor initialization failed');
  process.exitCode = 1;
});
