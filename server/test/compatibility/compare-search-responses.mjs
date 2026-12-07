/** 比较两次独立搜索运行的成功响应；仅归一化本轮随机身份、路径、内容指纹和创建时间，保留业务字段。 */
import assert from 'node:assert/strict';
import {readFileSync,writeFileSync} from 'node:fs';
import {resolve} from 'node:path';

const [referencePath,candidatePath]=process.argv.slice(2);
assert(referencePath?.startsWith('/')&&candidatePath?.startsWith('/'),'Absolute evidence paths are required');
assert.notEqual(resolve(referencePath),resolve(candidatePath));
const reference=JSON.parse(readFileSync(resolve(referencePath,'summary.json')));
const candidate=JSON.parse(readFileSync(resolve(candidatePath,'summary.json')));
assert.equal(reference.assertionsPassed,true);assert.equal(candidate.assertionsPassed,true);
const left=JSON.parse(readFileSync(resolve(referencePath,'http.json')));
const right=JSON.parse(readFileSync(resolve(candidatePath,'http.json')));
assert.equal(left.length,right.length);

/** assetNames 从 records 的所有成功搜索中提取本轮 ID→唯一合成文件名，不能用于真实生产数据。 */
function assetNames(records){const names=new Map();for(const record of records){if(record.path==='/api/search/metadata'&&record.status===200){for(const item of record.response.assets.items){assert.equal(typeof item.originalFileName,'string');const prior=names.get(item.id);assert(!prior||prior===item.originalFileName);names.set(item.id,item.originalFileName);}}}return names;}

/** normalizeAsset 归一化 item 的跨运行随机值，names 限定本轮合成身份；时间线日期、可见性、EXIF 和隐私字段保留。
 * 数组顺序在本比较器按名字统一；分页/排序规则由原 HTTP 客户端分别对本轮 UUID 做独立断言。
 */
function normalizeAsset(item,names){
 const result=structuredClone(item);assert(names.has(item.id));result.id=names.get(item.id);
 for(const key of ['ownerId','createdAt','updatedAt','checksum','originalPath']){assert.equal(typeof result[key],'string');result[key]=`<${key}>`;}
 if(result.livePhotoVideoId!==null){assert(names.has(result.livePhotoVideoId));result.livePhotoVideoId=names.get(result.livePhotoVideoId);}
 if(result.stack){assert(names.has(result.stack.primaryAssetId));result.stack.id='<stack-id>';result.stack.primaryAssetId=names.get(result.stack.primaryAssetId);}
 for(const person of result.people){assert.equal(typeof person.id,'string');assert.equal(typeof person.updatedAt,'string');person.id='<person-id:'+person.name+'>';person.updatedAt='<updatedAt>';}
 result.people.sort((a,b)=>a.id.localeCompare(b.id));return result;
}

/** normalizeResponse 对 body 的实际资产做最小归一化，保留 JSON 字段存在性、null、facets 和所有分页值。 */
function normalizeResponse(body,names){const result=structuredClone(body);result.assets.items=result.assets.items.map(item=>normalizeAsset(item,names)).sort((a,b)=>a.id.localeCompare(b.id));return result;}

const leftNames=assetNames(left),rightNames=assetNames(right);const comparisons=[];
for(let i=0;i<left.length;i++){
 assert.equal(left[i].label,right[i].label);assert.equal(left[i].method,right[i].method);assert.equal(left[i].status,right[i].status);
 // 只比较新形状的晚期响应，避免把异步缩略图尚未完成的早期状态误认为确定性协议差异。
 if(!left[i].label.startsWith('search-v3-')||left[i].path!=='/api/search/metadata'||left[i].status!==200)continue;
 const envelopeOnly=['search-v3-cursor-one','search-v3-cursor-two','search-v3-numeric-page','search-v3-cursor-permissive'].includes(left[i].label);
 try{const x=normalizeResponse(left[i].response,leftNames),y=normalizeResponse(right[i].response,rightNames);if(envelopeOnly){assert.equal(x.assets.items.length,y.assets.items.length);x.assets.items=[];y.assets.items=[];}assert.deepEqual(x,y);comparisons.push({label:left[i].label,result:'passed',mode:envelopeOnly?'page-envelope-only':'full-normalized-body'});}
 catch(error){comparisons.push({label:left[i].label,result:'failed',message:error.message});}
}
const summary={kind:'partial_search_response_comparison',referenceRunID:reference.runID,candidateRunID:candidate.runID,referenceImage:reference.apiImage,candidateImage:candidate.apiImage,compared:comparisons.length,failed:comparisons.filter(c=>c.result==='failed').length,normalization:['asset/owner/person/stack random identities','originalPath opaque value','checksum differs with per-run SVG metadata','createdAt/updatedAt differ per run','item ordering checked independently by HTTP tests','four partial pages compare envelopes only: per-run random UUIDs select different assets; full result sets are compared separately'],scope:'Successful late structured search response bodies only; error details, early asynchronous state, full field combinations and entire endpoint are not accepted',comparisons};
writeFileSync(resolve(candidatePath,'search-response-comparison.json'),JSON.stringify(summary,null,2));
console.log(JSON.stringify({compared:summary.compared,failed:summary.failed,evidence:resolve(candidatePath,'search-response-comparison.json')}));
assert(summary.compared>0);assert.equal(summary.failed,0,'Structured search response comparison failed');
