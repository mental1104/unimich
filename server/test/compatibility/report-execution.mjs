/** 把一轮真实 HTTP 证据投影到完整矩阵；部分分支通过始终不升级成完整合同通过。 */
import assert from 'node:assert/strict';
import { readFileSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../..');
const [directory, destination] = process.argv.slice(2);
if (!directory || !destination) throw new Error('Usage: node report-execution.mjs /run-evidence /output.json');
const summary = JSON.parse(readFileSync(resolve(directory, 'summary.json'), 'utf8'));
const records = JSON.parse(readFileSync(resolve(directory, 'http.json'), 'utf8'));
const matrix = JSON.parse(readFileSync(resolve(root, 'docs/go-api-compatibility/matrix.json'), 'utf8'));
const contracts = [...matrix.operations, ...matrix.alternateModeOperations];
assert.equal(records.length, summary.requests);
assert.equal(records.filter((item) => item.result === 'passed').length, summary.passed);
assert.equal(records.filter((item) => item.result === 'failed').length, summary.failed);
assert(records.every((record) => contracts.some((item) => item.contractId === record.contractId)));

/** @param operation 矩阵中的一个正常或维护模式合同。@returns 仅记录本轮观察到的用例和失败，不推断未执行分支。 */
function coverage(operation) {
  const cases = records.filter((item) => item.contractId === operation.contractId);
  const failed = cases.filter((item) => item.result === 'failed');
  return {
    contractId: operation.contractId,
    scenarioId: operation.scenarioId,
    status: !cases.length ? 'not_exercised' : failed.length ? 'partial_failed' : 'partial_passed',
    fullyAccepted: false,
    cases: cases.map((item) => ({
      suite: item.suite,
      label: item.label,
      expectedStatus: item.expectedStatus,
      observedStatus: item.response?.status ?? null,
      result: item.result,
    })),
  };
}

const operations = contracts.map(coverage);
const result = {
  kind: 'partial_execution_evidence',
  runId: summary.runId,
  apiImage: summary.apiImage,
  inventoryRevision: matrix.baseline.revision,
  requests: summary.requests,
  passed: summary.passed,
  failed: summary.failed,
  suiteFailures: summary.failures,
  overallPassed: summary.failed === 0 && summary.failures.length === 0,
  protocolEvidence: summary.protocolEvidence || {},
  totalContracts: contracts.length,
  partialPassedContracts: operations.filter((item) => item.status === 'partial_passed').length,
  partialFailedContracts: operations.filter((item) => item.status === 'partial_failed').length,
  notExercisedContracts: operations.filter((item) => item.status === 'not_exercised').length,
  fullyAcceptedContracts: 0,
  candidateVerifiedContracts: 0,
  cleanupDatabase: JSON.parse(readFileSync(resolve(directory, 'cleanup-database.json'), 'utf8')),
  cleanupFiles: JSON.parse(readFileSync(resolve(directory, 'cleanup-files.json'), 'utf8')),
  operations,
};
writeFileSync(resolve(destination), JSON.stringify(result, null, 2) + '\n');
console.log(
  JSON.stringify({
    runId: result.runId,
    requests: result.requests,
    passed: result.passed,
    failed: result.failed,
    overallPassed: result.overallPassed,
    partialPassed: result.partialPassedContracts,
    partialFailed: result.partialFailedContracts,
    notExercised: result.notExercisedContracts,
    fullyAccepted: 0,
  }),
);
