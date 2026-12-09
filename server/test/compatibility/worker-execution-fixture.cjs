/**
 * 在冻结 TS worker 镜像中直接执行原 JobService.onJobRun，捕获注入依赖边界的事件/账本/后续顺序。
 * 不执行构造器、不连接服务；onDone 以边界记录器替换，因此结果只证明执行控制流，不证明下游业务。
 */
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { createRequire } = require('node:module');
const { createHash } = require('node:crypto');
const requireWorker = createRequire('/usr/src/app/server/package.json');
const { JobService } = requireWorker('./dist/services/job.service.js');
const { UnrecoverableError } = requireWorker('bullmq');
assert.equal(requireWorker('bullmq/package.json').version, '6.4.0');

/** execute 用 item 指定的确定错误点驱动原方法，保留 trace 和最终错误身份。 */
async function execute(item) {
  const trace = [];
  /** record 记录实际调用顺序；failAt 对应当前边界时抛出同名确定错误。 */
  const record = (action, ...details) => {
    trace.push([action, ...details].join('|'));
    if (item.failAt === action) throw new Error('injected ' + action);
  };
  const ledger = {
    startMetadataTask: async (id) => record('ledger:start', id, 'metadata-extraction'),
    startAssetTask: async (id, stage) => record('ledger:start', id, stage),
    completeAssetTask: async (id, stage) => record('ledger:finish', id, stage, 'success'),
    skipAssetTask: async (id, stage) => record('ledger:finish', id, stage, 'skipped'),
    failMetadataTask: async (id) => record('ledger:fail', id, 'metadata-extraction'),
    failAssetTask: async (id, stage) => record('ledger:fail', id, stage),
    retryAssetTask: async (id, stage) => record('ledger:retry', id, stage),
  };
  const instance = Object.create(JobService.prototype);
  Object.defineProperties(instance, {
    assetJobRepository: { value: ledger },
    logger: { value: { error() {} } },
    jobRepository: { value: { run: async () => {
      record('handler');
      if (item.handlerError) throw new Error('injected handler');
      if (item.handlerPermanent) throw new UnrecoverableError('injected handler');
      return item.outcome === null ? undefined : item.outcome;
    } } },
    eventRepository: { value: { emit: async (name, ...args) => {
      const label = { JobStart: 'start', JobSuccess: 'success', JobError: 'error', JobComplete: 'complete' }[name];
      assert(label);
      if (name === 'JobSuccess') record('event:' + label, args[0].response ?? '<unset>');
      else if (name === 'JobError') record('event:' + label, args[0].error.message);
      else record('event:' + label);
    } } },
    onDone: { value: async () => record('followup') },
  });
  let error = '', permanent = false;
  try { await instance.onJobRun(item.queue, { name: item.name, data: item.data }, { attempt: item.attempt, maxAttempts: item.maxAttempts }); }
  catch (caught) { error = caught.message; permanent = caught instanceof UnrecoverableError; }
  return { id: item.id, trace, error, permanent };
}

/** main 依次执行共享夹具，只输出可复核 JSON；不从夹具执行任意代码。 */
async function main() {
  const cases = JSON.parse(fs.readFileSync('/tmp/worker-execution-cases.json', 'utf8'));
  const results = [];
  for (const item of cases) results.push(await execute(item));
  console.log(JSON.stringify({ kind: 'worker_execution_control_flow_only', bullmq: '6.4.0',
    originalMethodSHA256: createHash('sha256').update(JobService.prototype.onJobRun.toString()).digest('hex'), cases: results }));
}
main().catch((error) => { console.error(error); process.exitCode = 1; });
