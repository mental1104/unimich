/** 对照统计/预检/任务专项的完整稳定正文和原队列收据；不把原 worker 终态归一化成入队成功。 */
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';
const [reference,candidate]=process.argv.slice(2).map(path=>JSON.parse(readFileSync(resolve(path),'utf8')));assert(reference.assertionsPassed&&candidate.assertionsPassed);

/** records 读取 summary 的原 HTTP 记录，不修改既有运行结果。 */
function records(summary){return JSON.parse(readFileSync(resolve(summary.evidence,'http.json'),'utf8'));}

/** normalize 仅替换本轮创建的用户/资产随机 ID；统计数字、错误、顺序与回收标记均原样保留。 */
function normalize(value,rows,summary){let text=JSON.stringify(value).replaceAll(summary.runID,'<run>');for(const row of rows.filter(item=>/^upload-\d$/.test(item.label)||/^create-(owner|other)$/.test(item.label)))if(row.response?.id)text=text.replaceAll(row.response.id,'<'+row.label+'>');return JSON.parse(text);}

const left=records(reference),right=records(candidate);assert.equal(left.length,right.length);let bodies=0;
for(const row of left.filter(item=>item.path.startsWith('/api/assets/statistics')||['/api/assets/bulk-upload-check','/api/assets/jobs'].includes(item.path))){const other=right.find(item=>item.label===row.label);assert(other,row.label);assert.equal(row.method,other.method,row.label);assert.equal(row.status,other.status,row.label);assert.deepEqual(normalize(row.response,left,reference),normalize(other.response,right,candidate),row.label);bodies++;}
const a=JSON.parse(readFileSync(resolve(reference.evidence,'jobs.json'),'utf8')),b=JSON.parse(readFileSync(resolve(candidate.evidence,'jobs.json'),'utf8'));assert.equal(a.length,3);assert.equal(b.length,3);let jobs=0;
for(const receipt of a){const other=b.find(item=>item.name===receipt.name);assert(other);assert.equal(receipt.queue,other.queue);assert.equal(receipt.task,other.task);assert.deepEqual(receipt.ledgerBefore,other.ledgerBefore,receipt.name+' before');assert.deepEqual(receipt.ledgerAfter,other.ledgerAfter,receipt.name+' after');assert.equal(receipt.jobs.length,other.jobs.length);for(let i=0;i<receipt.jobs.length;i++){const row=receipt.jobs[i],peer=other.jobs[i];assert.equal(row.name,peer.name);assert.deepEqual(normalize(row.data,left,reference),normalize(peer.data,right,candidate));for(const key of ['attempts','priority','backoff'])assert.deepEqual(row.opts[key],peer.opts[key],receipt.name+' '+key);jobs++;}}
for(const summary of [reference,candidate]){assert.equal(summary.cleanup.remainingUsers,0);assert.equal(summary.cleanup.remainingAssets,0);assert.equal(summary.cleanup.remainingKeys,0);assert.equal(summary.cleanup.queuesRestored,true);assert(summary.protocolEvidence[0].actualOriginalWorkerCompletion);assert(summary.protocolEvidence[0].originalBytesUnchanged);}
console.log(JSON.stringify({referenceRun:reference.runID,candidateRun:candidate.runID,fullJSONBodies:bodies,queueRequests:a.length,exactJobPayloadsAndSelectedOptions:jobs,ledgerSnapshotsCompared:6,realOriginalWorkerCompleted:true,perRunOriginalBytesVerified:true,normalization:['Only synthetic user/asset identifiers and runID','Generated queue IDs are not compared; counts, payloads, options and real ledger states are compared'],unverified:['Configured iPhone backup lookup has SQL implementation and pure configuration reference tests, dedicated HTTP fixture remains pending','Real retained failed metadata job recovery, video metadata priority 2, concurrency and queue dispatch faults remain pending','Only synthetic JPEG statistics have nonzero counts; full format and client corpus remain open']},null,2));
