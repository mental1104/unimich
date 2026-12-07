/** 比较真实引导操作响应与遥测；恢复密钥正文保持脱敏，其相等性由客户端在内存独立核验。 */
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';

const summaries=process.argv.slice(2).map(p=>JSON.parse(readFileSync(resolve(p),'utf8')));assert.equal(summaries.length,2);
for(const s of summaries){assert(s.assertionsPassed);assert.equal(s.failed,0);assert.deepEqual(s.cleanup,{originalConfigurationRestored:true,privateRecoveryFileRemoved:true,remainingUsers:0,remainingKeys:0,remainingCloudBackends:0,noJobsCreated:true});}
/** evidence 读取已脱敏协议/提供方记录，不读取私有恢复配置或登录凭据。 */
function evidence(s,file){return JSON.parse(readFileSync(resolve(s.evidence,file),'utf8'));}
const records=summaries.map(s=>evidence(s,'http.json'));assert.equal(records[0].length,records[1].length);let bodies=0,redactedKeyBodies=0;
for(let i=0;i<records[0].length;i++){
 const l=records[0][i],r=records[1][i];assert.equal(r.label,l.label);assert.equal(r.status,l.status);if(l.path!=='/api/futo-backups/debug/reset'&&l.path!=='/api/futo-backups/onboarding'&&!l.path.startsWith('/api/futo-backups/onboarding/'))continue;
 // 仅替换已由各端独立核对为本轮任务 UUID 的 restoreJobId，其余状态/权限/错误正文逐字段比较。
 assert.deepEqual(normalize(r.response),normalize(l.response),l.label);
 if(l.response?.recoveryKey==='<redacted>')redactedKeyBodies++;else bodies++;
}
/** normalize 只归一化已验证的随机恢复点身份，不删除错误、状态或布尔字段。 */
function normalize(value){if(value&&typeof value==='object'&&typeof value.restoreJobId==='string'){assert.match(value.restoreJobId,/^[a-f0-9-]{36}$/);return {...value,restoreJobId:'<owned-restore-point>'};}return value;}
const observations=summaries.map(s=>evidence(s,'observations.json'));assert.deepEqual(observations[1],observations[0]);assert.deepEqual(observations[0][0],{intentionallyAbortedHTTPRequests:1,acceptedSkipCompletedAfterDisconnect:true});const provider=summaries.map(s=>evidence(s,'provider.json'));assert.deepEqual(provider[1],provider[0]);assert.equal(provider[0].length,4);
console.log(JSON.stringify({referenceRun:summaries[0].runID,candidateRun:summaries[1].runID,requestsEach:records[0].length,fullPublicHTTPBodies:bodies,recoveryKeyBodiesRedactedAndIndependentlyVerified:redactedKeyBodies,exactProviderRequests:4,intentionallyAbortedHTTPRequestsEach:1,independentObservations:2,unverified:['Failed-startup/legacy import readiness, schedule execution, backup/restore jobs and cloud sessions','Crash equivalence for a missing configuration table; original unhandled telemetry rejection caused reference exit in a separate preserved run','Malformed legacy configuration corpus beyond selected fixtures and concurrent restore continuation','Unexpected transport retention branch exists but was not deliberately triggered in the final client']},null,2));
