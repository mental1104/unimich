/** 对照独立运行中可确定的 JSONL 业务帧，保留字段、类型、日期、null、顺序和确认类型，归一化本轮随机值。 */
import assert from 'node:assert/strict';
import {readFileSync,writeFileSync} from 'node:fs';
import {resolve} from 'node:path';
const [referencePath,candidatePath]=process.argv.slice(2);assert(referencePath?.startsWith('/')&&candidatePath?.startsWith('/'));assert.notEqual(resolve(referencePath),resolve(candidatePath));
const read=(path,file)=>JSON.parse(readFileSync(resolve(path,file)));const leftSummary=read(referencePath,'summary.json'),rightSummary=read(candidatePath,'summary.json');assert.equal(leftSummary.assertionsPassed,true);assert.equal(rightSummary.assertionsPassed,true);const left=read(referencePath,'http.json'),right=read(candidatePath,'http.json');

/** identityMap 将 records 中本轮 HTTP 创建的账号/资产映射到固定标签；不会从数据库推测身份。 */
function identityMap(records){const result=new Map();for(const record of records){if(record.status===201&&(record.label.startsWith('create-')||record.label.startsWith('sync-upload-')))result.set(record.response.id,record.label);}return result;}

/** normalize 只归一化 value 中明确的跨运行随机字段，ids 限定已知身份；key 用于识别字段语义。
 * 时间线日期、EXIF 毫秒、空指纹和可见性保留；确认位置的有效性和重放由 HTTP 客户端独立比对数据库。
 */
function normalize(value,ids,key=''){
 if(value===null)return null;if(Array.isArray(value))return value.map(item=>normalize(item,ids,key));if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([name,item])=>[name,normalize(item,ids,name)]));
 if(typeof value!=='string')return value;
 if(ids.has(value))return ids.get(value);
 if(['createdAt','profileChangedAt'].includes(key)){assert(Number.isFinite(Date.parse(value)));return '<'+key+'>';}
 if(key==='deletedAt'){assert(Number.isFinite(Date.parse(value)));return '<deletedAt>';}
 if(key==='checksum')return value===''?'':'<content-checksum>';
 if(key==='libraryId'){assert.match(value,/^[0-9a-f-]{36}$/i);return '<fixture-library>';}
 if(key==='email')return value.replace(/sync1970-[0-9]+-[0-9a-f]+/g,'<run>');
 if(key==='ack'){if(value==='SyncResetV1|reset')return value;const [type,id]=value.split('|');assert.match(id,/^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i);return type+'|<database-cursor>';}
 return value;
}

const selected=['sync-auth-versions','sync-auth-pin','sync-incremental','sync-unacked-delta','sync-delta-acknowledged','sync-client-checksum','sync-offline-original-checksum','sync-empty-client-checksum','sync-permanent-delete-audit','sync-delete-acknowledged','sync-pending-reset','sync-pending-repeat','sync-expired-checkpoint'];
const leftIDs=identityMap(left),rightIDs=identityMap(right),comparisons=[];
for(const label of selected){const a=left.find(r=>r.label===label),b=right.find(r=>r.label===label);assert(a&&b,label+' missing');try{assert.equal(a.status,b.status);assert.equal(a.contentType,b.contentType);assert.equal(a.cacheControl,b.cacheControl);assert.deepEqual(normalize(a.frames,leftIDs),normalize(b.frames,rightIDs));comparisons.push({label,result:'passed'});}catch(error){comparisons.push({label,result:'failed',message:error.message});}}
const summary={kind:'partial_sync_body_comparison',referenceRunID:leftSummary.runID,candidateRunID:rightSummary.runID,referenceImage:leftSummary.apiImage,candidateImage:rightSummary.apiImage,compared:comparisons.length,failed:comparisons.filter(c=>c.result==='failed').length,normalization:['HTTP-created random identities','UUIDv7 cursor values verified independently against database','creation/profile/deletion timestamps','nonempty per-run content fingerprints','generated email prefixes and fixture library identity'],scope:'Selected deterministic JSONL bodies/headers only; initial/batch order by independent random UUIDs, full public-user history, errors, all entities and entire sync protocol remain outside this comparison',comparisons};writeFileSync(resolve(candidatePath,'sync-response-comparison.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify({compared:summary.compared,failed:summary.failed,evidence:resolve(candidatePath,'sync-response-comparison.json')}));assert.equal(summary.failed,0);
