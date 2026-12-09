/**
 * 在冻结 TS worker 镜像内运行 BullMQ 6.4 的生产与独立回读；只用于无网络专属测试栈。
 * 参数 seed/check；不读取应用配置，不启动原 worker，不连接生产 Redis。
 */
const assert = require('node:assert/strict');
const { createRequire } = require('node:module');
const requireWorker = createRequire('/usr/src/app/server/package.json');
const { Queue, Worker } = requireWorker('bullmq');
const { setTimeout: delay } = require('node:timers/promises');
assert.equal(requireWorker('bullmq/package.json').version, '6.4.0');
const action = process.argv[2];
assert(['seed', 'check'].includes(action), 'Expected seed or check');

/** recoverStalledJob 使用真实 Node worker 恢复 Go 取消后遗留的任务；保留原锁 TTL，仅加快隔离 stalled 检查频率。 */
async function recoverStalledJob(name, id, queue) {
  let runs = 0, stalled = 0, failure;
  const worker = new Worker(name, async (job) => { assert.equal(job.id, id); runs++; }, {
    prefix: 'immich_bull', connection: { host: '127.0.0.1', port: 6379 },
    stalledInterval: 100, name: 'microservices',
  });
  worker.on('stalled', (jobId) => { assert.equal(jobId, id); stalled++; });
  worker.on('error', (error) => { failure = error; });
  try {
    const deadline = Date.now() + 40000;
    while (await queue.getJobState(id) !== 'completed') {
      if (failure) throw failure;
      assert(Date.now() < deadline, 'Real Node stalled recovery timed out');
      await delay(100);
    }
    const recovered = await queue.getJob(id);
    assert.equal(runs, 1); assert(stalled >= 1, 'Missing actual stalled recovery event');
    assert.equal(recovered.attemptsMade, 1);
    return { state: 'completed', runs, stalled, attemptsMade: recovered.attemptsMade };
  } finally { await worker.close(); }
}

/** concurrencyEvidence 独立读取 Go 六任务终态，再在原 Node Worker 实际执行同一 1→3→1 扩缩容场景。 */
async function concurrencyEvidence() {
  const options={prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379}};
  const go=new Queue('workerConcurrency',options),node=new Queue('workerConcurrencyNode',options);
  let worker, failure;const starts=[],releases=[];
  /** count 等待原处理器真实启动数量；不以设置属性或 waiting 数量替代执行证据。 */
  async function count(expected){const end=Date.now()+5000;while(starts.length<expected){if(failure)throw failure;assert(Date.now()<end,'Original concurrency admission timed out');await delay(5);}assert.equal(starts.length,expected);}
  /** quiet 在真实积压存在时观察原版没有突破当前执行上限。 */
  async function quiet(expected){await delay(100);assert.equal(starts.length,expected);}
  try {
    const counts=await go.getJobCounts('completed','failed','active','waiting','delayed');assert.equal(counts.completed,6);assert.equal(counts.failed+counts.active+counts.waiting+counts.delayed,0);
    for(let i=0;i<6;i++){const job=await go.getJob('concurrency-'+i);assert(job);assert.equal(job.attemptsMade,1);assert.equal(job.returnvalue,null);assert.equal(await job.getState(),'completed');await node.add('ConcurrencyProbe',{}, {jobId:'node-concurrency-'+i,attempts:1,removeOnComplete:false});}
    worker=new Worker('workerConcurrencyNode',async(job)=>{starts.push(job.id);await new Promise(resolve=>releases.push(resolve));}, {...options,concurrency:1});worker.on('error',error=>{failure=error;});
    // 原 Node 在现有处理器结束后补充执行槽，setter 本身不唤醒被 in-flight Promise 阻塞的主循环。
    await count(1);await quiet(1);worker.concurrency=3;releases.shift()();await count(4);await quiet(4);worker.concurrency=1;
    for(let i=0;i<2;i++){releases.shift()();await quiet(4);}
    for(let i=5;i<=6;i++){releases.shift()();await count(i);await quiet(i);}
    releases.shift()();const end=Date.now()+5000;while(await node.getCompletedCount()!==6){assert(Date.now()<end,'Original concurrency completion timed out');await delay(5);}
    assert.equal(new Set(starts).size,6);
    return {goCompleted:6,nodeCompleted:6,limits:[1,3,1],inFlightDrained:true,goAttemptsMade:1,admissionTimingIdentical:false,nodeExpansion:'after-existing-task-completes',goExpansion:'immediate-wake'};
  } finally {for(const release of releases)release();if(worker)await worker.close();await go.close();await node.close();}
}

/** main 创建或读取本轮专属任务；所有连接在 finally 关闭，失败以非零退出。 */
async function main() {
  const queue = new Queue('backgroundTask', { prefix: 'immich_bull', connection: { host: '127.0.0.1', port: 6379 } });
  try {
    if (action === 'seed') {
      await queue.pause();
      const common = { priority: 10, attempts: 1, removeOnComplete: false, removeOnFail: false };
      await queue.add('SessionCleanup', {}, { ...common, jobId: 'protocol-low', priority: 3 });
      await queue.add('SessionCleanup', {}, { ...common, jobId: 'protocol-high', priority: 1 });
      await queue.add('SessionCleanup', {}, { ...common, jobId: 'protocol-once' });
      await queue.add('SessionCleanup', {}, { ...common, jobId: 'protocol-once' });
      await queue.add('SessionCleanup', {}, { ...common, jobId: 'protocol-retry', attempts: 2, backoff: { type: 'fixed', delay: 50 } });
      await queue.add('SessionCleanup', {}, { ...common, jobId: 'protocol-failed', attempts: 2 });
      await queue.add('SessionCleanup', {}, { ...common, jobId: 'protocol-delayed', delay: 500 });
      console.log(JSON.stringify({ phase: action, version: '6.4.0', uniqueJobs: 6, duplicateId: 'protocol-once', paused: await queue.isPaused() }));
    } else {
      const counts = await queue.getJobCounts('completed', 'failed', 'active', 'waiting', 'delayed');
      assert.equal(counts.completed, 5); assert.equal(counts.failed, 1);
      assert.equal(counts.active + counts.waiting + counts.delayed, 0);
      const evidence = [];
      for (const id of ['protocol-high', 'protocol-low', 'protocol-once', 'protocol-retry', 'protocol-failed', 'protocol-delayed']) {
        const job = await queue.getJob(id); assert(job, 'Expected retained job: ' + id);
        const state = await job.getState();
        assert.equal(state, id === 'protocol-failed' ? 'failed' : 'completed');
        assert.equal(job.attemptsMade, ['protocol-retry', 'protocol-failed'].includes(id) ? 2 : 1);
        if (id !== 'protocol-failed') assert.equal(job.returnvalue, null);
        if (id === 'protocol-delayed') assert(job.processedOn >= job.timestamp + 500, 'Delayed task ran early');
        if (id === 'protocol-failed') assert.match(job.failedReason, /injected persistent storage failure/);
        evidence.push({ id, state, attemptsMade: job.attemptsMade, returnvalue: job.returnvalue });
      }
      const shutdown = [];
      for (const [name, id, expected] of [['workerGraceful', 'graceful', 'completed'], ['workerForced', 'forced', 'active'], ['workerPermanent', 'permanent', 'failed']]) {
        const probe = new Queue(name, { prefix: 'immich_bull', connection: { host: '127.0.0.1', port: 6379 } });
        try {
          const job = await probe.getJob(id); assert(job);
          const state = await job.getState(); assert.equal(state, expected);
          assert.equal(job.attemptsMade, expected === 'active' ? 0 : 1);
          if (expected === 'failed') assert.equal(job.failedReason, 'job failed at 100% with %s');
          const recovery = expected === 'active' ? await recoverStalledJob(name, id, probe) : undefined;
          shutdown.push({ name, state, attemptsMade: job.attemptsMade, recovery });
        } finally { await probe.close(); }
      }
      const concurrency=await concurrencyEvidence();
      console.log(JSON.stringify({ phase: action, version: '6.4.0', counts, evidence, shutdown, concurrency }));
    }
  } finally { await queue.close(); }
}
main().catch((error) => { console.error(error); process.exitCode = 1; });
