/** 对照真实 OCR HTTP 正文与独立模型输出；只绑定创建收据、识别行、行版本和服务器时间，不修改识别值或框坐标。 */
import assert from 'node:assert/strict';
import {readFileSync,writeFileSync} from 'node:fs';
import {resolve} from 'node:path';
const[leftDirectory,rightDirectory]=process.argv.slice(2);assert(leftDirectory?.startsWith('/')&&rightDirectory?.startsWith('/'));
/** read 从 directory/file 读取私有 JSON 证据，不访问原片、凭据或生产服务。 */
function read(directory,file){return JSON.parse(readFileSync(resolve(directory,file),'utf8'));}
const left=read(leftDirectory,'http.json'),right=read(rightDirectory,'http.json'),a=read(leftDirectory,'summary.json'),b=read(rightDirectory,'summary.json');assert(a.assertionsPassed&&b.assertionsPassed);
const symbols=new Map();
for(const row of left.filter(x=>x.status===201&&/^(user-create-|upload-|ocr-workflow-create|shared-album|key-create-)/.test(x.label))){const other=right.find(x=>x.label===row.label);assert(other,row.label);symbols.set(row.response.id,row.label);symbols.set(other.response.id,row.label);}
const original=left.find(x=>x.label==='ocr-original'),otherOriginal=right.find(x=>x.label==='ocr-original');assert.equal(original.response.length,otherOriginal.response.length);
for(const box of original.response){const match=otherOriginal.response.find(x=>x.text===box.text&&x.x1===box.x1&&x.y1===box.y1);assert(match,'Missing OCR recognition receipt');const key='ocr-'+box.text+'-'+box.x1+'-'+box.y1;symbols.set(box.id,key);symbols.set(match.id,key);}
const versions=new Map(),versionCounters=new Map();
for(const side of [left,right]){const counters=new Map();for(const row of side.filter(x=>Array.isArray(x.response)&&x.response.some(value=>value?.text&&value?.updateId))){for(const box of row.response){assert(symbols.has(box.id));assert.match(box.updateId,/^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);if(!versions.has(box.updateId)){const key=symbols.get(box.id),count=counters.get(key)??0;counters.set(key,count+1);versions.set(box.updateId,key+'-version-'+count);}}}for(const[key,count]of counters){if(versionCounters.has(key))assert.equal(count,versionCounters.get(key),'Different OCR version transition count');else versionCounters.set(key,count);}}
for(const row of left.filter(x=>x.label==='ocr-workflow-logs')){const other=right.find(x=>x.label===row.label);assert.equal(row.response.length,other.response.length);for(const log of row.response){const match=other.response.find(x=>x.result===log.result&&symbols.get(x.triggerDataId)===symbols.get(log.triggerDataId));assert(match);const key='workflow-log-'+symbols.get(log.triggerDataId);symbols.set(log.id,key);symbols.set(match.id,key);}}
/** normalize 保留真实文字、置信度、坐标、可见性、字段集合和列表顺序；value 只来自公开脱敏响应。 */
function normalize(value,key=''){
 if(['updatedAt','createdAt','at'].includes(key))return '<server-time>';
 if(key==='updateId'){assert(versions.has(value));return versions.get(value);}
 if(Array.isArray(value))return value.map(item=>normalize(item));
 if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,normalize(v,k)]));
 if(typeof value==='string')return symbols.get(value)??value.replaceAll(a.runID,'<run>').replaceAll(b.runID,'<run>');return value;
}
const selected=/^(ocr-original|ocr-blank|ocr-workflow-logs|foreign-denied|admin-no-bypass|uppercase-denied|missing-denied|album-member-ocr|ocr-edited|album-member-edited-ocr|ocr-restored|key-ocr-asset.read|locked-shared-album-ocr|locked-owner-ocr-denied|locked-album-ocr-denied|unlocked-owner-ocr|anonymous-ocr)$/;
const results=[];for(const row of left.filter(x=>selected.test(x.label))){const other=right.find(x=>x.label===row.label);assert(other,row.label);assert.equal(other.status,row.status,row.label);assert.deepEqual(normalize(other.response),normalize(row.response),row.label);results.push(row.label);}
assert.deepEqual(read(leftDirectory,'ml-oracle.json'),read(rightDirectory,'ml-oracle.json'));
const summary={kind:'selected_real_ocr_response_comparison',compared:results.length,ocrBoxes:original.response.length,realModelOracleEqual:true,passed:true,results,normalization:'Receipt-bound asset/recognition/log IDs, verified v7 row-version transitions and timestamps only; coordinates/scores/text unmodified, DTO/403 details excluded'};writeFileSync(resolve(rightDirectory,'comparison.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary));
