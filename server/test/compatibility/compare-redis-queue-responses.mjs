/** 对照API队列脚本权限拒绝、提交结果、通知和恢复；仅归一化已验证的本轮身份与时间。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { resolve } from 'node:path';

/** load 从path读取已清理的隔离收据；返回保留错误正文及状态的合同视图。
 * 时间戳必须先满足保留旧任务的不变量，才移除两轮绝对时钟差异。
 */
function load(path) {
  const summary = JSON.parse(fs.readFileSync(resolve(path, 'summary.json')));
  assert.equal(summary.kind, 'redis_queue_fault_http_evidence');
  assert.equal(summary.assertionsPassed, true);
  assert.equal(summary.cleanup.temporaryACLUserDeleted, true);
  assert.equal(summary.cleanup.configurationRestored, true);
  assert.equal(summary.cleanup.workerAndDependenciesNotRestarted, true);
  assert.equal(summary.observed.probe.evalDenied, true);
  assert.equal(summary.observed.probe.evalshaDenied, true);
  assert.equal(summary.observed.probe.publishAllowed, true);
  const records = JSON.parse(fs.readFileSync(resolve(path, 'http.json')));
  const asset = records.find(row => row.label === 'upload-owned').response.id;
  const observed = structuredClone(summary.observed);
  assert.equal(observed.cases[0].queueJob.timestamp, observed.originalJob.timestamp);
  assert.equal(observed.fixtureRemovedOldJob.timestamp, observed.originalJob.timestamp);
  for (const row of observed.retry.response) {
    assert.equal(row.id, asset);
    row.id = '<owned-asset>';
  }
  for (const row of observed.cases) {
    assert(row.permissionDenials > 0);
    delete row.permissionDenials;
    delete row.response.elapsedMs;
    delete row.queueJob.timestamp;
  }
  delete observed.originalJob.timestamp;
  delete observed.fixtureRemovedOldJob.timestamp;
  delete observed.recoveryJob.timestamp;
  return { summary, contract: observed };
}

const [sourcePath, candidatePath] = process.argv.slice(2);
assert(sourcePath?.startsWith('/') && candidatePath?.startsWith('/'));
assert.notEqual(resolve(sourcePath), resolve(candidatePath));
const source = load(sourcePath), candidate = load(candidatePath);
let failure;
try { assert.deepEqual(candidate.contract, source.contract); } catch (error) { failure = error.message; }
const comparison = {
  kind: 'redis_queue_fault_comparison',
  sourceRunID: source.summary.runID, candidateRunID: candidate.summary.runID,
  sourceImage: source.summary.apiImage, candidateImage: candidate.summary.apiImage,
  passed: !failure, failure, source: source.contract, candidate: candidate.contract,
  scope: 'EVAL/EVALSHA permission denial only; no TCP outage, Redis restart or storage fault claim.',
};
fs.writeFileSync(resolve(candidatePath, 'redis-queue-comparison.json'), JSON.stringify(comparison, null, 2));
console.log(JSON.stringify({ passed: comparison.passed, evidence: resolve(candidatePath, 'redis-queue-comparison.json') }));
assert.equal(comparison.passed, true, 'Queue fault contract differs');
