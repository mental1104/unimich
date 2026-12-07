/** 比较PIN、设备会话和Key生命周期的完整核心响应及独立持久化状态；仅替换实际夹具身份和经SQL核对的生成日期。 */
import fs from 'node:fs';import assert from 'node:assert/strict';import {createHash} from 'node:crypto';
const [leftPath,rightPath]=process.argv.slice(2);assert(leftPath?.startsWith('/')&&rightPath?.startsWith('/'));
/** iso 将SQL带偏移日期转换为原公开毫秒精度，用于独立核对响应，非法值立即拒绝。 */
function iso(value){const date=new Date(value);assert(Number.isFinite(+date),'Invalid date evidence');return date.toISOString();}
/** load 要求运行完成、无业务失败且夹具已清理；随机身份只来自本轮真实创建和SQL快照。 */
function load(path){const summary=JSON.parse(fs.readFileSync(path));assert(summary.assertionsPassed&&summary.executionCompleted&&!summary.failure);assert.equal(summary.requests,134);assert.deepEqual(summary.cleanup,{remainingUsers:0,remainingAssets:0,remainingSessions:0,remainingKeys:0,remainingFiles:[]});
 const rows=JSON.parse(fs.readFileSync(summary.evidence+'/http.json')),fixtures=JSON.parse(fs.readFileSync(summary.evidence+'/fixtures.json')),aliases=new Map();assert.equal(fixtures.length,2);
 assert.equal(summary.clientSHA256,createHash('sha256').update(fs.readFileSync(new URL('./run-go-auth-access.mjs',import.meta.url))).digest('hex'),'Client changed since capture');
 for(let i=0;i<fixtures.length;i++){const fixture=fixtures[i];aliases.set(fixture.id,'<user:'+i+'>');aliases.set(fixture.cluster,'<group:'+i+'>');aliases.set(fixture.email,'<email:'+i+'>');}
 for(const row of rows){assert.equal(row.result,'passed');assert.equal(row.status,row.expectedStatus);for(const [kind,values]of [['session',row.snapshot.sessions],['key',row.snapshot.keys],['asset',row.snapshot.assets]]){const unseen=values.filter(v=>!aliases.has(v.id));assert(unseen.length<=1,'Ambiguous new entity identity');for(const value of unseen)aliases.set(value.id,'<'+kind+':'+row.label+'>');}}
 const start=Number(summary.runID.split('-')[1]),end=fs.statSync(path).mtimeMs;
 /** normalize 保留正文全部字段和数组顺序；日期必须为公开ISO毫秒格式并与本次SQL快照相符后才可归一化。 */
 function normalize(value,key=''){
  if(typeof value==='string'){
   if(aliases.has(value))return aliases.get(value);
   if(['createdAt','updatedAt','profileChangedAt','expiresAt','pinExpiresAt'].includes(key)){
    assert(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$/.test(value),'Wire timestamp precision changed');const date=Date.parse(value);assert(date>=start-1000&&date<=end+901000,'Generated date outside run/lifetime window');return '<validated-date:'+key+'>';
   }
   let result=value;for(const [from,to]of aliases)if(/^[a-f0-9-]{36}$/.test(from))result=result.replaceAll(from,to);return result;
  }
  if(Array.isArray(value))return value.map(v=>normalize(v,key));
  if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,normalize(v,k)]));
  return value;
 }
 /** validate 逐个响应DTO绑定实际行，先证实字段/日期及会话作用域，不用泛化占位符掩盖错误值。 */
 function validate(value,row){if(Array.isArray(value)){for(const v of value)validate(v,row);return;}if(!value||typeof value!=='object')return;
  const state=row.snapshot,sessions=new Map(state.sessions.map(v=>[v.id,v])),keys=new Map(state.keys.map(v=>[v.id,v])),users=new Map(state.users.map(v=>[v.id,v]));
  const entity=sessions.get(value.id)??keys.get(value.id)??users.get(value.id??value.userId);
  if(entity){for(const key of ['createdAt','updatedAt','profileChangedAt','expiresAt','pinExpiresAt'])if(value[key]!=null){assert(entity[key]!=null,'Wire date missing in actual SQL');assert.equal(value[key],iso(entity[key]),'Wire date differs from SQL');}
   for(const key of ['name','permissions','deviceOS','deviceType','appVersion','isPendingSyncReset','isAdmin','shouldChangePassword','quotaSizeInBytes','quotaUsageInBytes','avatarColor','email','profileImagePath'])if(key in value&&key in entity)assert.deepEqual(value[key],entity[key],'Wire field differs from SQL: '+key);
   if('userEmail'in value)assert.equal(value.userEmail,entity.email);
   if(sessions.has(value.id)&&'current'in value)assert.equal(value.current,value.id===row.authSessionId,'Session current flag differs from actual credential');
  }
  if('isElevated'in value){const session=sessions.get(row.authSessionId),user=session?users.get(session.userId):undefined;assert(session&&user,'Missing actual session for auth status');assert.equal(value.isElevated,session.pinExpiresAt!=null&&Date.parse(session.pinExpiresAt)>row.finishedAt);assert.equal(value.pinCode,user.hasPIN);for(const key of ['pinExpiresAt','expiresAt'])if(value[key]!=null)assert.equal(value[key],iso(session[key]));}
  for(const item of Object.values(value))validate(item,row);
 }
 /** persistent 保留所有权、父会话、锁状态、Key权限及媒体状态，排序仅用于无序SQL快照，不改变HTTP数组。 */
 function persistent(row){const state=row.snapshot,sorted=values=>values.map(v=>normalize(v)).sort((a,b)=>a.id.localeCompare(b.id));return {
  users:sorted(state.users.map(v=>({id:v.id,cluster:v.clusterGroupId,name:v.name,email:v.email,hasPIN:v.hasPIN,quota:v.quotaUsageInBytes}))),
  sessions:sorted(state.sessions.map(v=>({id:v.id,userId:v.userId,parentId:v.parentId,expiring:v.expiresAt!=null,elevated:v.pinExpiresAt!=null&&Date.parse(v.pinExpiresAt)>row.finishedAt,deviceOS:v.deviceOS,deviceType:v.deviceType,appVersion:v.appVersion,isPendingSyncReset:v.isPendingSyncReset}))),
  keys:sorted(state.keys.map(v=>({id:v.id,userId:v.userId,name:v.name,permissions:v.permissions}))),
  assets:sorted(state.assets.map(({path,...v})=>v))};}
 const core=rows.filter(v=>v.label!=='admin-login'&&!v.label.startsWith('create-')&&!v.label.startsWith('cleanup-'));
 for(const row of core){validate(row.response,row);if(row.path==='/api/auth/session/unlock'&&row.status===204){const until=Date.parse(row.snapshot.sessions.find(s=>s.id===row.authSessionId).pinExpiresAt);assert(until>=row.startedAt+900000-1000&&until<=row.finishedAt+900000+1000,'Unlock lifetime differs from original fifteen minutes');}}
 return {summary,core:core.map(row=>({label:row.label,method:row.method,path:normalize(row.path),status:row.status,response:normalize(row.response),persistent:persistent(row)}))};
}
const left=load(leftPath),right=load(rightPath);assert.equal(left.summary.clientSHA256,right.summary.clientSHA256);const differences=[];assert.equal(left.core.length,right.core.length);
for(let i=0;i<left.core.length;i++)try{assert.deepEqual(right.core[i],left.core[i]);}catch{differences.push({label:left.core[i].label,source:left.core[i],candidate:right.core[i]});}
const report={sourceRunID:left.summary.runID,candidateRunID:right.summary.runID,sourceImage:left.summary.apiImage,candidateImage:right.summary.apiImage,requestsEach:134,coreFullResponsesCompared:left.core.length,sqlStateComparedEachRequest:true,normalization:['Actual test user/group/email and per-request created session/key/asset UUIDs','Every wire DTO generated date first matched to its actual SQL field','Public ISO milliseconds and generated time window retained','SQL snapshot arrays sorted only; HTTP array order preserved'],differences,passed:differences.length===0};console.log(JSON.stringify(report,null,2));if(!report.passed)process.exitCode=1;
