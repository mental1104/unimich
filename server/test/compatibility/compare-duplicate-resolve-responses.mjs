/** 对照重复组成功正文与资源访问错误，保留字段/null/日期格式以及裸资产全部非随机内容。 */
import assert from 'node:assert/strict';
import {readFileSync,writeFileSync} from 'node:fs';
import {resolve} from 'node:path';
const [reference,candidate]=process.argv.slice(2);assert(reference?.startsWith('/')&&candidate?.startsWith('/'));assert.notEqual(resolve(reference),resolve(candidate));
/** load 读取 path 下已完成且断言通过的 HTTP 专项，拒绝只有状态成功的中断运行。 */
function load(path){const summary=JSON.parse(readFileSync(resolve(path,'summary.json')));assert.equal(summary.kind,'partial_duplicate_resolve_http_evidence');assert.equal(summary.assertionsPassed,true);return {summary,records:JSON.parse(readFileSync(resolve(path,'http.json')))};}
/** normalize 递归处理 value 的随机 ID、创建/更新时间及文件分片；固定业务日期、校验和、尺寸、可见性保留。
 * runID 是本轮唯一前缀，key 为当前字段；日期格式不同会保留不同占位，不能掩盖精度/偏移形状差异。
 */
function normalize(value,runID,key=''){if(Array.isArray(value))return value.map(x=>normalize(x,runID));if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,normalize(v,runID,k)]));if(typeof value!=='string')return value;if(['createdAt','updatedAt','profileChangedAt','lastModifiedAssetTimestamp','queuedAt','startedAt','completedAt','failedAt'].includes(key)){if(value.endsWith('Z')){assert.match(value,/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$/);return '<js-ms>';}assert.match(value,/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,6})?\+00:00$/);return '<pg-json-time>';}
 const text=value.replaceAll(runID,'<run>').replace(/[a-f\d]{8}-[a-f\d]{4}-[a-f\d]{4}-[a-f\d]{4}-[a-f\d]{12}/gi,'<uuid>');if(key==='originalPath'){assert.match(text,/^\/data\/upload\/<uuid>\/[a-f\d]{2}\/[a-f\d]{2}\/<uuid>\.svg$/);return text.replace(/\/[a-f\d]{2}\/[a-f\d]{2}\//,'/<shard>/<shard>/');}return text;}
const a=load(reference),b=load(candidate),comparisons=[];assert.equal(a.records.length,b.records.length);
for(let i=0;i<a.records.length;i++){const x=a.records[i],y=b.records[i];assert.equal(x.label,y.label);assert.equal(x.method,y.method);assert.equal(normalize(x.path,a.summary.runID),normalize(y.path,b.summary.runID));assert.equal(x.status,y.status);if((!x.path.startsWith('/api/duplicates')&&x.label!=='resolve-keeper-detail'&&!x.label.startsWith('resolve-album-'))||x.label.startsWith('invalid-'))continue;try{let left=normalize(x.response,a.summary.runID),right=normalize(y.response,b.summary.runID);assert.deepEqual(left,right);comparisons.push({label:x.label,result:'passed'});}catch(e){comparisons.push({label:x.label,result:'failed',message:e.message});}}
// 两端 HTTP 正文相同不能掩盖源清理语句的跨账号副作用；单独验证并公开这项有意差异。
const sourceSideEffect=a.summary.protocolEvidence.find(x=>x.kind==='intentional_reference_side_effect_difference');
const candidateSideEffect=b.summary.protocolEvidence.find(x=>x.kind==='intentional_reference_side_effect_difference');
assert.equal(sourceSideEffect?.observedOtherOwnerGroupRows,0);
assert.equal(candidateSideEffect?.observedOtherOwnerGroupRows,2);
assert.equal(candidateSideEffect?.ownerScopedCandidateRequired,true);
// 协议帧独立保存，客户端已按真实本轮 ID 断言接收者及数组内容；这里再比较完整选定帧形状。
const referenceFrames=JSON.parse(readFileSync(resolve(reference,'resolve-socket-frames.json')));
const candidateFrames=JSON.parse(readFileSync(resolve(candidate,'resolve-socket-frames.json')));
assert.deepEqual(normalize(referenceFrames,a.summary.runID),normalize(candidateFrames,b.summary.runID));
const result={socketFramesCompared:candidateFrames.length,knownSideEffectDifference:{referenceOtherOwnerRows:0,candidateOtherOwnerRows:2,intentional:true,fullParity:false},kind:'partial_duplicate_resolve_response_comparison',referenceRunID:a.summary.runID,candidateRunID:b.summary.runID,referenceImage:a.summary.apiImage,candidateImage:b.summary.apiImage,compared:comparisons.length,failed:comparisons.filter(x=>x.result==='failed').length,normalization:['Random UUID/run prefix, validated creation/update/profile/album-last-modified/worker lifecycle timestamp values retaining JS/PG format class, upload UUID-derived shards'],scope:'Selected duplicate list/dismiss DTOs and resource permission errors only; fixed business dates/checksums retained. Owner-scoped singleton cleanup deliberately differs from reference side effects. Full DTO errors, stack/concurrency/fault boundaries and full parity remain open. Successful merge, keeper detail, album projections and worker sidecar are included.',comparisons};writeFileSync(resolve(candidate,'duplicate-resolve-response-comparison.json'),JSON.stringify(result,null,2));console.log(JSON.stringify({compared:result.compared,failed:result.failed}));assert(result.compared>0);assert.equal(result.failed,0,'Duplicate response comparison failed');
