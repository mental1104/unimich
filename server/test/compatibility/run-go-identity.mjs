/** 通过独立 HTTP 客户端验证 Go 身份、偏好、会话及原 worker 删除闭环；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';

const state=resolve(process.argv[2]??'');
assert(process.argv[2]?.startsWith('/'),'Absolute private stack state is required');
const repository=resolve(dirname(fileURLToPath(import.meta.url)),'../../..');
assert(state!==repository&&!state.startsWith(repository+'/'),'Private state must be outside the repository');
const identity=JSON.parse(readFileSync(resolve(state,'identity.json'),'utf8'));
assert.equal(identity.project,`immich-contract-${createHash('sha256').update(state).digest('hex').slice(0,10)}`);
const container=JSON.parse(execFileSync('docker',['inspect',`${identity.project}-api-1`],{encoding:'utf8'}))[0];
assert.equal(container.Image,identity.api);
assert.deepEqual(container.Config.Entrypoint,['/immich-api']);
assert.equal(container.Config.Labels['com.docker.compose.project'],identity.project);
assert(container.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
const network=container.NetworkSettings.Networks[`${identity.project}_default`];
assert(network?.IPAddress);
assert.equal(JSON.parse(execFileSync('docker',['network','inspect',network.NetworkID],{encoding:'utf8'}))[0].Internal,true);
const database=JSON.parse(execFileSync('docker',['inspect',`${identity.project}-database-1`],{encoding:'utf8'}))[0];
assert.equal(database.Config.Labels['com.docker.compose.project'],identity.project);
assert.equal(database.Image,identity.postgres);
assert(database.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
const base=`http://${network.IPAddress}:2283`;
const runID=`identity1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let cleanup;let adminToken;

/** redact 递归隐藏 value 中的会话和密钥字符串，保留正文结构供独立评审；布尔密码状态保留。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

/** 对 method/path 发起实际请求并严格核对 status；body 为协议 DTO，token 为本次内存会话。
 * 返回解析正文和响应头；只保存状态、标签与正文摘要，不把登录或密钥凭据写入证据。
 */
async function request(label,method,path,status,body,token,headers={}){
 const h={...headers};if(token)h.Authorization=`Bearer ${token}`;if(body!==undefined)h['content-type']='application/json';
 const response=await fetch(base+path,{method,headers:h,body:body===undefined?undefined:JSON.stringify(body),redirect:'manual',signal:AbortSignal.timeout(10000)});
 const bytes=Buffer.from(await response.arrayBuffer());const value=bytes.length?JSON.parse(bytes.toString()):null;
 records.push({label,method,path,status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',bytes:bytes.length,response:redact(value)});
 writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));
 assert.equal(response.status,status,`${label}: unexpected status`);
 if(status===204)assert.equal(bytes.length,0);
 return {body:value,headers:response.headers};
}

/** 对专属 database 容器执行 sql，返回纯文本；调用者只拼接已验证的测试 UUID 或摘要十六进制。
 * 此入口用于独立持久化核验和精确夹具 teardown，不作为业务 API 成功证据。
 */
function sql(statement){return execFileSync('docker',['exec','-i',`${identity.project}-database-1`,'psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}

/** 验证 value 是本轮可安全用于精确 SQL 清理的 UUID，返回单引号包裹的 SQL UUID 常量。 */
function uuid(value){assert.match(value,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);return `'${value}'`;}

try{
 // 健康等待只用于确认连接就绪，不计作业务用例通过；镜像和网络归属已在前面核验。
 const deadline=Date.now()+60000;
 while(true){try{const response=await fetch(base+'/api/server/ping',{signal:AbortSignal.timeout(2000)});if(response.status===200&&(await response.json()).res==='pong')break;}catch{}assert(Date.now()<deadline,'Go API did not become ready');await new Promise(resolve=>setTimeout(resolve,250));}
 const adminFile=resolve(state,'admin.json');
 const adminCredentials=existsSync(adminFile)?JSON.parse(readFileSync(adminFile,'utf8')):{email:'go-identity-admin@example.invalid',password:randomBytes(24).toString('hex'),name:'Go contract admin'};
 if(!existsSync(adminFile)){const response=await request('first-admin-signup','POST','/api/auth/admin-sign-up',201,{...adminCredentials,isAdmin:false,shouldChangePassword:false,quotaSizeInBytes:1,storageLabel:'ignored'});writeFileSync(adminFile,JSON.stringify(adminCredentials),{mode:0o600});chmodSync(adminFile,0o600);assert.equal(response.body.isAdmin,true);assert.equal(response.body.shouldChangePassword,true);assert.equal(response.body.quotaSizeInBytes,null);assert.equal(response.body.storageLabel,'admin');}
 const admin=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body;
 adminToken=admin.accessToken;
 const actors=[];
 for(const suffix of ['a','b']){
  const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false,quotaSizeInBytes:33554432};
  const user=(await request('create-'+suffix,'POST','/api/admin/users',201,credentials,admin.accessToken)).body;
  users.push({id:user.id,cluster:user.clusterGroupId,email:credentials.email});
  assert(!('password'in user));assert(!('pinCode'in user));
  const login=await request('login-'+suffix,'POST','/api/auth/login',201,credentials);
  assert(login.headers.get('set-cookie').includes('HttpOnly'));assert(login.headers.get('set-cookie').includes('SameSite=Lax'));
  actors.push({...credentials,...login.body,id:user.id});
 }
 const [a,b]=actors;
 await request('missing-session','GET','/api/users/me',401);
 await request('wrong-password','POST','/api/auth/login',401,{email:a.email,password:'incorrect'});
 await request('invalid-login','POST','/api/auth/login',400,{email:'invalid'});
 assert.equal((await request('bearer-user','GET','/api/users/me',200,undefined,a.accessToken)).body.id,a.id);
 assert.equal((await request('cookie-user','GET','/api/users/me',200,undefined,undefined,{Cookie:`immich_access_token=${a.accessToken}`})).body.id,a.id);
 assert.equal((await request('legacy-header-user','GET','/api/users/me',200,undefined,undefined,{'x-immich-user-token':a.accessToken})).body.id,a.id);
 await request('normal-user-not-admin','GET','/api/admin/users',403,undefined,a.accessToken);
 const sessionHash=createHash('sha256').update(a.accessToken).digest('hex');
 assert.equal(sql(`BEGIN READ ONLY; SELECT count(*) FROM session WHERE "userId"=${uuid(a.id)} AND token=decode('${sessionHash}','hex'); COMMIT;`),'1');
 const keysPath='/api/api-keys';
 await request('empty-key-permissions','POST',keysPath,400,{permissions:[]},a.accessToken);
 await request('unknown-key-permission','POST',keysPath,400,{permissions:['invented.permission']},a.accessToken);
 const created=(await request('key-create','POST',keysPath,201,{name:runID,permissions:['user.read']},a.accessToken)).body;
 assert.equal(created.apiKey.id,created.id);assert.equal(typeof created.secret,'string');
 const keyHeaders={'x-api-key':created.secret};
 assert.equal((await request('key-current','GET',keysPath+'/me',200,undefined,undefined,keyHeaders)).body.id,created.id);
 assert.equal((await request('key-user-read','GET','/api/users/me',200,undefined,undefined,keyHeaders)).body.id,a.id);
 await request('key-not-granted-list','GET',keysPath,403,undefined,undefined,keyHeaders);
 await request('session-priority-over-key','GET','/api/users/me',401,undefined,'invalid',keyHeaders);
 const list=(await request('key-list','GET',keysPath,200,undefined,a.accessToken)).body;
 assert(list.some(k=>k.id===created.id));assert(list.every(k=>!('secret'in k)&&!('key'in k)));
 await request('key-owner-read','GET',keysPath+'/'+created.id,200,undefined,a.accessToken);
 await request('key-other-user-read','GET',keysPath+'/'+created.id,400,undefined,b.accessToken);
 await request('key-other-user-update','PUT',keysPath+'/'+created.id,400,{name:'denied'},b.accessToken);
 await request('key-put','PUT',keysPath+'/'+created.id,200,{name:'identity-put'},a.accessToken);
 await request('key-patch','PATCH',keysPath+'/'+created.id,200,{name:'identity-patch'},a.accessToken);
 assert.equal((await request('key-update-persisted','GET',keysPath+'/'+created.id,200,undefined,a.accessToken)).body.name,'identity-patch');
 const rotated=(await request('key-rotate','POST',keysPath+'/'+created.id+'/rotate',201,undefined,a.accessToken)).body;
 assert.notEqual(rotated.secret,created.secret);
 await request('old-key-revoked','GET','/api/users/me',401,undefined,undefined,keyHeaders);
 await request('rotated-key-valid','GET','/api/users/me',200,undefined,undefined,{'x-api-key':rotated.secret});
 const keyHash=createHash('sha256').update(rotated.secret).digest('hex');
 assert.equal(sql(`BEGIN READ ONLY; SELECT count(*) FROM api_key WHERE id=${uuid(created.id)} AND "userId"=${uuid(a.id)} AND key=decode('${keyHash}','hex'); COMMIT;`),'1');
 await request('key-delete','DELETE',keysPath+'/'+created.id,204,undefined,a.accessToken);
 await request('deleted-key-revoked','GET','/api/users/me',401,undefined,undefined,{'x-api-key':rotated.secret});
 await request('profile-put','PUT','/api/users/me',200,{name:'Go 1970 测试'},a.accessToken);
 assert.equal((await request('profile-persisted','GET','/api/users/me',200,undefined,a.accessToken)).body.name,'Go 1970 测试');
 await request('profile-avatar-invalid','PUT','/api/users/me',400,{avatarColor:'not-a-color'},a.accessToken);
 await request('profile-avatar-set','PATCH','/api/users/me',200,{avatarColor:'purple'},a.accessToken);
 assert.equal((await request('profile-avatar-persisted','GET','/api/users/me',200,undefined,a.accessToken)).body.avatarColor,'purple');
 await request('profile-avatar-clear','PUT','/api/users/me',200,{avatarColor:null},a.accessToken);
 assert.equal(sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id=${uuid(a.id)} AND "avatarColor" IS NULL; COMMIT;`),'1');
 await request('profile-email-already-used','PUT','/api/users/me',400,{email:b.email},a.accessToken);
 await request('preferences-null-rejected','PATCH','/api/users/me/preferences',400,{memories:{enabled:null}},a.accessToken);
 await request('preferences-zero-duration','PATCH','/api/users/me/preferences',400,{memories:{duration:0}},a.accessToken);
 assert.equal((await request('preferences-case-sensitive-fields','PATCH','/api/users/me/preferences',200,{memories:{Enabled:false}},a.accessToken)).body.memories.enabled,true);
 await request('preferences-disabled','PUT','/api/users/me/preferences',200,{memories:{enabled:false}},a.accessToken);
 await request('preferences-duration','PATCH','/api/users/me/preferences',200,{memories:{duration:11}},a.accessToken);
 const preferences=(await request('preferences-persisted','GET','/api/users/me/preferences',200,undefined,a.accessToken)).body;
 assert.equal(preferences.memories.enabled,false);assert.equal(preferences.memories.duration,11);
 await request('preferences-reset-defaults','PATCH','/api/users/me/preferences',200,{memories:{enabled:true,duration:5}},a.accessToken);
 assert.equal(sql(`BEGIN READ ONLY; SELECT count(*) FROM user_metadata WHERE "userId"=${uuid(a.id)} AND key='preferences' AND value='{}'::jsonb; COMMIT;`),'1');
 await request('onboarding-set','PUT','/api/users/me/onboarding',200,{isOnboarded:true},a.accessToken);
 assert.equal((await request('onboarding-persisted','GET','/api/users/me/onboarding',200,undefined,a.accessToken)).body.isOnboarded,true);
 assert.equal((await request('onboarding-login','POST','/api/auth/login',201,{email:a.email,password:a.password})).body.isOnboarded,true);
 await request('onboarding-delete','DELETE','/api/users/me/onboarding',204,undefined,a.accessToken);
 assert.equal((await request('onboarding-reset','GET','/api/users/me/onboarding',200,undefined,a.accessToken)).body.isOnboarded,false);
 const child=(await request('child-session-create','POST','/api/sessions',201,{duration:300,deviceOS:'test',deviceType:'contract'},a.accessToken)).body;
 await request('child-session-valid','GET','/api/users/me',200,undefined,child.token);
 await request('child-session-other-account','DELETE','/api/sessions/'+child.id,400,undefined,b.accessToken);
 await request('child-session-sync-reset','PUT','/api/sessions/'+child.id,200,{isPendingSyncReset:true},a.accessToken);
 const sessions=(await request('child-session-persisted','GET','/api/sessions',200,undefined,a.accessToken)).body;
 assert.equal(sessions.filter(s=>s.current).length,1);assert.equal(sessions.find(s=>s.id===child.id).isPendingSyncReset,true);
 await request('child-session-delete','DELETE','/api/sessions/'+child.id,204,undefined,a.accessToken);
 await request('child-session-revoked','GET','/api/users/me',401,undefined,child.token);
 const expiring=(await request('expiring-session-create','POST','/api/sessions',201,{duration:1},a.accessToken)).body;
 await new Promise(resolve=>setTimeout(resolve,1200));
 await request('expired-session-denied','GET','/api/users/me',401,undefined,expiring.token);
 await request('pin-create','POST','/api/auth/pin-code',204,{pinCode:'123456'},a.accessToken);
 await request('pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'123456'},a.accessToken);
 const ownSession=sessions.find(s=>s.current).id;
 // 只把本客户端的精确会话移到续期边界，用于验证下一次真实 HTTP 认证是否续期。
 sql(`BEGIN; UPDATE session SET "pinExpiresAt"=now()+interval '1 minute' WHERE id=${uuid(ownSession)} AND "userId"=${uuid(a.id)}; COMMIT;`);
 const status=(await request('pin-sliding-extension','GET','/api/auth/status',200,undefined,a.accessToken)).body;
 assert.equal(status.isElevated,true);assert(Date.parse(status.pinExpiresAt)>Date.now()+290000);assert(Date.parse(status.pinExpiresAt)<Date.now()+310000);
 await request('pin-lock','POST','/api/auth/session/lock',204,undefined,a.accessToken);
 assert.equal((await request('pin-lock-persisted','GET','/api/auth/status',200,undefined,a.accessToken)).body.isElevated,false);
 await request('pin-reset','DELETE','/api/auth/pin-code',204,{password:a.password},a.accessToken);
 assert.equal((await request('pin-reset-persisted','GET','/api/auth/status',200,undefined,a.accessToken)).body.pinCode,false);
 const extra=(await request('extra-login','POST','/api/auth/login',201,{email:a.email,password:a.password})).body;
 const nextPassword=randomBytes(20).toString('hex');
 await request('change-password','POST','/api/auth/change-password',200,{password:a.password,newPassword:nextPassword},a.accessToken);
 await request('other-session-revoked','GET','/api/users/me',401,undefined,extra.accessToken);
 await request('current-session-preserved','GET','/api/users/me',200,undefined,a.accessToken);
 await request('old-password-invalid','POST','/api/auth/login',401,{email:a.email,password:a.password});
 const next=(await request('new-password-valid','POST','/api/auth/login',201,{email:a.email,password:nextPassword})).body;
 await request('logout','POST','/api/auth/logout',200,undefined,next.accessToken);
 await request('logged-out-session-invalid','GET','/api/users/me',401,undefined,next.accessToken);
 const legacyPassword=randomBytes(20).toString('hex');
 await request('legacy-profile-password','PATCH','/api/users/me',200,{password:legacyPassword},a.accessToken);
 await request('legacy-old-password-invalid','POST','/api/auth/login',401,{email:a.email,password:nextPassword});
 await request('legacy-password-valid','POST','/api/auth/login',201,{email:a.email,password:legacyPassword});
 const trashed=(await request('user-soft-delete','DELETE','/api/admin/users/'+b.id,200,{force:false},adminToken)).body;
 assert.equal(trashed.status,'deleted');assert(trashed.deletedAt);
 await request('soft-deleted-user-denied','GET','/api/users/me',401,undefined,b.accessToken);
 assert.equal((await request('admin-read-soft-deleted','GET','/api/admin/users/'+b.id,200,undefined,adminToken)).body.id,b.id);
 assert.deepEqual((await request('soft-deleted-user-sessions-hidden','GET','/api/admin/users/'+b.id+'/sessions',200,undefined,adminToken)).body,[]);
 assert.equal((await request('user-restore','POST','/api/admin/users/'+b.id+'/restore',200,undefined,adminToken)).body.status,'active');
 await request('restored-user-valid','GET','/api/users/me',200,undefined,b.accessToken);
 await request('missing-user-preferences','GET','/api/admin/users/00000000-0000-4000-8000-000000000001/preferences',400,undefined,adminToken);
 await request('admin-own-delete-forbidden','DELETE','/api/admin/users/'+admin.userId,403,{force:true},adminToken);
}catch(error){failure={message:error.message};}
finally{
 try{
  if(users.length){
   const ids=users.map(u=>uuid(u.id)).join(',');
   // 只操作本客户端刚创建且无资产的账号，通过公开删除请求交由原 worker 清理。
   assert.equal(sql(`BEGIN READ ONLY; SELECT count(*) FROM asset WHERE "ownerId" IN (${ids}); COMMIT;`),'0');
   for(const user of users){const result=(await request('cleanup-user-worker','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken)).body;assert.equal(result.status,'removing');}
   const deadline=Date.now()+30000;let remaining;
   while(true){remaining=Number(sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id IN (${ids}); COMMIT;`));if(remaining===0)break;assert(Date.now()<deadline,'Original worker did not finish user deletion');await new Promise(resolve=>setTimeout(resolve,250));}
   cleanup={method:'Go HTTP deletion -> BullMQ -> original TypeScript worker; read-only database terminal check',remainingUsers:remaining};
   assert.equal(cleanup.remainingUsers,0);
  }
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'partial_go_identity_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,scope:'identity subset only; full HTTP suite remains required',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
