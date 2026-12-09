/** 原 BullMQ 6.4 生产者及独立完成状态检查；仅连接显式隔离栈的 loopback，无应用配置。 */
const assert = require('node:assert/strict');
const {createRequire} = require('node:module');
const {setTimeout: delay} = require('node:timers/promises');
const requireWorker = createRequire('/usr/src/app/server/package.json');

/** main 等待合成文件就绪、提交三次任务、检查原协议完成状态；所有客户端在 finally 关闭。 */
async function main() {
  assert.equal(process.env.UNIMICH_WORKER_FILE_DELETE_QUEUE_TEST, 'isolated');
  assert.equal(requireWorker('bullmq/package.json').version, '6.4.0');
  const Redis = requireWorker('ioredis');
  const {Queue} = requireWorker('bullmq');
  const control = new Redis({host:'127.0.0.1', port:6379});
  const queue = new Queue('backgroundTask', {prefix:'immich_bull', connection:{host:'127.0.0.1', port:6379}});
  try {
    const deadline = Date.now() + 20000;
    while (await control.get('unimich-file-delete-ready') !== '1') {
      assert(Date.now() < deadline, 'Native fixture not ready');
      await delay(25);
    }
    const root = '/tmp/unimich-file-delete-queue/';
    const options = {attempts:1, removeOnComplete:false, removeOnFail:false};
    const jobs = [];
    // 首项拒绝删除目录仍继续删 one；后续缺失项与重复删除仍应成功，不吞成重试或失败。
    for (const files of [[root+'directory', root+'one.txt'], [root+'missing',root+'two.txt'], [root+'one.txt',root+'two.txt']]) {
      jobs.push(await queue.add('FileDelete', {files}, options));
    }
    for (const job of jobs) {
      while (await job.getState() !== 'completed') {
        assert(Date.now() < deadline, 'File deletion not completed');
        assert.notEqual(await job.getState(), 'failed');
        await delay(25);
      }
      const finished = await queue.getJob(job.id);
      assert.equal(finished.attemptsMade, 1);
      assert.equal(finished.returnvalue, null);
      assert.equal(finished.name, 'FileDelete');
      assert.deepEqual(finished.data, job.data);
    }
    assert.deepEqual(await queue.getJobCounts('completed','failed','active','waiting','delayed'), {completed:3,failed:0,active:0,waiting:0,delayed:0});
    await control.set('unimich-file-delete-checked', '1');
    console.log(JSON.stringify({kind:'worker_file_delete_independent_queue_check',jobs:3,completed:3,attemptsMade:1,returnvalue:null}));
  } finally { await queue.close(); control.disconnect(); }
}
main().catch(error => { console.error(error); process.exitCode=1; });
