/** 对照独立文本搜索客户端的真实HTTP及模型收包；不忽略错误正文或模型字段。
 * 参数为两端绝对运行证据目录。两端随机测试身份和校验和映射为固定夹具角色；每端排序由运行器另行精确断言。
 */
import assert from'node:assert/strict';import fs from'node:fs';import{createHash}from'node:crypto';
const paths=process.argv.slice(2);assert.equal(paths.length,2);for(const p of paths)assert(p.startsWith('/'));
/** read 读取指定证据目录的公开响应/无秘密归属清单。 */
function read(path,name){return JSON.parse(fs.readFileSync(path+'/'+name));}
const cursors=[];
/** normalize 仅替换已登记的随机夹具标识与唯一文件名更新行的时钟；所有其他正文保留。
 * 游标从当前请求及本轮用户独立计算摘要后才转为固定标记，避免掩盖上下文错误。
 */
function normalize(path){const ledger=read(path,'owned-fixtures.json'),aliases=new Map();ledger.users.forEach((id,n)=>aliases.set(id,'owned-user-'+n));ledger.assets.forEach((id,n)=>{aliases.set(id,'owned-asset-'+n);aliases.set('/data/'+ledger.runID+'/'+n+'.png','owned-path-'+n);aliases.set(createHash('sha1').update(id).digest('base64'),'owned-checksum-'+n);});aliases.set(ledger.album,'owned-album');
 /** walk 递归映射已登记标识，不对任意文本/字段进行模糊替换。 */
 function walk(value){if(typeof value==='string')return aliases.get(value)??value;if(Array.isArray(value))return value.map(walk);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,walk(v)]));return value;}
 return read(path,'http.json').filter(row=>row.label!=='persisted-cache-hit').map(row=>{const copy=walk(structuredClone(row));for(const [object,key]of[[row.request,'cursor'],[row.response.assets,'nextCursor']]){if(!object?.[key])continue;const actual=JSON.parse(Buffer.from(object[key],'base64url'));const fingerprint=createHash('sha256').update(JSON.stringify([ledger.users[0],false,'ViT-B-32__openai',row.request.query,null,null,{trashedAt:{eq:null}},row.request.size,true])).digest('hex');assert.deepEqual(actual,{version:1,offset:2,fingerprint});cursors.push({path,label:row.label,version:actual.version,offset:actual.offset,contextVerified:true});if(key==='cursor')copy.request.cursor='<verified-context-cursor>';else copy.response.assets.nextCursor='<verified-context-cursor>';}
 if(copy.response.assets){for(const asset of copy.response.assets.items)if(asset.id==='owned-asset-0')asset.updatedAt='<synthetic-file-name-update-time>';copy.response.assets.items.sort((a,b)=>a.id.localeCompare(b.id));}return copy;});}
for(const p of paths)assert(read(p,'summary.json').assertionsPassed,'Only successful protocol runs may be compared');const models=paths.map(p=>read(p,'model-requests.json'));assert.deepEqual(models[1],models[0],'Actual model protocol differed');const rows=paths.map(normalize);assert.deepEqual(rows[1],rows[0],'HTTP response fields differed');console.log(JSON.stringify({passed:true,modelCallsEach:models[0].length,httpResponsesCompared:rows[0].length,cursorsVerified:cursors,normalization:'Owned IDs/checksums/paths, verified cursors, asset-0 synthetic filename update timestamp; item order checked independently by each runner before comparing field sets',cacheRestartCompared:false},null,2));
