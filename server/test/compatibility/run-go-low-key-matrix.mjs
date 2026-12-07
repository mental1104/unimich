/** 在空隔离栈逐个访问399个范围内接口，使用临时非管理员的user.read API Key；不以认证失效掩盖权限覆盖。 */
import assert from 'node:assert/strict';
import {observeBuild,sampleDisk} from './runtime-information-observations.mjs';
import fs from 'node:fs';
import {createHash,randomBytes} from 'node:crypto';
import {execFileSync} from 'node:child_process';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
const state=process.argv[2],repo=resolve(dirname(fileURLToPath(import.meta.url)),'../../..');assert(state?.startsWith('/')&&state!==repo&&!state.startsWith(repo+'/'));
const declared=process.argv[3]==='--declared-scopes';assert(process.argv[3]===undefined||declared,'Invalid scope mode');
const id=JSON.parse(fs.readFileSync(state+'/identity.json'));assert.equal(id.project,'immich-contract-'+createHash('sha256').update(state).digest('hex').slice(0,10));
const matrix=JSON.parse(fs.readFileSync(repo+'/server/docs/go-api-compatibility/matrix.json')),operations=matrix.operations.filter(v=>!['FORK-04','FORK-05'].includes(v.scenarioId));assert.equal(operations.length,399);
const runID=(declared?'declaredkey1970-':'lowkey1970-')+Date.now()+'-'+randomBytes(3).toString('hex'),out=state+'/runs/'+runID;fs.mkdirSync(out,{recursive:true,mode:0o700});
/** inspect 只接受所属角色并核对镜像、卷和标签。 */
function inspect(role){const c=JSON.parse(execFileSync('docker',['inspect',id.project+'-'+role+'-1']))[0];assert.equal(c.Image,id[role==='database'?'postgres':role]);assert.equal(c.Config.Labels['com.docker.compose.project'],id.project);assert(c.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(id.project+'_')));return c;}
const api=inspect('api'),peers=Object.fromEntries(['worker','database','redis'].map(role=>[role,inspect(role)])),network=id.project+'_default',compose=fs.readFileSync(state+'/compose.json','utf8');assert(JSON.parse(execFileSync('docker',['network','inspect',network]))[0].Internal);assert.equal(Object.keys(api.HostConfig.PortBindings??{}).length,0);
const base='http://'+api.NetworkSettings.Networks[network].IPAddress+':2283',records=[],aliases={},secrets=[],scopeKeys=[],declaredKeys={},userSnapshots={},ownedPeople=[];let admin,member,key,userID,keyID,failure,cleanup,adminID,allKeyID;
// 独立磁盘取样必须与API使用同一个所属媒体卷，不能把另一文件系统的读数当旁证。
if(declared)assert.equal(api.Mounts.find(v=>v.Destination==='/data')?.Name,peers.worker.Mounts.find(v=>v.Destination==='/data')?.Name);
const runtimeObservations=declared?{build:observeBuild(api,out),plugins:[],disk:{}}:undefined;
/** requiredScope 原permission:false与public不要求专用scope；Authenticated默认按原AuthService使用all。 */
function requiredScope(operation){
 // 导入的FUTO矩阵此字段是管理员说明而非Permission枚举；原Immich全局门禁实际要求all和管理员身份。
 if(operation.permission==='global Immich administrator plus module guard'){assert(operation.wirePath.startsWith('/api/futo-backups/')&&operation.auth.admin);return'all';}
 return operation.permission??(operation.auth?.public||operation.auth?.permission===false?'user.read':'all');
}
/** fixtureUsers 独立读取两位所属用户，固定时间格式供普通/实际写入后的响应分别核对。 */
function fixtureUsers(){const rows=JSON.parse(sql(`SELECT coalesce(json_agg(json_build_object('id',id,'name',name,'avatarColor',"avatarColor",'profileChangedAt',"profileChangedAt",'clusterGroupId',"clusterGroupId",'createdAt',"createdAt",'updatedAt',"updatedAt")),'[]')FROM "user"WHERE id IN('${userID}','${adminID}')`));for(const user of rows)for(const field of ['profileChangedAt','createdAt','updatedAt'])if(user[field])user[field]=new Date(user[field]).toISOString();return rows;}
/** sql 只读独立核验及受保护配置摘要，不更新业务表。 */
function sql(text){return execFileSync('docker',['exec','-i',id.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:'BEGIN READ ONLY;'+text+';COMMIT;',encoding:'utf8'}).trim();}
/** protectedDigest 只输出配置摘要；普通后台状态不纳入此不变量，不把实际密钥写入日志。 */
function protectedDigest(){return createHash('sha256').update(sql("SELECT key,value FROM futo_backups_config ORDER BY key")).update(sql("SELECT key,value FROM system_metadata WHERE key='system-config' ORDER BY key")).digest('hex');}
/** redact 隐藏所有内存凭据及有敏感含义的字符串字段，其他完整响应字段保留供差异评审。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([k,v])=>[k,typeof v==='string'&&/token|secret|password|key$/i.test(k)?'<redacted>':redact(v)]));if(typeof value==='string'){for(const secret of secrets)value=value.replaceAll(secret,'<redacted>');}return value;}
/** request 不自动重试或跟随重定向；保存完整正文及选定协议头，登录凭据只留内存。 */
async function request(label,method,path,{token,apiKey,body,contract}={}){
 const diskBefore=declared&&contract&&method==='GET'&&path==='/api/server/storage'?sampleDisk(peers.worker):undefined;
 const response=await fetch(base+path,{method,headers:{Host:'compat.example.invalid',...(token?{Authorization:'Bearer '+token}:{}),...(apiKey?{'x-api-key':apiKey}:{}),...(body!==undefined?{'Content-Type':'application/json'}:{})},body:body===undefined?undefined:JSON.stringify(body),redirect:'manual',signal:AbortSignal.timeout(20000)}),bytes=Buffer.from(await response.arrayBuffer());
 const value=bytes.length?(response.headers.get('content-type')?.includes('json')?JSON.parse(bytes):bytes.toString('utf8')):null;
 for(const v of [value?.accessToken,value?.secret])if(typeof v==='string')secrets.push(v);
 records.push({label,contractId:contract?.contractId,scenarioId:contract?.scenarioId,operationId:contract?.operationId,declaredPermission:contract?.permission,method,path,status:response.status,headers:Object.fromEntries(['content-type','cache-control','vary','location','content-disposition'].map(k=>[k,response.headers.get(k)])),response:redact(value)});
 if(declared&&contract&&(value?.id===userID||Array.isArray(value)&&value.some(v=>v?.id===userID))){userSnapshots[contract.operationId]=fixtureUsers();fs.writeFileSync(out+'/user-response-snapshots.json',JSON.stringify(userSnapshots,null,2));}
 if(declared&&contract?.operationId==='PersonController_createPerson'&&response.status===201){
  assert.match(value.id,/^[a-f0-9-]{36}$/);const person=JSON.parse(sql(`SELECT json_build_object('id',p."personGroupId",'ownerId',p."ownerId",'clusterGroupId',g."clusterGroupId",'updatedAt',p."updatedAt")FROM person p JOIN person_group g ON g.id=p."personGroupId" WHERE p."ownerId"='${userID}'AND p."personGroupId"='${value.id}'`));assert.equal(person.ownerId,userID);assert.equal(value.updatedAt,new Date(person.updatedAt).toISOString());ownedPeople.push(person);aliases[value.id]='<person:'+ownedPeople.length+'>';fs.writeFileSync(out+'/person-fixtures.json',JSON.stringify(ownedPeople,null,2));
 }
 if(diskBefore&&response.status===200)runtimeObservations.disk[contract.operationId]={before:diskBefore,after:sampleDisk(peers.worker)};
 if(runtimeObservations)fs.writeFileSync(out+'/runtime-observations.json',JSON.stringify(runtimeObservations,null,2));
 fs.writeFileSync(out+'/http.json',JSON.stringify(records,null,2));return{status:response.status,body:value};
}
/** until 有界等待原worker清理临时用户，不重试已知写入。 */
async function until(read,test,title){const end=Date.now()+30000;while(true){const v=await read();if(test(v))return;assert(Date.now()<end,'Timed out: '+title);await new Promise(r=>setTimeout(r,100));}}
const dummy='00000000-0000-4000-8000-000000001970';
let initialDigest;
try{
 // 镜像切换返回不代表HTTP已监听；只轮询只读ping，不重试登录或任何写入。
 await until(async()=>{try{return(await fetch(base+'/api/server/ping',{signal:AbortSignal.timeout(700)})).status===200;}catch{return false;}},Boolean,'API readiness');
 assert.equal(sql('SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM album),(SELECT count(*)FROM "user"WHERE NOT "isAdmin"),(SELECT count(*)FROM futo_backups_jobs)'),'0|0|0|0');initialDigest=protectedDigest();
 const adminCredentials=JSON.parse(fs.readFileSync(state+'/admin.json')),adminLogin=await request('setup-admin-login','POST','/api/auth/login',{body:adminCredentials});admin=adminLogin.body.accessToken;assert(admin);adminID=adminLogin.body.userId;assert.match(adminID,/^[a-f0-9-]{36}$/);aliases[adminID]='<admin>';aliases[adminCredentials.email]='<admin-email>';
 const credentials={email:runID+'@example.invalid',password:randomBytes(24).toString('hex'),name:'Low key 1970',shouldChangePassword:false};secrets.push(credentials.password);
 const created=await request('setup-member','POST','/api/admin/users',{token:admin,body:credentials});assert.equal(created.status,201);userID=created.body.id;assert.match(userID,/^[a-f0-9-]{36}$/);aliases[userID]='<member>';
 // 既有管理员与新用户的持久化夹具独立取证；比较器只能归一化与实际SQL一致的差异字段。
 const initialUsers=fixtureUsers();
 if(runtimeObservations){runtimeObservations.plugins=JSON.parse(sql(`SELECT coalesce(json_agg(json_build_object('id',id,'name',name,'createdAt',"createdAt",'updatedAt',"updatedAt")),'[]')FROM plugin`));fs.writeFileSync(out+'/runtime-observations.json',JSON.stringify(runtimeObservations,null,2));}
 const versionHistory=JSON.parse(sql('SELECT coalesce(json_agg(row ORDER BY row."createdAt" DESC),\'[]\')FROM version_history row'));
 for(const[index,row]of versionHistory.entries()){aliases[row.id]='<version-history:'+index+'>';}
 fs.writeFileSync(out+'/fixtures.json',JSON.stringify({users:initialUsers,versionHistory},null,2));
 member=(await request('setup-member-login','POST','/api/auth/login',{body:credentials})).body.accessToken;assert(member);
 const createdKey=await request('setup-key','POST','/api/api-keys',{token:member,body:{name:runID,permissions:['user.read']}});assert.equal(createdKey.status,201);key=createdKey.body.secret;keyID=createdKey.body.apiKey.id;assert(key);aliases[keyID]='<key>';
 assert.match(keyID,/^[a-f0-9-]{36}$/);assert.deepEqual(JSON.parse(sql(`SELECT to_json(permissions) FROM api_key WHERE id='${keyID}'`)),['user.read']);assert.equal(sql(`SELECT "isAdmin" FROM "user" WHERE id='${userID}'`),'f');
 if(declared){
  declaredKeys['user.read']=key;
  // 先创建所有Key：session.delete可合法撤销创建时的JWT，不能让后续scope准备依赖该会话。
  for(const permission of [...new Set(operations.map(requiredScope))].sort())if(permission!=='user.read'){
   const r=await request('setup-declared-'+permission,'POST','/api/api-keys',{token:member,body:{name:runID+'-'+permission,permissions:[permission]}});assert.equal(r.status,201);const k=r.body.apiKey.id;assert.match(k,/^[a-f0-9-]{36}$/);scopeKeys.push(k);aliases[k]='<declared-key:'+permission+'>';declaredKeys[permission]=r.body.secret;assert(declaredKeys[permission]);assert.deepEqual(JSON.parse(sql(`SELECT to_json(permissions)FROM api_key WHERE id='${k}'`)),[permission]);if(permission==='all')allKeyID=k;
  }
 }
 for(const operation of operations){
  const path=operation.wirePath.replace(/\{([^}]+)\}/g,(_,name)=>encodeURIComponent(/(^id$|Id$|ID$)/.test(name)?dummy:'missing1970'));
  assert(!path.includes('{'));
  // 每个接口前都确认该最小权限Key确实有效，避免登出或意外删除后批量401被误记为权限验收。
  const canary=await request('canary-'+operation.operationId,'GET','/api/users/me',{apiKey:key});assert.equal(canary.status,200,'Scoped key became invalid');assert.equal(canary.body.id,userID);
  if(declared){const checked=await request('scope-canary-'+operation.operationId,'POST','/api/auth/validateToken',{apiKey:declaredKeys[requiredScope(operation)],body:{}});assert.equal(checked.status,200,'Declared key became invalid');assert.equal(checked.body.authStatus,true);}
  await request(declared?'declared-key':'low-key',''+operation.method,path,{apiKey:declared?declaredKeys[requiredScope(operation)]:key,body:['GET','HEAD'].includes(operation.method)?undefined:{},contract:operation});
 }
 if(declared){
  const probes=[
   ['query-invalid','activity.read','GET','/api/activities?albumId=bad',undefined,400],
   ['query-repeated','activity.read','GET','/api/activities?albumId='+dummy+'&albumId='+dummy,undefined,400],
   ['query-all-invalid','activity.read','GET','/api/activities?albumId=bad&assetId=bad&type=bad&level=bad&userId=bad',undefined,400],
   ['statistics-invalid-asset','activity.statistics','GET','/api/activities/statistics?albumId='+dummy+'&assetId=bad',undefined,400],
   ['body-types','activity.create','POST','/api/activities',{albumId:1,assetId:false,type:null,comment:7},400],
   ['body-comment-missing','activity.create','POST','/api/activities',{albumId:dummy,type:'comment'},400],
   ['body-comment-whitespace','activity.create','POST','/api/activities',{albumId:dummy,type:'comment',comment:'\ufeff \t'},400],
   ['body-like-comment','activity.create','POST','/api/activities',{albumId:dummy,type:'like',comment:'provided'},400],
   ['body-asset-format','activity.create','POST','/api/activities',{albumId:dummy,type:'like',assetId:'bad'},400],
   ['body-format-refine','activity.create','POST','/api/activities',{albumId:'bad',type:'comment'},400],
  ];
  for(const[label,permission,method,path,body,status]of probes){const r=await request('activity-validation-'+label,method,path,{apiKey:declaredKeys[permission],body});assert.equal(r.status,status,label);}
 }
 const scoped={};
 for(const permission of ['userPreference.read','userPreference.update','userOnboarding.read','userOnboarding.update','userOnboarding.delete','user.update']){
  const r=await request('setup-scope-'+permission,'POST','/api/api-keys',{...(declared?{apiKey:declaredKeys.all}:{token:member}),body:{name:runID+'-'+permission,permissions:[permission]}});assert.equal(r.status,201);assert.match(r.body.apiKey.id,/^[a-f0-9-]{36}$/);scopeKeys.push(r.body.apiKey.id);aliases[r.body.apiKey.id]='<key:'+permission+'>';scoped[permission]=r.body.secret;assert(scoped[permission]);assert.deepEqual(JSON.parse(sql(`SELECT to_json(permissions)FROM api_key WHERE id='${r.body.apiKey.id}'`)),[permission]);
 }
 /** scopedRequest 保存声明scope、真实正文与状态；成功必须由对应读取Key独立回读。 */
 async function scopedRequest(label,scope,method,path,status,body){const r=await request('scope-'+label,method,path,{apiKey:scoped[scope],body});assert.equal(r.status,status,label);return r.body;}
 const preferences='/api/users/me/preferences',onboarding='/api/users/me/onboarding';
 await scopedRequest('preferences-read','userPreference.read','GET',preferences,200);
 await scopedRequest('preferences-write','userPreference.update','PUT',preferences,200,{folders:{enabled:true}});
 assert.equal((await scopedRequest('preferences-write-readback','userPreference.read','GET',preferences,200)).folders.enabled,true);
 await scopedRequest('preferences-patch','userPreference.update','PATCH',preferences,200,{folders:{enabled:false}});
 assert.equal((await scopedRequest('preferences-patch-readback','userPreference.read','GET',preferences,200)).folders.enabled,false);
 await scopedRequest('preferences-read-cannot-write','userPreference.read','PUT',preferences,403,{folders:{enabled:true}});
 await scopedRequest('generic-user-update-cannot-preferences','user.update','PUT',preferences,403,{folders:{enabled:true}});
 assert.equal((await scopedRequest('preferences-denied-readback','userPreference.read','GET',preferences,200)).folders.enabled,false);
 assert.equal((await scopedRequest('onboarding-read','userOnboarding.read','GET',onboarding,200)).isOnboarded,false);
 await scopedRequest('onboarding-write','userOnboarding.update','PUT',onboarding,200,{isOnboarded:true});
 assert.equal((await scopedRequest('onboarding-write-readback','userOnboarding.read','GET',onboarding,200)).isOnboarded,true);
 await scopedRequest('onboarding-update-cannot-delete','userOnboarding.update','DELETE',onboarding,403,{});
 await scopedRequest('generic-user-update-cannot-onboard','user.update','PUT',onboarding,403,{isOnboarded:false});
 await scopedRequest('generic-user-update-cannot-delete-onboard','user.update','DELETE',onboarding,403,{});
 assert.equal((await scopedRequest('onboarding-denied-readback','userOnboarding.read','GET',onboarding,200)).isOnboarded,true);
 await scopedRequest('onboarding-delete','userOnboarding.delete','DELETE',onboarding,204,{});
 assert.equal((await scopedRequest('onboarding-delete-readback','userOnboarding.read','GET',onboarding,200)).isOnboarded,false);
 await scopedRequest('onboarding-delete-cannot-update','userOnboarding.delete','PUT',onboarding,403,{isOnboarded:true});
 assert.equal((await scopedRequest('onboarding-final-readback','userOnboarding.read','GET',onboarding,200)).isOnboarded,false);
 assert.equal(protectedDigest(),initialDigest,'Protected configuration changed');
}catch(error){failure={message:redact(String(error.message))};}
finally{
 try{
  const cleanupKeys=[...scopeKeys,...(keyID?[keyID]:[])].filter(k=>k!==allKeyID);if(allKeyID)cleanupKeys.push(allKeyID);
  for(const k of cleanupKeys)if(member){const r=await request('cleanup-key','DELETE','/api/api-keys/'+k,declared&&declaredKeys.all?{apiKey:declaredKeys.all}:{token:member});assert.equal(r.status,204);assert.equal(sql(`SELECT count(*)FROM api_key WHERE id='${k}'`),'0');}
  if(member){const r=await request('cleanup-member-logout','POST','/api/auth/logout',{token:member});assert((declared?[200,401]:[200]).includes(r.status));}
  if(userID&&admin){const r=await request('cleanup-member','DELETE','/api/admin/users/'+userID,{token:admin,body:{force:true}});assert.equal(r.status,200);await until(()=>sql(`SELECT count(*)FROM "user"WHERE id='${userID}'`),v=>v==='0','owned member deletion');}
  // 用户删除会回收版本，但原组可能保留；只删除本轮HTTP创建并已SQL验证所属群组的空人物组，不调用上游全局空组清理。
  for(const person of ownedPeople){assert.match(person.id,/^[a-f0-9-]{36}$/);assert.match(person.clusterGroupId,/^[a-f0-9-]{36}$/);execFileSync('docker',['exec','-i',id.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:`BEGIN;DELETE FROM person_group g WHERE g.id='${person.id}'AND g."clusterGroupId"='${person.clusterGroupId}'AND NOT EXISTS(SELECT 1 FROM person p WHERE p."personGroupId"=g.id);COMMIT;`,encoding:'utf8'});assert.equal(sql(`SELECT count(*)FROM person_group WHERE id='${person.id}'`),'0');}
  if(admin){const r=await request('cleanup-admin-logout','POST','/api/auth/logout',{token:admin});assert.equal(r.status,200);}
  for(const[role,old]of Object.entries(peers)){const c=inspect(role);assert.equal(c.Id,old.Id);assert.equal(c.State.StartedAt,old.State.StartedAt);}assert.equal(inspect('api').Id,api.Id);assert(fs.readFileSync(state+'/compose.json','utf8')===compose);if(initialDigest)assert.equal(protectedDigest(),initialDigest,'Protected configuration changed');
  assert.equal(sql('SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM album),(SELECT count(*)FROM "user"WHERE NOT "isAdmin"),(SELECT count(*)FROM futo_backups_jobs)'),'0|0|0|0');cleanup={memberAndKeyRemoved:true,originalComposeUnchanged:true,containersUnchanged:true,protectedConfigurationUnchanged:true,noMediaOrBackupJobs:true};
 }catch(error){failure??={message:redact(String(error.message))};cleanup={retainedForReconciliation:true};}
 fs.writeFileSync(out+'/aliases.json',JSON.stringify({runID,ids:aliases},null,2));const cases=records.filter(v=>v.label===(declared?'declared-key':'low-key'));const summary={kind:declared?'all_route_declared_permission_key':'all_route_low_permission_key',mode:declared?'declared-scopes':'low-key',runID,apiImage:id.api,assertionsPassed:!failure,failure,operations:cases.length,canaries:records.filter(v=>v.label.startsWith('canary-')).length,scopedSteps:records.filter(v=>v.label.startsWith('scope-')&&!v.label.startsWith('scope-canary-')).length,requests:records.length,statusCounts:cases.reduce((v,r)=>(v[r.status]=(v[r.status]??0)+1,v),{}),cleanup,evidence:out,scope:'Nonadmin API Key across all 399 routes, empty JSON and absent targets, plus personal-state scope readback; declared mode grants each required/implicit scope independently. Not all valid business payloads, admin-role, cross-owner or every permission combination.'};fs.writeFileSync(out+'/summary.json',JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
