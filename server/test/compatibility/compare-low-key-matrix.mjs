/** 对照全部低权限接口与19步独立scope读写；普通JSON对象键序不影响比较，数组、值、状态及选定头必须一致。 */
import assert from 'node:assert/strict';
import {canonicalInformation} from './runtime-information-observations.mjs';
import fs from 'node:fs';
import {dirname} from 'node:path';
const verifyEnvironment=process.argv[4]==='--verify-environment';assert(process.argv[4]===undefined||verifyEnvironment,'Invalid comparison mode');
/** load 验证完整接口集合、每次有效Key探针和精确清理；不将空DTO测试冒充全部授权分支。 */
function load(path){
 assert(path?.startsWith('/'));const summary=JSON.parse(fs.readFileSync(path)),root=dirname(path),rows=JSON.parse(fs.readFileSync(root+'/http.json')),aliases=JSON.parse(fs.readFileSync(root+'/aliases.json'));
 assert(summary.assertionsPassed&&!summary.failure&&summary.cleanup.memberAndKeyRemoved&&summary.cleanup.containersUnchanged&&summary.cleanup.protectedConfigurationUnchanged);assert.equal(summary.operations,399);assert.equal(summary.canaries,399);assert.equal(summary.scopedSteps,19);
 const declared=summary.mode==='declared-scopes',low=rows.filter(v=>v.label===(declared?'declared-key':'low-key')),canaries=rows.filter(v=>v.label.startsWith('canary-')),scoped=rows.filter(v=>v.label.startsWith('scope-')&&!v.label.startsWith('scope-canary-')),probes=rows.filter(v=>v.label.startsWith('activity-validation-'));assert.equal(new Set(low.map(v=>v.contractId)).size,399);assert(canaries.every(v=>v.status===200&&v.response.id===Object.keys(aliases.ids).find(k=>aliases.ids[k]==='<member>')));
 if(probes.length){assert.equal(probes.length,10);const scopeCanaries=rows.filter(v=>v.label.startsWith('scope-canary-'));assert.equal(scopeCanaries.length,399);assert(scopeCanaries.every(v=>v.status===200&&v.response.authStatus===true));}
 const fixtures=JSON.parse(fs.readFileSync(root+'/fixtures.json'));
 const snapshots=declared?JSON.parse(fs.readFileSync(root+'/user-response-snapshots.json')):{};
 /** normalize 仅替换所属夹具身份、API Key名称和持久化夹具时间；不删除错误字段或静态版本时间。 */
 function normalize(value,operation='',key='',fixture=false,users=fixtures.users){
  if(Array.isArray(value))return value.map(v=>normalize(v,operation,key,fixture,users));
  if(value&&typeof value==='object'){
   const user=users.find(v=>v.id===value.id);fixture=fixture||Object.hasOwn(aliases.ids,value.id??'')||operation==='ServerController_getVersionHistory';
   return Object.fromEntries(Object.entries(value).map(([k,v])=>{
    if(user&&['name','avatarColor','profileChangedAt','clusterGroupId','createdAt','updatedAt'].includes(k)){
     let expected=user[k];
     if(k==='avatarColor'&&expected===null){
      // 原user.dto.ts的空颜色按邮箱Unicode码点求和；使用本次确切创建输入及管理员登录邮箱，不以API输出充当预期。
      const email=aliases.ids[user.id]==='<member>'?aliases.runID+'@example.invalid':Object.keys(aliases.ids).find(v=>aliases.ids[v]==='<admin-email>');assert(email);
      const colors=['primary','pink','red','yellow','blue','green','purple','orange','gray','amber'];expected=colors[[...email].reduce((sum,c)=>sum+c.codePointAt(0),0)%colors.length];
     }
     assert.deepEqual(v,expected,'User response differs from independent fixture SQL');return[k,'<fixture-'+k+'>'];
    }
    return[k,normalize(v,operation,k,fixture,users)];
   }));
  }
  if(typeof value!=='string')return value;
  if(fixture&&['createdAt','updatedAt'].includes(key)){assert.match(value,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/);return '<fixture-'+key+'>';}
  let text=value.split(aliases.runID).join('<run>');for(const [id,label]of Object.entries(aliases.ids))text=text.split(id).join(label);return text;
 }
 return{summary,observations:verifyEnvironment?JSON.parse(fs.readFileSync(root+'/runtime-observations.json')):undefined,rows:[...low,...scoped,...probes].map(v=>normalize(v,v.operationId??'','',false,snapshots[v.operationId]??fixtures.users))};
}
const source=load(process.argv[2]),candidate=load(process.argv[3]),differences=[];
assert.equal(source.summary.mode??'low-key',candidate.summary.mode??'low-key');
assert.equal(candidate.rows.length,source.rows.length);
for(let i=0;i<source.rows.length;i++){try{assert.deepEqual(candidate.rows[i],source.rows[i]);}catch{differences.push({contract:source.rows[i].contractId??source.rows[i].label,source:source.rows[i],candidate:candidate.rows[i]});}}
const environmentDifferences=[];
if(verifyEnvironment){assert.equal(source.summary.mode,'declared-scopes');for(const name of ['ffmpeg','libvips','exiftool','imagemagick']){assert.equal(candidate.observations.build.versions[name],source.observations.build.versions[name],'Native component version differs from frozen reference: '+name);assert.equal(candidate.observations.build.files.find(v=>v.name===name)?.sha256,source.observations.build.files.find(v=>v.name===name)?.sha256,'Native component bytes differ from frozen reference: '+name);}for(let i=0;i<source.rows.length;i++){try{assert.deepEqual(canonicalInformation(candidate.rows[i],candidate.observations),canonicalInformation(source.rows[i],source.observations));}catch(error){environmentDifferences.push({contract:source.rows[i].contractId??source.rows[i].label,message:error.message});}}}
console.log(JSON.stringify({sourceRunID:source.summary.runID,candidateRunID:candidate.summary.runID,requestsEach:[source.summary.requests,candidate.summary.requests],mode:source.summary.mode??'low-key',lowPermissionOperationsEach:source.summary.mode==='declared-scopes'?0:399,declaredPermissionOperationsEach:source.summary.mode==='declared-scopes'?399:0,liveCredentialCanariesEach:399,scopedReadWriteStepsEach:19,fullResponsesCompared:source.rows.length,sourceStatusCounts:source.summary.statusCounts,candidateStatusCounts:candidate.summary.statusCounts,differences,passed:differences.length===0,environmentVerificationRequested:verifyEnvironment,environmentDifferences:verifyEnvironment?environmentDifferences:undefined,environmentParityPassed:verifyEnvironment?environmentDifferences.length===0:undefined,rawDifferencesRetained:true,scope:'One user.read identity per route and five personal-state scope operations; JSON object key order ignored, array order and all values retained. Not all permission combinations or full scenario acceptance.'},null,2));
if(verifyEnvironment?environmentDifferences.length:differences.length)process.exitCode=1;
