/** 对照原插件目录、完整 Schema、模板及真实模板执行日志；只绑定公开收据 ID 和服务器时间，不删减方法或配置字段。 */
import assert from 'node:assert/strict';
import {readFileSync,writeFileSync} from 'node:fs';
import {resolve} from 'node:path';
const[leftDirectory,rightDirectory]=process.argv.slice(2);assert(leftDirectory?.startsWith('/')&&rightDirectory?.startsWith('/'));
/** read 从 directory/file 读取私有脱敏证据，不调用业务 API 或生产服务。 */
function read(directory,file){return JSON.parse(readFileSync(resolve(directory,file),'utf8'));}
const left=read(leftDirectory,'http.json'),right=read(rightDirectory,'http.json'),a=read(leftDirectory,'summary.json'),b=read(rightDirectory,'summary.json');assert(a.assertionsPassed&&b.assertionsPassed);
const symbols=new Map();
const plugins=left.find(x=>x.label==='plugins-list'),otherPlugins=right.find(x=>x.label==='plugins-list');assert.equal(plugins.response.length,otherPlugins.response.length);
for(const plugin of plugins.response){const match=otherPlugins.response.find(x=>x.name===plugin.name);assert(match);symbols.set(plugin.id,'plugin-'+plugin.name);symbols.set(match.id,'plugin-'+plugin.name);}
for(const row of left.filter(x=>x.status===201&&/^(user-create-|upload-|template-workflow-create|key-create-)/.test(x.label))){const other=right.find(x=>x.label===row.label);assert(other,row.label);symbols.set(row.response.id,row.label);symbols.set(other.response.id,row.label);}
const logRow=left.find(x=>x.label==='template-workflow-logs'),otherLogRow=right.find(x=>x.label==='template-workflow-logs');assert.equal(logRow.response.length,otherLogRow.response.length);
for(const log of logRow.response){const match=otherLogRow.response.find(x=>x.result===log.result&&symbols.get(x.triggerDataId)===symbols.get(log.triggerDataId));assert(match);const symbol='log-'+symbols.get(log.triggerDataId);symbols.set(log.id,symbol);symbols.set(match.id,symbol);}
/** normalize 只替换已绑定身份与外层时间，保留完整任意 JSON Schema、模板步骤及 key；value 为公开响应。 */
function normalize(value,key=''){
 if(['createdAt','updatedAt','at'].includes(key)&&typeof value==='string'&&Number.isFinite(Date.parse(value)))return '<server-time>';
 if(Array.isArray(value))return value.map(item=>normalize(item));
 if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,normalize(v,k)]));
 if(typeof value==='string'){if(key==='method'&&value.includes('#')){const[id,name]=value.split('#');if(symbols.has(id))return symbols.get(id)+'#'+name;}return symbols.get(value)??value.replaceAll(a.runID,'<run>').replaceAll(b.runID,'<run>');}return value;
}
const selected=/^(plugins-|plugin-|methods-|method-filter-|templates-|template-workflow-create$|template-workflow-logs$|template-album-other-owner$|anonymous-)/;
const results=[];for(const row of left.filter(x=>selected.test(x.label))){const other=right.find(x=>x.label===row.label);assert(other,row.label);assert.equal(other.status,row.status,row.label);assert.deepEqual(normalize(other.response),normalize(row.response),row.label);results.push(row.label);}
// 相簿含本轮邮箱派生头像和异步缩略图；跨栈仅对照本场景明确验收的结果字段，完整相簿 DTO 不在此声称通过。
const album=left.find(x=>x.label==='template-album-result').response.find(x=>x.albumName==='Screenshots'),otherAlbum=right.find(x=>x.label==='template-album-result').response.find(x=>x.albumName==='Screenshots');assert(album&&otherAlbum);assert.equal(otherAlbum.albumName,album.albumName);assert.equal(otherAlbum.assetCount,album.assetCount);
const summary={kind:'selected_plugin_response_comparison',compared:results.length,coreMethods:15,templateAlbumResultFields:2,passed:true,results,normalization:'Public receipt IDs and timestamps only; complete plugin/method/schema/template responses retained. DTO/403 error details and full transient album DTO excluded.'};writeFileSync(resolve(rightDirectory,'comparison.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary));
