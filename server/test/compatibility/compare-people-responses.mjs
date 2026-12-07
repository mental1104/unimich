/** 对照两次人物 HTTP 运行的选定完整正文；仅绑定本轮随机 ID、运行名与服务器生成时间，不修改业务字段。 */
import assert from 'node:assert/strict';
import {readFileSync,writeFileSync} from 'node:fs';
import {resolve} from 'node:path';

const [referenceDirectory,candidateDirectory]=process.argv.slice(2);
assert(referenceDirectory?.startsWith('/')&&candidateDirectory?.startsWith('/'),'Absolute evidence directories required');
const read=directory=>JSON.parse(readFileSync(resolve(directory,'http.json'),'utf8'));
const reference=read(referenceDirectory),candidate=read(candidateDirectory);
const symbols=new Map();
// 为每个 create 返回值建立双方相同语义的身份，不将全部 UUID 无区别归一化。
for(const row of reference.filter(row=>/^(user-create-|create-empty$|create-fields$|other-create$|key-create-)/.test(row.label))){
 const other=candidate.find(x=>x.label===row.label);assert(other,'Missing creation receipt: '+row.label);symbols.set(row.response.id,row.label);symbols.set(other.response.id,row.label);
}

/** normalize 递归替换已绑定身份与创建时间；值为未知 UUID、颜色、生日、布尔和共享数组时原样保留。 */
function normalize(value,key=''){
 if(['createdAt','updatedAt','profileChangedAt'].includes(key))return '<server-generated-time>';
 if(Array.isArray(value))return value.map(item=>normalize(item));
 if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,value])=>[key,normalize(value,key)]));
 if(typeof value==='string')return symbols.get(value)??value;
 return value;
}
const results=[];
for(const row of reference){
 // 校验错误明细尚未迁移，本对照不把仅状态通过冒充 Zod errors 完全对齐。
 if(row.status===201||row.status===403||/^cleanup-/.test(row.label)||/invalid/.test(row.label)||row.label==='bulk-partial')continue;
 const other=candidate.find(x=>x.label===row.label);assert(other,'Missing response: '+row.label);
 // 缺失资源的随机 ID 不在响应中；bulk-partial 的输入 ID 单独由各栈客户端逐项断言。
 assert.equal(other.status,row.status,row.label);assert.deepEqual(normalize(other.response),normalize(row.response),row.label);
 results.push({label:row.label,result:'passed'});
}
const summary={kind:'selected_people_response_comparison',compared:results.length,passed:true,normalization:'Receipt-bound generated IDs and response timestamps only; invalid DTO details and 403 bodies remain unverified',results};
writeFileSync(resolve(candidateDirectory,'comparison.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary));
