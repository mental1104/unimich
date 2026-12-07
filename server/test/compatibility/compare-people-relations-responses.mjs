/** 比较聚类/共享明确终态的响应与真实通知帧，仅归一化实际创建收据绑定的 ID、测试邮箱和服务器时间。 */
import assert from 'node:assert/strict';
import {readFileSync,writeFileSync} from 'node:fs';
import {resolve} from 'node:path';
const [leftDirectory,rightDirectory]=process.argv.slice(2);assert(leftDirectory?.startsWith('/')&&rightDirectory?.startsWith('/'));
/** read 读取 directory 下 file 的私有 JSON 收据，不访问栈或原始凭据。 */
function read(directory,file){return JSON.parse(readFileSync(resolve(directory,file),'utf8'));}
const left=read(leftDirectory,'http.json'),right=read(rightDirectory,'http.json'),symbols=new Map();
const leftRun=read(leftDirectory,'summary.json'),rightRun=read(rightDirectory,'summary.json');assert(leftRun.assertionsPassed&&rightRun.assertionsPassed);
// 先按静态业务标签对应用户、人物、邀请、新组；面孔/资产再按其创建者收据绑定。
for(const row of left.filter(x=>/^(user-create-|exclusive-person|shared-person|spare-person|invite-new|invite-c-|left-user|left-new-person|key-create-)/.test(x.label))){
 const other=right.find(x=>x.label===row.label);assert(other);if(row.response?.id){symbols.set(row.response.id,row.label);symbols.set(other.response.id,row.label);}
 if(row.response?.clusterGroupId){const symbol=row.label+'-cluster';symbols.set(row.response.clusterGroupId,symbol);symbols.set(other.response.clusterGroupId,symbol);}
}
/** label 将 text 中已绑定 UUID 替为业务收据名称，动态上传标签仍与同一 owner 对应。 */
function label(text){for(const[id,symbol]of symbols)text=text.replaceAll(id,symbol);return text;}
for(const row of left.filter(x=>x.label.startsWith('media-'))){const other=right.find(x=>label(x.label)===label(row.label));assert(other);const symbol=label(row.label);symbols.set(row.response.id,symbol);symbols.set(other.response.id,symbol);}
for(const row of left.filter(x=>/^face-[ab]-get$/.test(x.label))){const other=right.find(x=>x.label===row.label);assert(other);for(const face of row.response){const match=other.response.find(x=>x.boundingBoxX1===face.boundingBoxX1&&x.boundingBoxY1===face.boundingBoxY1);assert(match);symbols.set(face.id,row.label);symbols.set(match.id,row.label);}}
/** normalize 保留角色、归属、名称、状态和顺序；value 为脱敏响应，key 仅识别生成时间及派生路径。 */
function normalize(value,key=''){
 if(['createdAt','updatedAt','profileChangedAt'].includes(key))return '<server-time>';
 if(key==='thumbnailPath'&&value){const id=value.split('/').at(-1).replace(/\.jpeg$/,'');assert(symbols.has(id));return '<thumbnail:'+symbols.get(id)+'>';}
 if(key==='data'&&typeof value==='string'){try{return JSON.stringify(normalize(JSON.parse(value)));}catch(error){if(error instanceof SyntaxError)return value;throw error;}}
 if(Array.isArray(value))return value.map(item=>normalize(item));
 if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,normalize(v,k)]));
 if(typeof value==='string')return symbols.get(value)??value.replaceAll(leftRun.runID,'<run>').replaceAll(rightRun.runID,'<run>');
 return value;
}
const selected=/^(requests-empty|cluster-own-users|invite-new|invite-duplicate|recipient-requests|group-requests|invited-group-requests|invited-users|joined-user|caller-first-users|recipient-version|shares-|read-sender-name-kept|write-sender-name|write-local-kept|override-unshare-preserved|unshare-keeps-recipient|unshare-empty|empty-wins-verify|everyone-verify|left-user|left-new-person|empty-unshare)/;
const results=[];for(const row of left.filter(x=>selected.test(x.label))){const other=right.find(x=>x.label===row.label);assert(other,row.label);assert.equal(other.status,row.status);assert.deepEqual(normalize(other.response),normalize(row.response),row.label);results.push(row.label);}
// 通知本身有独立服务端 ID，先由相同接收者、类型和邀请组的语义收据绑定，再比较完整 DTO。
const leftFrames=read(leftDirectory,'socket-notifications.json'),rightFrames=read(rightDirectory,'socket-notifications.json');assert.equal(leftFrames.length,rightFrames.length);
for(let index=0;index<leftFrames.length;index++){const a=leftFrames[index],b=rightFrames[index];symbols.set(a.value.id,'notification-'+index);symbols.set(b.value.id,'notification-'+index);assert.deepEqual(normalize(a),normalize(b));}
const a=read(leftDirectory,'thumbnails.json'),b=read(rightDirectory,'thumbnails.json');assert.equal(a.length,b.length);for(let index=0;index<a.length;index++)for(const field of ['format','width','height','hash'])assert.equal(a[index][field],b[index][field]);
const summary={kind:'selected_people_relations_response_comparison',compared:results.length,notificationFrames:leftFrames.length,jpegFiles:a.length,passed:true,results,normalization:'Receipt-bound IDs, generated timestamps and test emails only. DTO validation error details and transient face projections excluded.'};writeFileSync(resolve(rightDirectory,'comparison.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary));
