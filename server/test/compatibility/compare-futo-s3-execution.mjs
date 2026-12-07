/** 比较两份已通过的S3执行summary.json；只归一化已核验身份/时间/快照，保留原不支持的管理接口错误。 */
import assert from 'node:assert/strict';import fs from 'node:fs';import {dirname}from'node:path';
const labels=['s3-create-original-error','anonymous-backup','completed-s3-backup','finished-s3-jobs'];
/** load 核验真实备份、独立恢复、指标、签名和配置恢复，返回完整稳定响应及文件摘要。 */
function load(path){
 assert(path?.startsWith('/'),'Absolute summary required');const summary=JSON.parse(fs.readFileSync(path,'utf8')),root=dirname(path);assert(summary.assertionsPassed&&!summary.failed&&!summary.failure);assert(summary.cleanup.rowsRemoved&&summary.cleanup.sourceAndRestoreRemoved&&summary.cleanup.cacheRemoved&&summary.cleanup.originalComposeRestored&&summary.cleanup.peersUnchanged);
 /** read 只读取本轮固定名称的JSON回执，不接受任意外部路径。 */
 const read=name=>JSON.parse(fs.readFileSync(root+'/'+name+'.json','utf8')),aliases=read('aliases'),records=read('http'),proof=read('proofs')[0],storage=read('storage');
 assert(proof.existingRepositoryFixture&&!proof.apiRepositoryCreationSupported&&proof.actualHTTPBackupComplete&&proof.independentSnapshotPresent&&proof.homeCredentialFileUsedDespiteInvalidParentAWS&&proof.metricsMatchIndependentTool&&proof.unsignedRequestRejected);assert.deepEqual(proof.restored,proof.expected);assert.equal(storage.filter(r=>!r.authenticated).length,1);assert(storage.some(r=>r.authenticated&&r.method==='PUT'&&r.payloadMode==='STREAMING-AWS4-HMAC-SHA256-PAYLOAD'));
 const ids=new Map([[aliases.backendID,'<backend>'],[aliases.repositoryID,'<repository>'],[aliases.remoteID,'<remote>'],...aliases.jobs.map((id,i)=>[id,'<job:'+i+'>'])]);
 /** normalize 仅替换本轮归属标识及真实日期/随机快照；不删除业务字段、错误、类型或数组顺序。 */
 function normalize(value,key=''){if(Array.isArray(value))return value.map(v=>normalize(v,key));if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,normalize(v,k)]));if(typeof value!=='string')return value;if(['queuedAt','start','end'].includes(key)){assert.match(value,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/);return '<actual-UTC-time>';}if(key==='snapshotId'){assert.match(value,/^[a-f0-9]{64}$/);return '<actual-snapshot>';}if(ids.has(value))return ids.get(value);let text=value.split(aliases.runID).join('<run>');for(const [id,label]of ids)text=text.split(id).join(label);return text;}
 const stable=labels.map(label=>{const r=records.find(v=>v.label===label);assert(r,'Missing stable HTTP response');return normalize({label:r.label,method:r.method,path:r.path,status:r.status,response:r.response});});
 return{summary,stable,restored:proof.restored,signedRequests:proof.signedRequests};
}
const source=load(process.argv[2]),candidate=load(process.argv[3]);assert.deepEqual(candidate.stable,source.stable);assert.deepEqual(candidate.restored,source.restored);
console.log(JSON.stringify({referenceRun:source.summary.runID,candidateRun:candidate.summary.runID,fullStableHTTPBodies:labels.length,actualBackupsEach:1,independentRestoredFilesEach:1,restoredBytes:source.restored.bytes,independentHashMatches:true,homeCredentialFileUsed:true,invalidParentAWSVariablesNotUsed:true,independentlyVerifiedSigV4Requests:[source.signedRequests,candidate.signedRequests],originalS3CreateRemainsUnsupported:true,unverified:['Real S3 provider/TLS/multipart/session-expiry/profile corpus','Full fault/concurrency/client and FUTO gate']},null,2));
