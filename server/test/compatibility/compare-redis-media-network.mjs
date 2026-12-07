/** 对照上传/临时账号删除在Redis断连后的HTTP、真实任务及数据终态，保留失败与清理恢复的区别。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import {resolve} from 'node:path';

/** load 从path加载原始证据；allowRecoveredFailure只允许读取已独立清理的修复前失败，不能用于候选通过。
 * 返回严格协议/任务视图，身份来自本轮HTTP和只读SQL；实际文件摘要必须与本轮输入一致。
 */
function load(path,allowRecoveredFailure=false){
 const summary=JSON.parse(fs.readFileSync(resolve(path,'summary.json')));assert.equal(summary.kind,'redis_media_network_fault_http_evidence');
 if(summary.assertionsPassed){assert.equal(summary.cleanup.configurationRestored,true);assert.equal(summary.cleanup.temporaryProxyDeleted,true);assert.equal(summary.cleanup.workerAndDependenciesNotRestarted,true);}
 else {assert(allowRecoveredFailure,'Candidate fixture did not finish');const recovery=JSON.parse(fs.readFileSync(resolve(path,'fixture-recovery.json')));assert.equal(recovery.ownedHTTPUserVerified,true);assert.equal(recovery.users,0);assert.equal(recovery.assets,0);}
 const records=JSON.parse(fs.readFileSync(resolve(path,'http.json'))),owner=records.find(row=>row.label==='create-owner').response,observed=structuredClone(summary.observed);
 const warm=records.find(row=>row.label==='upload-owned').response.id;assert.equal(observed.warmAssetID,warm);
 const ids=new Map([[warm,'<warm-asset>'],[observed.uploadAssetID,'<uploaded-asset>']]);
 /** rows 仅按合成文件名排序SQL集合；每个资产身份必须属于这轮上传，不隐藏状态/次数/尺寸差异。 */
 function rows(value){return value.map(row=>{assert(ids.has(row.id));return {...row,id:ids.get(row.id)};}).sort((a,b)=>a.name.localeCompare(b.name));}
 /** body 归一化本轮动态身份/时间；保留删除结果其他字段，已创建账号的基本字段必须严格匹配。 */
 function body(value){if(value?.id===observed.uploadAssetID)return {...value,id:'<uploaded-asset>'};if(value?.id!==owner.id)return value;
   assert.equal(value.name,owner.name);assert.equal(value.email,owner.email);assert.equal(value.clusterGroupId,owner.clusterGroupId);assert.equal(value.avatarColor,owner.avatarColor);
   assert.equal(value.createdAt,owner.createdAt);assert.equal(value.profileChangedAt,owner.profileChangedAt);
   assert(Date.parse(value.deletedAt)>=Date.parse(value.createdAt));assert(Date.parse(value.updatedAt)>=Date.parse(value.deletedAt));
   const normalized={...value,id:'<owner>',name:'<fixture-name>',email:'<fixture-email>',clusterGroupId:'<owner-cluster>'};
   for(const key of ['profileChangedAt','createdAt','deletedAt','updatedAt'])if(normalized[key]!==null){assert.match(normalized[key],/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/);normalized[key]='<timestamp>';}
   return normalized;
 }
 const cases=observed.cases.map(row=>{assert.equal(row.during.proxy.blocked,true);assert(row.during.proxy.dropped>0);assert(row.during.proxy.rejected>0);const response={...row.response,body:body(row.response.body)};delete response.elapsedMs;return {label:row.label,response,during:{requestSettled:row.during.requestSettled,rows:rows(row.during.rows)},after:Array.isArray(row.after)?rows(row.after):row.after};});
 const files=observed.mediaHashes.map(row=>{assert(ids.has(row.id));assert.equal(row.sha256,row.expectedSHA256);assert.match(row.sha256,/^[a-f0-9]{64}$/);return {id:ids.get(row.id),bytes:row.bytes,originalBytesPreserved:true};}).sort((a,b)=>a.id.localeCompare(b.id));assert.equal(files.length,2);
 return {summary,contract:{cases,files}};
}
const [sourcePath,candidatePath,mode]=process.argv.slice(2);assert(sourcePath?.startsWith('/')&&candidatePath?.startsWith('/'));assert.notEqual(resolve(sourcePath),resolve(candidatePath));assert(!mode||mode==='--before');
const source=load(sourcePath),candidate=load(candidatePath,mode==='--before');let failure;try{assert.deepEqual(candidate.contract,source.contract);}catch(error){failure=error.message;}
const result={kind:'redis_media_network_comparison',passed:!failure,failure,sourceRunID:source.summary.runID,candidateRunID:candidate.summary.runID,sourceImage:source.summary.apiImage,candidateImage:candidate.summary.apiImage,source:source.contract,candidate:candidate.contract,scope:'Configured one-second TCP denial only. File SHA256 verified within each run; synthetic run-dependent bytes not claimed equal across runs. No sustained outage/reply-loss/disk/concurrency claim.'};
fs.writeFileSync(resolve(candidatePath,'redis-media-network-comparison.json'),JSON.stringify(result,null,2));console.log(JSON.stringify({passed:result.passed,evidence:resolve(candidatePath,'redis-media-network-comparison.json')}));assert.equal(result.passed,true,'Redis media network contract differs');
