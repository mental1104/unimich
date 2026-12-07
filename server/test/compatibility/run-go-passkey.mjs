/** 通过独立 HTTP 客户端验证只读服务器信息、配置可见范围与统计；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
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
// 同一客户端允许冻结的 TS 参照和 Go 候选，实际镜像身份写入运行证据。
assert.equal(container.Config.Labels['com.docker.compose.project'],identity.project);
assert(container.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
const network=container.NetworkSettings.Networks[`${identity.project}_default`];
assert(network?.IPAddress);
assert.equal(JSON.parse(execFileSync('docker',['network','inspect',network.NetworkID],{encoding:'utf8'}))[0].Internal,true);
const database=JSON.parse(execFileSync('docker',['inspect',`${identity.project}-database-1`],{encoding:'utf8'}))[0];
assert.equal(database.Config.Labels['com.docker.compose.project'],identity.project);
assert.equal(database.Image,identity.postgres);
assert(database.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
const worker=JSON.parse(execFileSync('docker',['inspect',identity.project+'-worker-1'],{encoding:'utf8'}))[0];
assert.equal(worker.Image,identity.worker||identity.api);assert.equal(worker.Config.Labels['com.docker.compose.project'],identity.project);assert(worker.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
const base=`http://${network.IPAddress}:2283`;
const runID=`passkey1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 const bytes=Buffer.from(await response.arrayBuffer());const value=bytes.length?(response.headers.get("content-type")?.includes("json")?JSON.parse(bytes.toString()):bytes.toString()):null;
 records.push({label,method,path:path.replace(/([?&](?:key|sessionKey|apiKey)=)[^&]*/g,'$1<redacted>'),status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',bytes:bytes.length,response:redact(value)});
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


const actors={},fixtures=[],observations=[];let originalConfig;
const preservedConfig=sql("SELECT COALESCE((SELECT json_build_object('present',true,'value',value)FROM system_metadata WHERE key='system-config'),'{\"present\":false}'::json);");
/** state 独立读取本轮凭据的原行，仅返回核验所需值；原公钥/认证器数据不进入业务响应。 */
function credentialState(id){assert(fixtures.some(f=>f.id===id));return JSON.parse(sql(`SELECT row_to_json(x)FROM(SELECT id,"userId",name,"credentialId",encode("publicKey",'hex')AS "publicKey",counter,transports,"backedUp","deviceType","createdAt","updatedAt","usedAt"FROM passkey WHERE id=${uuid(id)})x;`));}
/** dto 检查原六项管理字段和已知 1970 数据；不因注册硬门禁而弱化已有凭据资料或所有权验证。 */
function dto(value,fixture){assert.deepEqual(Object.keys(value).sort(),['id','name','createdAt','updatedAt','usedAt'].sort());assert.equal(value.id,fixture.id);assert.equal(value.name,fixture.name);assert.equal(value.createdAt,fixture.createdAt);assert.equal(value.usedAt,fixture.usedAt);assert.match(value.updatedAt,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/);return value;}
/** configure 通过原管理接口请求 enabled=true，并明确验证原版无条件关闭规则及真实存储差异。 */
async function configure(label,patch={}){const config=structuredClone(originalConfig);config.passkey={enabled:true,domain:'https://passkey.example.invalid',additionalDomains:[],...patch};const response=(await request('config-'+label,'PUT','/api/admin/config',200,config,adminToken)).body;assert.equal(response.passkey.enabled,false);assert.equal(sql("SELECT value->'passkey'->>'enabled'FROM system_metadata WHERE key='system-config';"),config.passkey.enabled?'true':'');return response;}
/** fixtureCredential 仅为本轮 HTTP 新建账号添加原历史凭据行，模拟不可再注册但可管理的原数据。
 * 原密钥为明确的合成占位字节；本专项不执行或声称完成 WebAuthn 注册、签名验证或真实客户端验收。
 */
function fixtureCredential(label,actor,index){const id=randomUUID(),credentialID=Buffer.from(runID+'-'+label).toString('base64url'),createdAt=`1970-01-${String(index+1).padStart(2,'0')}T12:00:00.000Z`,usedAt=index%2?'1970-02-01T00:00:00.000Z':null,name=index===2?null:'Synthetic legacy '+label;const publicKey=Buffer.from('synthetic-legacy-public-key-'+index).toString('hex');sql(`INSERT INTO passkey(id,"userId",name,"credentialId","publicKey",counter,transports,"backedUp","deviceType","createdAt","updatedAt","usedAt")VALUES(${uuid(id)},${uuid(actor.id)},${name===null?'NULL':"'"+name+"'"},'${credentialID}',decode('${publicKey}','hex'),${index},ARRAY['internal'],${index%2?'true':'false'},'${index%2?'multiDevice':'singleDevice'}','${createdAt}','${createdAt}',${usedAt?"'"+usedAt+"'":'NULL'});`);const item={id,label,credentialID,createdAt,usedAt,name,publicKey,counter:index,ownerID:actor.id};fixtures.push(item);return item;}
/** unchangedMaterial 独立核对管理修改没有触碰原 credential、公钥、counter、传输/备份或使用时间。 */
function unchangedMaterial(item){const row=credentialState(item.id);assert.equal(row.credentialId,item.credentialID);assert.equal(row.publicKey,item.publicKey);assert.equal(row.counter,item.counter);assert.equal(row.userId,item.ownerID);assert.deepEqual(row.transports,['internal']);assert.equal(row.backedUp,!!(item.counter%2));assert.equal(row.deviceType,item.counter%2?'multiDevice':'singleDevice');return row;}
/** waitFor 等待原 worker 实际删除本轮账号，不直接 SQL 清理账号或伪造任务状态。 */
async function waitFor(predicate){const deadline=Date.now()+30000;while(!predicate()){assert(Date.now()<deadline,'Original worker cleanup timed out');await new Promise(resolve=>setTimeout(resolve,250));}}
try{
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;originalConfig=(await request('baseline-config','GET','/api/admin/config',200,undefined,adminToken)).body;
 for(const label of ['owner','other']){const credentials={email:runID+'-'+label+'@example.invalid',password:'SyntheticPasskey1970!',name:'Passkey 1970 '+label,avatarColor:'blue'};const user=(await request('create-'+label,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);actors[label]={...user,token:(await request('login-'+label,'POST','/api/auth/login',201,credentials)).body.accessToken};}
 assert.deepEqual((await request('empty-list','GET','/api/passkeys',200,undefined,actors.owner.token)).body,[]);await request('baseline-well-known','GET','/.well-known/webauthn',404);await configure('requested-enable');assert.equal((await request('public-disabled','GET','/api/public/config',200)).body.passkey.enabled,false);
 const scoped={};for(const scope of ['user.read','passkey.read','passkey.update','passkey.delete','all'])scoped[scope]=(await request('key-'+scope,'POST','/api/api-keys',201,{name:runID+' '+scope,permissions:[scope]},actors.owner.token)).body.secret;
 for(const method of ['start','finish']){const path='/api/passkeys/registration/'+method;const body=method==='start'?{}:{response:{}};await request('anonymous-registration-'+method,'POST',path,401,body);for(const scope of ['user.read','all']){const denied=(await request('key-session-only-'+method+'-'+scope,'POST',path,400,body,undefined,{'x-api-key':scoped[scope]})).body;assert.equal(denied.message,'This endpoint can only be used with a session token');}for(const origin of [undefined,'https://passkey.example.invalid','https://foreign.example.invalid','not a URL']){const denied=(await request('registration-disabled-'+method+'-'+(origin||'mobile'),'POST',path,400,body,actors.owner.token,origin?{Origin:origin}:{})).body;assert.equal(denied.message,'Passkeys are disabled');}}
 for(const mode of ['start','finish'])for(const origin of [undefined,'https://passkey.example.invalid','https://foreign.example.invalid','not a URL']){const body=mode==='start'?{}:{response:{id:'YQ',response:{userHandle:Buffer.from(actors.owner.id).toString('base64url')}}};const denied=(await request('authentication-disabled-'+mode+'-'+(origin||'mobile'),'POST','/api/passkeys/authentication/'+mode,400,body,undefined,origin?{Origin:origin}:{})).body;assert.equal(denied.message,'Passkeys are disabled');}
 for(const[label,body]of [['empty',{}],['array',[]],['response-null',{response:null}],['response-array',{response:[]}],['missing-id',{response:{response:{}}}],['id-number',{response:{id:4,response:{}}}],['id-format',{response:{id:'!',response:{}}}],['id-bad-length',{response:{id:'a',response:{}}}],['response-type',{response:{id:'YQ',response:4}}],['handle-type',{response:{id:'YQ',response:{userHandle:null}}}],['handle-format',{response:{id:'YQ',response:{userHandle:'!'}}}]])await request('authentication-dto-'+label,'POST','/api/passkeys/authentication/finish',400,body);
 for(const[label,body]of [['empty',{}],['unknown-response',{response:{untrusted:true}}],['null-response',{response:null}],['name-number',{name:4,response:{}}],['name-null',{name:null,response:{}}],['name-empty',{name:'',response:{}}]])await request('registration-dto-'+label,'POST','/api/passkeys/registration/finish',400,body,actors.owner.token);
 assert.equal(sql('SELECT count(*)FROM auth_challenge;'),'0');
 const one=fixtureCredential('one',actors.owner,0),two=fixtureCredential('two',actors.owner,1),three=fixtureCredential('three',actors.owner,2),foreign=fixtureCredential('foreign',actors.other,3);
 const listed=(await request('legacy-list','GET','/api/passkeys',200,undefined,actors.owner.token)).body;assert.deepEqual(listed.map(x=>x.id),[three.id,two.id,one.id]);for(const row of listed)dto(row,fixtures.find(f=>f.id===row.id));dto((await request('legacy-get','GET','/api/passkeys/'+one.id,200,undefined,actors.owner.token)).body,one);assert.deepEqual((await request('legacy-filter','GET','/api/passkeys?id='+two.id,200,undefined,actors.owner.token)).body.map(x=>x.id),[two.id]);assert.deepEqual((await request('legacy-filter-foreign','GET','/api/passkeys?id='+foreign.id,200,undefined,actors.owner.token)).body,[]);
 for(const token of [actors.other.token,adminToken])for(const[method,body]of [['GET',undefined],['PATCH',{name:'Denied'}],['DELETE',undefined]])await request((token===adminToken?'administrator':'other')+'-not-owner-'+method,method,'/api/passkeys/'+one.id,400,body,token);
 for(const[method,path,scope,body,status]of [['GET','/api/passkeys','passkey.read',undefined,200],['GET','/api/passkeys/'+one.id,'passkey.read',undefined,200],['PATCH','/api/passkeys/'+one.id,'passkey.update',{name:'Renamed Synthetic'},200]]){await request('anonymous-'+method+path,method,path,401,body);await request('wrong-scope-'+method+path,method,path,403,body,undefined,{'x-api-key':scoped['user.read']});const response=await request('exact-scope-'+method+path,method,path,status,body,undefined,{'x-api-key':scoped[scope]});if(method==='PATCH'){one.name='Renamed Synthetic';dto(response.body,one);assert.equal(unchangedMaterial(one).name,one.name);}}
 assert.equal((await request('rename-null','PATCH','/api/passkeys/'+one.id,200,{name:null},actors.owner.token)).body.name,null);one.name=null;unchangedMaterial(one);const before=JSON.stringify(credentialState(one.id));for(const body of [{},{name:''},{name:4},{name:false},{name:[]}])await request('rename-invalid-'+JSON.stringify(body),'PATCH','/api/passkeys/'+one.id,400,body,actors.owner.token);assert.equal(JSON.stringify(credentialState(one.id)),before);for(const id of ['invalid','00000000-0000-0000-0000-000000000000'])await request('get-invalid-'+id,'GET','/api/passkeys/'+id,400,undefined,actors.owner.token);await request('filter-invalid','GET','/api/passkeys?id=invalid',400,undefined,actors.owner.token);await request('filter-duplicate','GET','/api/passkeys?id='+one.id+'&id='+two.id,400,undefined,actors.owner.token);
 const missing=randomUUID();await request('missing-get','GET','/api/passkeys/'+missing,400,undefined,actors.owner.token);await request('missing-delete','DELETE','/api/passkeys/'+missing,400,undefined,actors.owner.token);
 const album=(await request('share-album','POST','/api/albums',201,{albumName:runID+' empty share'},actors.owner.token)).body;const link=(await request('share-link','POST','/api/shared-links',201,{type:'ALBUM',albumId:album.id},actors.owner.token)).body;const key=link.key.replaceAll('+','-').replaceAll('/','_').replace(/=+$/,'');await request('share-denied-list','GET','/api/passkeys?key='+key,403);await request('share-denied-registration','POST','/api/passkeys/registration/start?key='+key,403,{});
 await configure('different-domains',{domain:'https://other.example.invalid',additionalDomains:['https://alias.example.invalid']});await request('still-disabled-well-known','GET','/.well-known/webauthn',404);dto((await request('still-manage-after-config','GET','/api/passkeys/'+two.id,200,undefined,actors.owner.token)).body,two);
 await request('anonymous-delete','DELETE','/api/passkeys/'+three.id,401);await request('wrong-scope-delete','DELETE','/api/passkeys/'+three.id,403,undefined,undefined,{'x-api-key':scoped['user.read']});const sessionCount=sql(`SELECT count(*)FROM session WHERE "userId"=${uuid(actors.owner.id)};`);await request('exact-delete','DELETE','/api/passkeys/'+three.id,204,undefined,undefined,{'x-api-key':scoped['passkey.delete']});assert.equal(sql(`SELECT count(*)FROM passkey WHERE id=${uuid(three.id)};`),'0');assert.equal(sql(`SELECT count(*)FROM session WHERE "userId"=${uuid(actors.owner.id)};`),sessionCount);await request('session-survives-delete','GET','/api/users/me',200,undefined,actors.owner.token);await request('deleted-get','GET','/api/passkeys/'+three.id,400,undefined,actors.owner.token);await request('delete-repeat','DELETE','/api/passkeys/'+three.id,400,undefined,actors.owner.token);assert.deepEqual((await request('list-after-delete','GET','/api/passkeys',200,undefined,actors.owner.token)).body.map(x=>x.id),[two.id,one.id]);
 for(const item of [one,two,foreign])unchangedMaterial(item);assert.equal(sql('SELECT count(*)FROM auth_challenge;'),'0');observations.push({label:'original-hard-disable',requestedEnablePersisted:true,effectiveEnableAlwaysFalse:true,validAndInvalidOriginsDoNotBypassGate:true,registrationRequiresSessionBeforeGate:true,noChallengesCreated:true,noWebAuthnSuccessClaimed:true});observations.push({label:'legacy-credential-management',syntheticSQLRows:4,ownerAndScopesVerified:true,nullableNameAndDatesVerified:true,credentialMaterialUnchanged:true,deletePreservesSessions:true,privateCredentialFieldsAbsent:true});
}catch(error){failure={message:error.message};}
finally{
 try{for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor(()=>sql(`SELECT count(*)FROM "user"WHERE id=${uuid(user.id)};`)==='0');}const saved=JSON.parse(preservedConfig);if(saved.present)sql(`INSERT INTO system_metadata(key,value)VALUES('system-config',convert_from(decode('${Buffer.from(JSON.stringify(saved.value)).toString('hex')}','hex'),'UTF8')::jsonb)ON CONFLICT(key)DO UPDATE SET value=excluded.value;`);else sql("DELETE FROM system_metadata WHERE key='system-config';");if(users.length){const ids=users.map(u=>uuid(u.id)).join(',');assert.equal(sql(`SELECT count(*)FROM passkey WHERE "userId"IN(${ids});`),'0');assert.equal(sql(`SELECT count(*)FROM session WHERE "userId"IN(${ids});`),'0');assert.equal(sql(`SELECT count(*)FROM api_key WHERE "userId"IN(${ids});`),'0');}assert.equal(sql('SELECT count(*)FROM auth_challenge;'),'0');cleanup={remainingUsers:0,remainingCredentials:0,remainingChallenges:0,remainingSessions:0,remainingKeys:0,configBaselineRestored:true};}catch(error){failure??={message:error.message};cleanup={error:error.message};}
 writeFileSync(resolve(output,'observations.json'),JSON.stringify(observations,null,2));const summary={kind:'passkey_current_baseline_http_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Original hard-disabled registration/authentication plus real management of controlled legacy credential fixtures; no positive WebAuthn/physical-client verification claim'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
