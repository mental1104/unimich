/** 对照已完成的工作流 HTTP 正文；随机身份来自实际创建收据，日志按所属工作流、触发资产和结果绑定。 */
import assert from 'node:assert/strict';
import {readFileSync,writeFileSync} from 'node:fs';
import {resolve} from 'node:path';
const[leftDirectory,rightDirectory]=process.argv.slice(2);assert(leftDirectory?.startsWith('/')&&rightDirectory?.startsWith('/'));
/** read 从 directory/file 读取私有 JSON，不访问测试栈或原始凭据。 */
function read(directory,file){return JSON.parse(readFileSync(resolve(directory,file),'utf8'));}
const left=read(leftDirectory,'http.json'),right=read(rightDirectory,'http.json'),a=read(leftDirectory,'summary.json'),b=read(rightDirectory,'summary.json');assert(a.assertionsPassed&&b.assertionsPassed);
const symbols=new Map(),plugins=new Map();
const sourcePlugin=read(leftDirectory,'plugin-identity.json'),targetPlugin=read(rightDirectory,'plugin-identity.json');assert.equal(sourcePlugin.name,targetPlugin.name);plugins.set(sourcePlugin.id,sourcePlugin.name);plugins.set(targetPlugin.id,targetPlugin.name);
for(const row of left.filter(x=>x.status===201&&/^(create-|user-create-|key-create-|upload-|tag-create|key-workflow-create)/.test(x.label))){const other=right.find(x=>x.label===row.label);assert(other,row.label);symbols.set(row.response.id,row.label);symbols.set(other.response.id,row.label);}
// 日志 method 原服务输出插件 UUID；只按同一个公开方法的实际日志绑定插件，不任意抹除未识别 UUID。
for(const row of left.filter(x=>Array.isArray(x.response)&&x.response.some(v=>v?.result&&v?.at))){const other=right.find(x=>x.label===row.label);assert(other,row.label);assert.equal(row.response.length,other.response.length);for(const log of row.response){const match=other.response.find(x=>x.result===log.result&&symbols.get(x.triggerDataId)===symbols.get(log.triggerDataId));assert(match,'Missing matching worker log');const workflow=row.path.split('/')[3];assert(symbols.has(workflow));const key=symbols.get(workflow)+'-'+symbols.get(log.triggerDataId)+'-'+log.result;symbols.set(log.id,key);symbols.set(match.id,key);
 if(log.lastStep){assert(match.lastStep);const source=log.lastStep.method.split('#'),target=match.lastStep.method.split('#');assert.equal(source.length,2);assert.equal(target.length,2);assert.equal(source[1],target[1]);assert.match(source[0],/^[0-9a-f-]{36}$/);assert.match(target[0],/^[0-9a-f-]{36}$/);assert.equal(source[0],sourcePlugin.id);assert.equal(target[0],targetPlugin.id);}}}
/** normalize 保留步骤次序、配置、enabled/logging、运行结果、索引和资产归属；value 仅为脱敏公开响应。 */
function normalize(value,key=''){
 if(['createdAt','updatedAt','at'].includes(key))return '<server-time>';
 if(Array.isArray(value))return value.map(item=>normalize(item));
 if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,normalize(v,k)]));
 if(typeof value==='string'){if(key==='method'&&value.includes('#')){const [id,name]=value.split('#');if(plugins.has(id))return plugins.get(id)+'#'+name;}return symbols.get(value)??value.replaceAll(a.runID,'<run>').replaceAll(b.runID,'<run>');}return value;
}
const selected=/^(null-config-|triggers$|initial-empty$|create-|get-|share-|list-|search-|foreign-|uppercase-|before-noop|noop-update|patch-null|clear-null|logs-|replace-only|disable-logging|bad-update-name|deleted-read|delete-with|anonymous-)/;
const results=[];for(const row of left.filter(x=>selected.test(x.label))){const other=right.find(x=>x.label===row.label);assert(other,row.label);assert.equal(other.status,row.status,row.label);assert.deepEqual(normalize(other.response),normalize(row.response),row.label);results.push(row.label);}
const summary={kind:'selected_workflow_response_comparison',compared:results.length,passed:true,results,normalization:'Creation receipt IDs, semantic worker-log receipt IDs, core plugin UUID identity and server times; invalid DTO/403 details excluded'};writeFileSync(resolve(rightDirectory,'comparison.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary));
