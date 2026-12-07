/** 对照两个已通过的云端协议替身运行；输入summary.json绝对路径，输出完整稳定正文比较，不比较随机加密字节。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import {dirname,resolve} from 'node:path';
const labels=['create-cloud-repository','completed-cloud-backup','finished-cloud-job-list'];
/** load 读取完整回执并核对独立恢复/统计/代理证据；只有本轮UUID、时间和快照随机ID允许归一化。 */
function load(path){
 assert(path?.startsWith('/'),'Absolute summary path required');
 const summary=JSON.parse(fs.readFileSync(path,'utf8')),root=dirname(resolve(path));
 assert(summary.assertionsPassed&&!summary.failed&&!summary.failure);assert(summary.cleanup.rowsRemoved&&summary.cleanup.sourceAndRestoreRemoved&&summary.cleanup.cacheRemoved);
 const aliases=JSON.parse(fs.readFileSync(root+'/aliases.json','utf8')),records=JSON.parse(fs.readFileSync(root+'/http.json','utf8')),proofs=JSON.parse(fs.readFileSync(root+'/proofs.json','utf8'));
 assert.equal(proofs.length,1);const proof=proofs[0];assert(proof.actualHTTPBackupComplete&&proof.independentSnapshotPresent&&proof.metricsMatchIndependentTool);assert.equal(proof.nativeProxyProcesses,1);assert.deepEqual(proof.restored,proof.expected);
 const ids=new Map([[aliases.backendID,'<backend>'],[aliases.remoteID,'<remote>'],[aliases.repositoryID,'<repository>'],...aliases.jobs.map((id,i)=>[id,'<job:'+i+'>'])]);
 /** normalize 保留字段存在性/类型/数组顺序，仅替换已验证归属的身份、合成根和实际UTC时间。 */
 function normalize(value,key=''){
  if(Array.isArray(value))return value.map(item=>normalize(item,key));
  if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,normalize(v,k)]));
  if(typeof value!=='string')return value;
  if(['queuedAt','start','end'].includes(key)){assert.match(value,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/);return '<actual-UTC-time>';}
  if(key==='snapshotId'){assert.match(value,/^[a-f0-9]{64}$/);return '<actual-snapshot>';}
  if(ids.has(value))return ids.get(value);
  let text=value.split(aliases.runID).join('<run>');for(const [id,label]of ids)text=text.split(id).join(label);return text;
 }
 const stable=labels.map(label=>{const record=records.find(r=>r.label===label);assert(record,'Missing stable response');return normalize({label:record.label,method:record.method,path:record.path,status:record.status,response:record.response});});
 return{summary,stable,restored:proof.restored,encryptedObjects:proof.encryptedObjects};
}
const reference=load(process.argv[2]),candidate=load(process.argv[3]);
assert.deepEqual(candidate.stable,reference.stable);assert.deepEqual(candidate.restored,reference.restored);
console.log(JSON.stringify({referenceRun:reference.summary.runID,candidateRun:candidate.summary.runID,fullStableHTTPBodies:labels.length,independentRestoredFilesEach:1,independentHashMatches:true,nativeProxyProcessesEach:1,metricsIndependentlyVerifiedEach:true,normalization:['owned UUIDs and run root','actual lifecycle UTC timestamps','actual random snapshot ID'],unverified:['Real cloud account/TLS/expiry/failure/throttling timing','S3 credentials/execution','Multi-instance lifecycle and complete FUTO gate']},null,2));
