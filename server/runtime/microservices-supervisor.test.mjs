/** 用隔离 VM 验证实际启动器的等待生命周期，不连接数据库、Redis 或创建原 worker。 */
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import {EventEmitter} from 'node:events';
import {join} from 'node:path';

/** exercise 加速时钟以执行固定轮数的真实监督循环，记录未决退出 Promise 的订阅数量与探测间隔。
 * source 是启动器源文件；返回查询次数、退出订阅数及 timer 间隔，不改写正式程序的业务分支。
 */
async function exercise(source, checks = 250, exitDuringWait = false) {
  let child, count = 0, subscriptions = 0;
  const timers = [];
  /** ObservedPromise 仅观测每个 Promise 被 then 订阅的次数，不修改其解析/拒绝语义。 */
  class ObservedPromise extends Promise {
    then(...args) { this.subscriptions = (this.subscriptions || 0) + 1; return super.then(...args); }
  }
  /** FixtureWorker 模拟真实线程 exit/terminate 事件；终止权由监督器拥有。 */
  class FixtureWorker extends EventEmitter {
    constructor() { super(); child = this; }
    async terminate() { this.emit('exit', 0); return 0; }
  }
  const context = vm.createContext({Promise: ObservedPromise, Worker: FixtureWorker, join,
    process: {env: {}, execArgv: [], once() {}, exitCode: 0}, console: {info() {}, error() {}},
    setTimeout(callback, ms) {
      timers.push(ms);
      if (exitDuringWait && ms === 1000) {
        // 故意给等待一个很长的实际期限；只有 exit 主动 wake 才能迅速结束测试。
        setImmediate(() => child.emit('exit', 7));
        return setTimeout(callback, 10000);
      }
      return setTimeout(callback, 0);
    }, clearTimeout});
  // 只移除模块装配/自动 main，公开测试引用；被测等待和状态转换逻辑保持原文件实现。
  source = source.replace(/^import .*;\n/gm, '').replace(/\nmain\(\)\.catch[\s\S]*$/, '\nglobalThis.runFixture = runWorker;');
  source = source.replace('currentExit = exit;', 'currentExit = exit; globalThis.observedExit = exit;');
  vm.runInContext(source, context);
  const runtime = {constants: {SystemMetadataKey: {MaintenanceMode: 'maintenance-mode'}, ExitCode: {AppRestart: 7}},
    /** Repository 只返回维护状态，不模拟任何数据库写入。 */
    SystemMetadataRepository: class {
      async get() {
        count++;
        if (count === checks) { subscriptions = context.observedExit.subscriptions || 0; child.emit('exit', 7); }
        return {isMaintenanceMode: false};
      }
    }};
  await context.runFixture(runtime, {});
  return {count, subscriptions, timers};
}

// 直接对照历史与修复源文件可复现旧缺陷；正式断言只约束当前源文件的有界等待行为。
test('steady worker does not accumulate exit promise subscriptions', async () => {
  const result = await exercise(fs.readFileSync(new URL('./microservices-supervisor.mjs', import.meta.url), 'utf8'));
  assert.equal(result.count, 250);
  assert.equal(result.subscriptions, 0);
  assert(result.timers.every(ms => ms === 1000));
});

test('worker exit wakes a pending maintenance timer immediately', {timeout: 500}, async () => {
  const source = fs.readFileSync(new URL('./microservices-supervisor.mjs', import.meta.url), 'utf8');
  const result = await exercise(source, 250, true);
  assert.equal(result.count, 1);
  assert.deepEqual(result.timers, [1000]);
});
