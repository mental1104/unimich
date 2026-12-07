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
assert(['go-fresh-state','ts-state'].includes(state.split('/').at(-1)),'Owned main candidate/reference required');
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
const runID=`authaccess1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let cleanup;let adminToken;

/** redact 递归隐藏 value 中的会话和密钥字符串，保留正文结构供独立评审；布尔密码状态保留。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

/** 对 method/path 发起实际请求并严格核对 status；body 为协议 DTO，token 为本次内存会话。
 * 返回解析正文和响应头；只保存状态、标签与正文摘要，不把登录或密钥凭据写入证据。
 */
async function request(label,method,path,status,body,token,headers={}){
 const h={...headers};if(token)h.Authorization='Bearer '+token;if(body!==undefined)h['content-type']='application/json';const sessionId=authSession(token),startedAt=Date.now();
 const response=await fetch(base+path,{method,headers:h,body:body===undefined?undefined:JSON.stringify(body),redirect:'manual',signal:AbortSignal.timeout(10000)}),bytes=Buffer.from(await response.arrayBuffer()),value=bytes.length?JSON.parse(bytes.toString()):null;
 records.push({label,method,path,status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',response:redact(value),startedAt,finishedAt:Date.now(),authSessionId:sessionId,snapshot:snapshot()});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,status,label);if(status===204)assert.equal(bytes.length,0);return{body:value,headers:response.headers};
}

/** 对专属 database 容器执行 sql，返回纯文本；调用者只拼接已验证的测试 UUID 或摘要十六进制。
 * 此入口用于独立持久化核验和精确夹具 teardown，不作为业务 API 成功证据。
 */
function sql(statement){return execFileSync('docker',['exec','-i',`${identity.project}-database-1`,'psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}

/** 验证 value 是本轮可安全用于精确 SQL 清理的 UUID，返回单引号包裹的 SQL UUID 常量。 */
function uuid(value){assert.match(value,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);return `'${value}'`;}


const observations=[];
/** snapshot 只读取本轮账号的公开用户/会话/Key状态，原密码、PIN和令牌摘要不离开数据库。 */
function snapshot(){const ids=users.length?users.map(u=>uuid(u.id)).join(','):"'00000000-0000-4000-8000-000000000000'";return JSON.parse(sql(`SELECT json_build_object('users',(SELECT coalesce(json_agg((to_jsonb(u)-'password'-'pinCode')||jsonb_build_object('hasPIN',u."pinCode"IS NOT NULL)),'[]')FROM "user"u WHERE id IN(${ids})),'sessions',(SELECT coalesce(json_agg(json_build_object('id',s.id,'userId',s."userId",'parentId',s."parentId",'createdAt',s."createdAt",'updatedAt',s."updatedAt",'expiresAt',s."expiresAt",'pinExpiresAt',s."pinExpiresAt",'deviceOS',s."deviceOS",'deviceType',s."deviceType",'appVersion',s."appVersion",'isPendingSyncReset',s."isPendingSyncReset")),'[]')FROM session s WHERE "userId"IN(${ids})),'keys',(SELECT coalesce(json_agg(to_jsonb(k)-'key'),'[]')FROM api_key k WHERE "userId"IN(${ids})),'assets',(SELECT coalesce(json_agg(json_build_object('id',id,'ownerId',"ownerId",'path',"originalPath",'visibility',visibility,'favorite',"isFavorite",'checksum',encode(checksum,'hex'))),'[]')FROM asset WHERE "ownerId"IN(${ids})))`));}
/** authSession 查出本次实际Bearer所对应会话，仅保存UUID；不记录原令牌及其摘要。 */
function authSession(token){if(!token)return null;const hash=createHash('sha256').update(token).digest('hex');return sql(`SELECT id FROM session WHERE token=decode('${hash}','hex')`)||null;}
/** probe 通过真实认证接口检查凭据是否生效，避免只比较管理端列表。 */
async function probe(label,token,status=200,headers={}){return request(label,'POST','/api/auth/validateToken',status,{},token,headers);}
/** elevated 用公开状态回读本次会话权限，预期isElevated必须与锁定区域真实访问同时验证。 */
async function elevated(label,token,value){const r=await request(label,'GET','/api/auth/status',200,undefined,token);assert.equal(r.body.isElevated,value,label);return r.body;}
/** upload 为PIN范围生成唯一1970年SVG，记录真实字节和归属；不会使用已有照片。 */
async function upload(label,actor,visibility){const bytes=Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><desc>1970-'+label+'</desc><rect width="16" height="16" fill="#257ab5"/></svg>'),form=new FormData();for(const[k,v]of Object.entries({fileCreatedAt:'1970-01-02T12:00:00Z',fileModifiedAt:'1970-01-02T12:00:00Z',visibility}))form.set(k,v);form.set('assetData',new Blob([bytes]),label+'.svg');const startedAt=Date.now(),r=await fetch(base+'/api/assets',{method:'POST',headers:{Authorization:'Bearer '+actor.accessToken},body:form,signal:AbortSignal.timeout(30000)}),value=await r.json();records.push({label,method:'POST',path:'/api/assets',status:r.status,expectedStatus:201,result:r.status===201?'passed':'failed',response:redact(value),startedAt,finishedAt:Date.now(),authSessionId:authSession(actor.accessToken),snapshot:snapshot()});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(r.status,201,label);assert.equal(value.status,'created');return {id:value.id,sha256:createHash('sha256').update(bytes).digest('hex'),bytes:bytes.length,owner:actor.id};}
/** original 核对锁定/普通原片的真实读取；成功必须完整字节一致，错误正文完整保存。 */
async function original(label,token,asset,status){const startedAt=Date.now(),r=await fetch(base+'/api/assets/'+asset.id+'/original',{headers:{Authorization:'Bearer '+token},signal:AbortSignal.timeout(10000)}),bytes=Buffer.from(await r.arrayBuffer()),value=r.headers.get('content-type')?.includes('json')?JSON.parse(bytes):{bytes:bytes.length,sha256:createHash('sha256').update(bytes).digest('hex')};records.push({label,method:'GET',path:'/api/assets/'+asset.id+'/original',status:r.status,expectedStatus:status,result:r.status===status?'passed':'failed',response:redact(value),startedAt,finishedAt:Date.now(),authSessionId:authSession(token),snapshot:snapshot()});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(r.status,status,label);if(status===200)assert.deepEqual(value,{bytes:asset.bytes,sha256:asset.sha256});}
/** favorite 检查锁定资产写权限和实际持久化，拒绝请求不能修改任何已存在的收藏状态。 */
async function favorite(label,token,asset,status,value){const before=snapshot().assets.find(v=>v.id===asset.id);await request(label,'PUT','/api/assets',status,{ids:[asset.id],isFavorite:value},token);const after=snapshot().assets.find(v=>v.id===asset.id);assert.equal(after.favorite,status===204?value:before.favorite,label);}
/** keyMeta 验证正常列表/详情从不返回秘密，创建/轮换才返回新秘密；真实凭据仅留内存。 */
function keyMeta(value,secret=false){const values=Array.isArray(value)?value:[value];for(const row of values){assert.equal(typeof row.id,'string');assert(!('key'in row));assert.equal('secret'in row,secret);if(secret){assert.equal(typeof row.secret,'string');assert.equal(row.apiKey.id,row.id);assert(!('secret'in row.apiKey));}}return value;}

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
  const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false,quotaSizeInBytes:33554432,avatarColor:'blue'};
  const user=(await request('create-'+suffix,'POST','/api/admin/users',201,credentials,admin.accessToken)).body;
  users.push({id:user.id,cluster:user.clusterGroupId,email:credentials.email});
  assert(!('password'in user));assert(!('pinCode'in user));
  const login=await request('login-'+suffix,'POST','/api/auth/login',201,credentials);
  assert(login.headers.get('set-cookie').includes('HttpOnly'));assert(login.headers.get('set-cookie').includes('SameSite=Lax'));
  actors.push({...credentials,...login.body,id:user.id});
 }
 const [a,b]=actors;

 const peer=(await request('pin-peer-login','POST','/api/auth/login',201,{email:a.email,password:a.password})).body;
 const plain=await upload('fixture-normal-1970',a,'timeline'),locked=await upload('fixture-locked-1970',a,'locked');
 await original('pin-normal-without-pin',a.accessToken,plain,200);await original('pin-locked-without-pin',a.accessToken,locked,404);await favorite('pin-write-without-pin',a.accessToken,locked,400,true);
 await request('pin-unlock-without-pin','POST','/api/auth/session/unlock',400,{pinCode:'123456'},a.accessToken);await request('pin-change-without-pin','PUT','/api/auth/pin-code',400,{pinCode:'123456',newPinCode:'654321'},a.accessToken);await request('pin-reset-without-pin','DELETE','/api/auth/pin-code',400,{password:a.password},a.accessToken);
 for(const [label,value]of [['short','12345'],['long','1234567'],['letters','abc123'],['four','1234']])await request('pin-invalid-'+label,'POST','/api/auth/pin-code',400,{pinCode:value},a.accessToken);
 await request('pin-create','POST','/api/auth/pin-code',204,{pinCode:'123456'},a.accessToken);await request('pin-create-again','POST','/api/auth/pin-code',400,{pinCode:'123456'},a.accessToken);
 await request('pin-peer-unlock','POST','/api/auth/session/unlock',204,{pinCode:'123456'},peer.accessToken);await elevated('pin-main-isolated',a.accessToken,false);await elevated('pin-peer-elevated',peer.accessToken,true);await original('pin-main-denied-peer-unlocked',a.accessToken,locked,404);await original('pin-peer-read',peer.accessToken,locked,200);
 await request('pin-main-wrong','POST','/api/auth/session/unlock',400,{pinCode:'000000'},a.accessToken);await request('pin-main-wrong-again','POST','/api/auth/session/unlock',400,{pinCode:'000000'},a.accessToken);await elevated('pin-main-wrong-stays-locked',a.accessToken,false);
 await request('pin-main-unlock','POST','/api/auth/session/unlock',204,{pinCode:'123456'},a.accessToken);await original('pin-main-read',a.accessToken,locked,200);await favorite('pin-main-write',a.accessToken,locked,204,true);
 await request('pin-change-wrong-old','PUT','/api/auth/pin-code',400,{pinCode:'000000',newPinCode:'654321'},a.accessToken);await request('pin-change','PUT','/api/auth/pin-code',204,{pinCode:'123456',newPinCode:'654321'},a.accessToken);await elevated('pin-change-peer-preserved',peer.accessToken,true);
 await request('pin-main-lock','POST','/api/auth/session/lock',204,undefined,a.accessToken);await request('pin-main-lock-again','POST','/api/auth/session/lock',204,undefined,a.accessToken);await original('pin-main-denied-after-lock',a.accessToken,locked,404);await original('pin-normal-after-lock',a.accessToken,plain,200);await favorite('pin-write-denied-after-lock',a.accessToken,locked,400,false);
 await request('pin-old-no-longer-valid','POST','/api/auth/session/unlock',400,{pinCode:'123456'},a.accessToken);await request('pin-new-unlock','POST','/api/auth/session/unlock',204,{pinCode:'654321'},a.accessToken);
 await request('pin-reset-wrong-password','DELETE','/api/auth/pin-code',400,{password:'wrong-fixture'},a.accessToken);await request('pin-reset-wrong-pin','DELETE','/api/auth/pin-code',400,{pinCode:'000000'},a.accessToken);await request('pin-reset','DELETE','/api/auth/pin-code',204,{pinCode:'654321'},a.accessToken);await elevated('pin-reset-main-locked',a.accessToken,false);await elevated('pin-reset-peer-locked',peer.accessToken,false);await original('pin-reset-read-denied',peer.accessToken,locked,404);
 await request('pin-create-for-revoke','POST','/api/auth/pin-code',204,{pinCode:'123456'},a.accessToken);await request('pin-peer-unlock-for-revoke','POST','/api/auth/session/unlock',204,{pinCode:'123456'},peer.accessToken);const peerId=snapshot().sessions.find(s=>s.id===authSession(peer.accessToken)).id;await request('pin-peer-revoke','DELETE','/api/sessions/'+peerId,204,undefined,a.accessToken);await probe('pin-revoked-token',peer.accessToken,401);await request('pin-reset-by-password','DELETE','/api/auth/pin-code',204,{password:a.password},a.accessToken);

 const missing='00000000-0000-4000-8000-000000000001',sessionPath='/api/sessions';
 const child=(await request('sessions-create-device','POST',sessionPath,201,{duration:600,deviceOS:'FixtureOS1970',deviceType:'Phone1970'},a.accessToken)).body;await probe('sessions-created-token-valid',child.token);assert.equal(child.deviceOS,'FixtureOS1970');assert.equal(child.deviceType,'Phone1970');
 await request('sessions-put','PUT',sessionPath+'/'+child.id,200,{isPendingSyncReset:true,deviceOS:'ignored'},a.accessToken);await request('sessions-patch','PATCH',sessionPath+'/'+child.id,200,{isPendingSyncReset:false,deviceType:'ignored'},a.accessToken);let row=snapshot().sessions.find(s=>s.id===child.id);assert.equal(row.isPendingSyncReset,false);assert.equal(row.deviceOS,'FixtureOS1970');assert.equal(row.deviceType,'Phone1970');
 await request('sessions-device-only-no-update','PUT',sessionPath+'/'+child.id,400,{deviceOS:'ignored'},a.accessToken);await request('sessions-invalid-flag','PATCH',sessionPath+'/'+child.id,400,{isPendingSyncReset:null},a.accessToken);
 const listed=(await request('sessions-list','GET',sessionPath,200,undefined,a.accessToken)).body;assert.equal(listed.filter(s=>s.current).length,1);assert(listed.some(s=>s.id===child.id));assert(listed.every(s=>snapshot().sessions.find(v=>v.id===s.id)?.userId===a.id));
 await request('sessions-unknown-put','PUT',sessionPath+'/'+missing,400,{isPendingSyncReset:true},a.accessToken);await request('sessions-cross-put','PUT',sessionPath+'/'+child.id,400,{isPendingSyncReset:true},b.accessToken);await request('sessions-cross-delete','DELETE',sessionPath+'/'+child.id,400,undefined,b.accessToken);await request('sessions-cross-lock','POST',sessionPath+'/'+child.id+'/lock',400,undefined,b.accessToken);
 await request('sessions-lock','POST',sessionPath+'/'+child.id+'/lock',204,undefined,a.accessToken);await request('sessions-lock-again','POST',sessionPath+'/'+child.id+'/lock',204,undefined,a.accessToken);await elevated('sessions-locked-status',child.token,false);await request('sessions-unknown-lock','POST',sessionPath+'/'+missing+'/lock',400,undefined,a.accessToken);await request('sessions-unknown-delete','DELETE',sessionPath+'/'+missing,400,undefined,a.accessToken);
 await request('sessions-self-delete','DELETE',sessionPath+'/'+child.id,204,undefined,child.token);await probe('sessions-self-token-revoked',child.token,401);await request('sessions-repeat-delete','DELETE',sessionPath+'/'+child.id,400,undefined,a.accessToken);await probe('sessions-other-owner-valid',b.accessToken);
 const allChild=(await request('sessions-create-for-delete-all','POST',sessionPath,201,{duration:300},a.accessToken)).body;await request('sessions-delete-all','DELETE',sessionPath,204,undefined,a.accessToken);await probe('sessions-peer-revoked-by-all',allChild.token,401);await probe('sessions-current-preserved',a.accessToken);await probe('sessions-other-user-preserved',b.accessToken);await request('sessions-delete-all-again','DELETE',sessionPath,204,undefined,a.accessToken);assert.equal((await request('sessions-list-after-all','GET',sessionPath,200,undefined,a.accessToken)).body.length,1);

 const keys='/api/api-keys';await request('keys-empty-permissions','POST',keys,400,{permissions:[]},a.accessToken);await request('keys-unknown-permission','POST',keys,400,{permissions:['invented.permission']},a.accessToken);
 const readOnly=keyMeta((await request('keys-create-limited','POST',keys,201,{name:'Limited1970',permissions:['user.read']},a.accessToken)).body,true),readHeaders={'x-api-key':readOnly.secret};keyMeta((await request('keys-current','GET',keys+'/me',200,undefined,undefined,readHeaders)).body);await request('keys-allowed-user-read','GET','/api/users/me',200,undefined,undefined,readHeaders);await request('keys-denied-user-write','PATCH','/api/users/me',403,{name:'Denied1970'},undefined,readHeaders);await request('keys-denied-list','GET',keys,403,undefined,undefined,readHeaders);
 keyMeta((await request('keys-list','GET',keys,200,undefined,a.accessToken)).body);keyMeta((await request('keys-detail','GET',keys+'/'+readOnly.id,200,undefined,a.accessToken)).body);
 const unchanged=snapshot().keys.find(v=>v.id===readOnly.id);await request('keys-empty-put','PUT',keys+'/'+readOnly.id,500,{},a.accessToken);assert.deepEqual(snapshot().keys.find(v=>v.id===readOnly.id),unchanged);await request('keys-empty-patch','PATCH',keys+'/'+readOnly.id,500,{},a.accessToken);assert.deepEqual(snapshot().keys.find(v=>v.id===readOnly.id),unchanged);
 await request('keys-legacy-alias-rejected','POST',keys,400,{permissions:['asset.create']},a.accessToken);
 await request('keys-put-permissions','PUT',keys+'/'+readOnly.id,200,{name:'Limited-put1970',permissions:['user.read','user.update']},a.accessToken);await request('keys-new-permission-active','PATCH','/api/users/me',200,{name:'Key update1970'},undefined,readHeaders);await request('keys-patch-permissions','PATCH',keys+'/'+readOnly.id,200,{name:'Limited-patch1970',permissions:['user.read']},a.accessToken);await request('keys-removed-permission-denied','PATCH','/api/users/me',403,{name:'Denied1970'},undefined,readHeaders);keyMeta((await request('keys-persisted','GET',keys+'/'+readOnly.id,200,undefined,a.accessToken)).body);
 const parent=keyMeta((await request('keys-create-delegator','POST',keys,201,{name:'Delegator1970',permissions:['apiKey.create','apiKey.read','apiKey.update','apiKey.rotate','user.read']},a.accessToken)).body,true),parentHeaders={'x-api-key':parent.secret};await request('keys-escalation-create','POST',keys,400,{name:'Denied1970',permissions:['all']},undefined,parentHeaders);await request('keys-escalation-put','PUT',keys+'/'+readOnly.id,400,{permissions:['all']},undefined,parentHeaders);await request('keys-escalation-patch','PATCH',keys+'/'+readOnly.id,400,{permissions:['asset.read']},undefined,parentHeaders);
 const full=keyMeta((await request('keys-create-full','POST',keys,201,{name:'Full1970',permissions:['all']},a.accessToken)).body,true);await request('keys-escalation-rotate','POST',keys+'/'+full.id+'/rotate',400,undefined,undefined,parentHeaders);await probe('keys-full-still-valid',undefined,200,{'x-api-key':full.secret});
 const delegated=keyMeta((await request('keys-delegated-allowed','POST',keys,201,{name:'Delegated1970',permissions:['user.read']},undefined,parentHeaders)).body,true);await request('keys-delegated-valid','GET','/api/users/me',200,undefined,undefined,{'x-api-key':delegated.secret});
 const foreign=keyMeta((await request('keys-other-user-create','POST',keys,201,{name:'Foreign1970',permissions:['user.read']},b.accessToken)).body,true);await request('keys-cross-read','GET',keys+'/'+foreign.id,400,undefined,a.accessToken);await request('keys-cross-put','PUT',keys+'/'+foreign.id,400,{name:'Denied1970'},a.accessToken);await request('keys-cross-patch','PATCH',keys+'/'+foreign.id,400,{permissions:['all']},a.accessToken);await request('keys-cross-rotate','POST',keys+'/'+foreign.id+'/rotate',400,undefined,a.accessToken);await request('keys-cross-delete','DELETE',keys+'/'+foreign.id,400,undefined,a.accessToken);
 const foreignBefore=snapshot().keys.find(v=>v.id===foreign.id);
 for(const[owner,target]of [['foreign',foreign.id],['missing',missing]]){
  await request('keys-parent-'+owner+'-put','PUT',keys+'/'+target,400,{permissions:['all']},undefined,parentHeaders);
  await request('keys-parent-'+owner+'-patch','PATCH',keys+'/'+target,400,{permissions:['asset.read']},undefined,parentHeaders);
  await request('keys-parent-'+owner+'-empty','PUT',keys+'/'+target,400,{},undefined,parentHeaders);
  await request('keys-parent-'+owner+'-rotate','POST',keys+'/'+target+'/rotate',400,undefined,undefined,parentHeaders);
 }
 assert.deepEqual(snapshot().keys.find(v=>v.id===foreign.id),foreignBefore);
 await request('keys-update-empty-permissions','PUT',keys+'/'+readOnly.id,400,{permissions:[]},a.accessToken);await request('keys-update-unknown-permission','PATCH',keys+'/'+readOnly.id,400,{permissions:['invented.permission']},a.accessToken);
 const rotated=keyMeta((await request('keys-rotate','POST',keys+'/'+readOnly.id+'/rotate',201,undefined,a.accessToken)).body,true);assert.notEqual(rotated.secret,readOnly.secret);await probe('keys-previous-secret-denied',undefined,401,readHeaders);await request('keys-rotated-secret-valid','GET','/api/users/me',200,undefined,undefined,{'x-api-key':rotated.secret});const stored=createHash('sha256').update(rotated.secret).digest('hex');assert.equal(sql(`SELECT count(*)FROM api_key WHERE id=${uuid(rotated.id)}AND "userId"=${uuid(a.id)}AND key=decode('${stored}','hex')`),'1');
 await request('keys-delete','DELETE',keys+'/'+readOnly.id,204,undefined,a.accessToken);await probe('keys-deleted-secret-denied',undefined,401,{'x-api-key':rotated.secret});await request('keys-repeat-delete','DELETE',keys+'/'+readOnly.id,400,undefined,a.accessToken);await request('keys-foreign-still-valid','GET','/api/users/me',200,undefined,undefined,{'x-api-key':foreign.secret});
 await request('sessions-final-self-delete','DELETE',sessionPath+'/'+authSession(a.accessToken),204,undefined,a.accessToken);await probe('sessions-final-old-token-denied',a.accessToken,401);await probe('sessions-final-other-user-valid',b.accessToken);

}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{if(users.length){const ids=users.map(u=>uuid(u.id)).join(',');for(const user of users)await request('cleanup-user-worker','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);const end=Date.now()+60000;while(sql('SELECT count(*)FROM "user"WHERE id IN('+ids+')')!=='0'){assert(Date.now()<end,'Owned user deletion timeout');await new Promise(done=>setTimeout(done,200));}assert.equal(sql('SELECT(SELECT count(*)FROM asset WHERE "ownerId"IN('+ids+')),(SELECT count(*)FROM session WHERE "userId"IN('+ids+')),(SELECT count(*)FROM api_key WHERE "userId"IN('+ids+'))'),'0|0|0');for(const user of users)sql('DELETE FROM cluster_group g WHERE id='+uuid(user.cluster)+'AND NOT EXISTS(SELECT 1 FROM "user"u WHERE u."clusterGroupId"=g.id)AND NOT EXISTS(SELECT 1 FROM person_group p WHERE p."clusterGroupId"=g.id)');const paths=JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',"const fs=require('fs'),ids=JSON.parse(fs.readFileSync(0)),paths=[];for(const id of ids)for(const area of['upload','profile','thumbs','encoded-video','library'])if(fs.existsSync('/data/'+area+'/'+id))paths.push(area+'/'+id);console.log(JSON.stringify(paths));"],{input:JSON.stringify(users.map(v=>v.id)),encoding:'utf8'}));assert.deepEqual(paths,[]);cleanup={remainingUsers:0,remainingAssets:0,remainingSessions:0,remainingKeys:0,remainingFiles:paths};}if(adminToken)await request('cleanup-admin-session','POST','/api/auth/logout',200,undefined,adminToken);}
 catch(error){failure??={message:error.message};cleanup={error:error.message};}
 writeFileSync(resolve(output,'fixtures.json'),JSON.stringify(users,null,2));const summary={kind:'pin_device_key_access_lifecycle',apiImage:identity.api,workerImage:identity.worker,clientSHA256:createHash('sha256').update(readFileSync(fileURLToPath(import.meta.url))).digest('hex'),runID,requests:records.length,passed:records.filter(v=>v.result==='passed').length,failed:records.filter(v=>v.result==='failed').length,assertionsPassed:!failure,executionCompleted:!failure,failure,cleanup,evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
