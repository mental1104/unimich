/** 对照透明TCP断连时的HTTP、持久化、事件及恢复，不归一化错误状态或丢失任务。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { resolve } from 'node:path';

/** load 读取path处已清理收据，返回身份归一化后的实际合同及原镜像身份。
 * 只替换已由HTTP上传核对的资产ID，绝对时间转为相对本轮旧任务的类别；原始计时保留在收据中。
 */
function load(path) {
  const summary=JSON.parse(fs.readFileSync(resolve(path,'summary.json')));
  assert.equal(summary.kind,'redis_network_fault_http_evidence');assert.equal(summary.assertionsPassed,true);
  assert.equal(summary.cleanup.configurationRestored,true);assert.equal(summary.cleanup.temporaryProxyDeleted,true);assert.equal(summary.cleanup.workerAndDependenciesNotRestarted,true);
  const records=JSON.parse(fs.readFileSync(resolve(path,'http.json'))),asset=records.find(row=>row.label==='upload-owned').response.id;
  const observed=structuredClone(summary.observed),originalTime=observed.originalJob.timestamp;
  /** response 仅替换value中的本轮资产身份，保留成功/duplicate等业务字段和每项顺序。 */
  function response(value){if(Array.isArray(value))for(const row of value){assert.equal(row.id,asset);row.id='<owned-asset>';}return value;}
  /** job 把value的有效时间改为旧任务/新任务类别；不隐藏任务缺失、类型、状态或延迟差异。 */
  function job(value){if(value.exists){assert(Number.isSafeInteger(value.timestamp));assert(value.timestamp>=originalTime);value.timestamp=value.timestamp===originalTime?'original':'replacement';}return value;}
  for(const row of observed.cases){
    assert(row.during.proxy.blocked);assert(row.during.proxy.rejected>0);assert(row.during.proxy.dropped>0);assert(!row.proxyAfter.blocked);assert(row.proxyAfter.forwardedBytes>row.during.proxy.forwardedBytes);
    response(row.response.body);delete row.response.elapsedMs;
    job(row.during.queueJob);job(row.queueJob);delete row.during.proxy;delete row.proxyAfter;
  }
  response(observed.retry.response);job(observed.retry.queueJob);job(observed.originalJob);job(observed.fixtureRemovedOldJob);job(observed.recoveryJob);
  return {summary,contract:observed};
}
const [sourcePath,candidatePath]=process.argv.slice(2);assert(sourcePath?.startsWith('/')&&candidatePath?.startsWith('/'));assert.notEqual(resolve(sourcePath),resolve(candidatePath));
const source=load(sourcePath),candidate=load(candidatePath);let failure;
try{assert.deepEqual(candidate.contract,source.contract);}catch(error){failure=error.message;}
const result={kind:'redis_network_comparison',passed:!failure,failure,sourceRunID:source.summary.runID,candidateRunID:candidate.summary.runID,sourceImage:source.summary.apiImage,candidateImage:candidate.summary.apiImage,source:source.contract,candidate:candidate.contract,scope:'One-second API-only TCP reset/reconnect denial. Timing jitter retained separately; not full Redis restart, sustained outage, accepted-command reply loss or concurrency proof.'};
fs.writeFileSync(resolve(candidatePath,'redis-network-comparison.json'),JSON.stringify(result,null,2));console.log(JSON.stringify({passed:result.passed,evidence:resolve(candidatePath,'redis-network-comparison.json')}));assert.equal(result.passed,true,'Redis network contract differs');
