/** 对照人物合并和编辑终态的完整正文及独立解码像素；保留跨 owner 差异，只绑定真实公开创建收据。 */
import assert from 'node:assert/strict';
import {readFileSync,writeFileSync} from 'node:fs';
import {resolve} from 'node:path';
const[leftDirectory,rightDirectory]=process.argv.slice(2);assert(leftDirectory?.startsWith('/')&&rightDirectory?.startsWith('/'));
/** read 读取 directory/file 私有收据，不执行数据库或业务操作。 */
function read(directory,file){return JSON.parse(readFileSync(resolve(directory,file),'utf8'));}
const left=read(leftDirectory,'http.json'),right=read(rightDirectory,'http.json'),a=read(leftDirectory,'summary.json'),b=read(rightDirectory,'summary.json');assert(a.assertionsPassed&&b.assertionsPassed);
const symbols=new Map();
for(const row of left.filter(x=>/^(user-create-|person-|album$|key-create-)/.test(x.label))){const other=right.find(x=>x.label===row.label);assert(other);symbols.set(row.response.id,row.label);symbols.set(other.response.id,row.label);}
/** label 把 text 中的已绑定身份替成业务标签，保证动态媒体标签对应真实 owner。 */
function label(text){for(const[id,symbol]of symbols)text=text.replaceAll(id,symbol);return text;}
for(const row of left.filter(x=>x.label.startsWith('media-'))){const other=right.find(x=>label(x.label)===label(row.label));assert(other);const name=label(row.label);symbols.set(row.response.id,name);symbols.set(other.response.id,name);}
for(const row of left.filter(x=>/^face-[abc]-source-get$|^edited-face-inverse-get$/.test(x.label))){const other=right.find(x=>x.label===row.label);assert(other);for(const face of row.response){if(symbols.has(face.id))continue;const match=other.response.find(f=>f.boundingBoxX1===face.boundingBoxX1&&f.boundingBoxY1===face.boundingBoxY1);assert(match);const name=row.label+'-'+face.boundingBoxX1;symbols.set(face.id,name);symbols.set(match.id,name);}}
for(const row of left.filter(x=>/^edits-apply$|^edits-replace$/.test(x.label))){const other=right.find(x=>x.label===row.label);assert(other);assert.equal(row.response.edits.length,other.response.edits.length);for(let i=0;i<row.response.edits.length;i++){const name=row.label+'-'+i;symbols.set(row.response.edits[i].id,name);symbols.set(other.response.edits[i].id,name);}}
// 允许随机缺失 ID 只按相同输入数组位置绑定，绝不把未知持久化 ID 统称为相同身份。
for(const row of left.filter(x=>/^merge-ordered$|^merge-all-denied$/.test(x.label))){const other=right.find(x=>x.label===row.label);assert(other);assert.equal(row.response.length,other.response.length);for(let i=0;i<row.response.length;i++){if(symbols.has(row.response[i].id))continue;assert.equal(row.response[i].error,'no_permission');assert.equal(other.response[i].error,'no_permission');const name=row.label+'-absent-'+i;symbols.set(row.response[i].id,name);symbols.set(other.response[i].id,name);}}
/** normalize 保留人物名称/生日、角色、编辑参数、框坐标、顺序与 null；value 为公开响应，key 只标识服务器时间/派生路径。 */
function normalize(value,key=''){
 if(['createdAt','updatedAt','profileChangedAt'].includes(key))return '<server-time>';
 if(key==='thumbnailPath'&&value){const id=value.split('/').at(-1).replace(/\.jpeg$/,'');assert(symbols.has(id));return '<thumbnail:'+symbols.get(id)+'>';}
 if(Array.isArray(value))return value.map(item=>normalize(item));
 if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,normalize(v,k)]));
 if(typeof value==='string')return symbols.get(value)??value.replaceAll(a.runID,'<run>').replaceAll(b.runID,'<run>');return value;
}
const selected=/^(merge-|merged-|conflicting-|moved-|legacy-birth|edits-|edited-face-forward|edited-face-inverse-get|face-after-reset|album-editor-|edit-foreign-|edit-uppercase-|anonymous-)/;
const results=[];for(const row of left.filter(x=>selected.test(x.label)&&!/invalid/.test(x.label))){const other=right.find(x=>x.label===row.label);assert(other);assert.equal(other.status,row.status,row.label);assert.deepEqual(normalize(other.response),normalize(row.response),row.label);results.push(row.label);}
const pixels=read(leftDirectory,'edited-images.json'),otherPixels=read(rightDirectory,'edited-images.json');assert.deepEqual(otherPixels,pixels);
const summary={kind:'selected_person_merge_asset_edits_comparison',compared:results.length,editedImages:pixels.length,decodedPixelAndJPEGHashesEqual:true,passed:true,results,normalization:'Receipt-bound IDs, test emails and generated times; invalid DTO error details and transient initial face snapshots excluded'};writeFileSync(resolve(rightDirectory,'comparison.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary));
