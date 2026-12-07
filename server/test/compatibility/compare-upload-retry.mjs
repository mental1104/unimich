/** 对照完成后响应丢失及并发上传的HTTP、计费、任务和文件合同；不把并发赢家序号当作协议保证。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import {resolve} from 'node:path';

/** load 读取path中的完整清理收据并验证动态字段，再返回跨栈可比视图。
 * 上传内容包含各轮ID，SHA只在各轮输入/下载之间核对，不能宣称两轮媒体字节相同。
 */
function load(path){
 const summary=JSON.parse(fs.readFileSync(resolve(path,'summary.json')));assert.equal(summary.kind,'upload_retry_http_evidence');assert.equal(summary.assertionsPassed,true);assert.equal(summary.failed,0);
 assert.equal(summary.cleanup.users,0);assert.equal(summary.cleanup.assets,0);assert.equal(summary.cleanup.originalFiles,0);assert.equal(summary.cleanup.temporaryProxyDeleted,true);assert.equal(summary.cleanup.allApplicationContainersUnchanged,true);
 const records=JSON.parse(fs.readFileSync(resolve(path,'http.json'))),owner=records.find(row=>row.label==='create-owner').response.id,v=summary.observed;
 assert(v.lost.networkError);assert(!('status'in v.lost));assert.equal(v.upstream.requests,1);assert.equal(v.upstream.upstreamCompleted,true);assert.equal(v.upstream.downstreamBytes,0);assert(v.upstream.upstreamBytes>0);
 const first=v.upstream.body.id,second=v.concurrent.find(row=>row.status===201).body.id;assert.notEqual(first,second);
 const ids=new Map([[first,'<lost-response-asset>'],[second,'<concurrent-asset>']]);
 /** response 将value的唯一上传ID替换为已验证角色，其他正文与状态保持不变。 */
 function response(value){assert(ids.has(value.body.id));return {status:value.status,body:{...value.body,id:ids.get(value.body.id)}};}
 assert.equal(v.concurrent.length,4);assert(v.concurrent.every(row=>row.body.id===second));
 const files=v.hashes.map(row=>{assert(ids.has(row.id));assert.equal(row.sha256,row.expectedSHA256);assert.match(row.sha256,/^[a-f0-9]{64}$/);return {id:ids.get(row.id),bytes:row.bytes,inputAndDownloadMatch:true};}).sort((a,b)=>a.id.localeCompare(b.id));assert.equal(files.length,2);
 assert.equal(v.quotaAfterRetry,files.find(row=>row.id==='<lost-response-asset>').bytes);assert.equal(v.finalQuota,files.reduce((sum,row)=>sum+row.bytes,0));
 assert.equal(v.noOrphanOriginalFiles,true);assert.deepEqual([...v.originalFiles].sort(),v.finalRows.map(row=>row.path).sort());
 const rows=v.finalRows.map(row=>{assert(ids.has(row.id));assert(row.path.startsWith('/data/upload/'+owner+'/')||row.path.startsWith('/data/library/'+owner+'/'));const {path:originalPath,...rest}=row;return {...rest,id:ids.get(row.id),originalPathIsOwned:true};}).sort((a,b)=>a.id.localeCompare(b.id));
 const concurrent=v.concurrent.map(response).sort((a,b)=>JSON.stringify(a).localeCompare(JSON.stringify(b)));
 return {summary,contract:{lostClientReceivedHTTP:false,upstream:{status:v.upstream.status,body:{...v.upstream.body,id:ids.get(first)}},retry:response(v.retry),concurrent,quotaAfterRetry:v.quotaAfterRetry,finalQuota:v.finalQuota,rows,files,noOrphanOriginalFiles:true}};
}
const[sourcePath,candidatePath]=process.argv.slice(2);assert(sourcePath?.startsWith('/')&&candidatePath?.startsWith('/'));assert.notEqual(resolve(sourcePath),resolve(candidatePath));const source=load(sourcePath),candidate=load(candidatePath);let failure;try{assert.deepEqual(candidate.contract,source.contract);}catch(error){failure=error.message;}
const comparison={kind:'upload_retry_comparison',passed:!failure,failure,sourceRunID:source.summary.runID,candidateRunID:candidate.summary.runID,sourceImage:source.summary.apiImage,candidateImage:candidate.summary.apiImage,source:source.contract,candidate:candidate.contract,normalization:['HTTP/SQL verified asset and owner IDs','opaque original paths independently checked against owned filesystem','four identical concurrent requests compared as a multiset; each raw request retained','per-run content SHA checked against its own input'],scope:'One completed-response loss, one retry, four simultaneous identical-content uploads in one account. No cross-account/global dedup, unfinished-upload cancellation, sustained load or storage fault claim.'};fs.writeFileSync(resolve(candidatePath,'upload-retry-comparison.json'),JSON.stringify(comparison,null,2));console.log(JSON.stringify({passed:comparison.passed,evidence:resolve(candidatePath,'upload-retry-comparison.json')}));assert.equal(comparison.passed,true,'Upload retry contract differs');
