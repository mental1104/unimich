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
const runID=`license1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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


// 签名夹具来自上游公开测试，只在 testing 模式被原公钥接受；不签发新许可。
const environment=container.Config.Env.find(v=>v.startsWith('IMMICH_ENV='))?.slice(11)||'production';assert(['production','testing'].includes(environment));
const fixtures={};
for(const[kind,path,name]of [['client','server/test/medium/specs/services/user.service.spec.ts','userLicense'],['server','e2e/src/specs/server/api/server.e2e-spec.ts','serverLicense']]){const source=readFileSync(resolve(repository,path),'utf8');const block=source.match(new RegExp(`const ${name} = \\{([\\s\\S]*?)\\n\\};`))?.[1];assert(block);const licenseKey=block.match(/licenseKey:\s*'([^']+)'/)?.[1],activationKey=block.match(/activationKey:\s*'([^']+)'/)?.[1];assert(licenseKey&&activationKey);fixtures[kind]={licenseKey,activationKey};}
const systemBefore=sql("SELECT COALESCE((SELECT json_build_object('present',true,'value',value) FROM system_metadata WHERE key='license'),'{\"present\":false}'::json);");
const observations=[];const adminKeys=[];let owner,other;
/** sqlJSON 将合成夹具 value 转为十六进制 SQL JSON 常量，不回显激活码。 */
function sqlJSON(value){return `convert_from(decode('${Buffer.from(JSON.stringify(value)).toString('hex')}','hex'),'UTF8')::jsonb`;}
/** persisted 独立核对本轮 owner 的真实许可，返回原 JSON，不写入证据正文。 */
function persisted(){return sql(`SELECT COALESCE((SELECT value FROM user_metadata WHERE "userId"=${uuid(owner.id)} AND key='license'),'null'::jsonb);`);}
/** activation 检查完整响应、原输入及 UTC 毫秒激活时间，额外字段不得持久化。 */
function activation(value,input){assert.deepEqual(Object.keys(value).sort(),['activatedAt','activationKey','licenseKey']);assert.equal(value.licenseKey,input.licenseKey);assert.equal(value.activationKey,input.activationKey);assert.match(value.activatedAt,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/);assert(Math.abs(Date.now()-Date.parse(value.activatedAt))<10000);return value;}
/** waitFor 等待原 worker 实际删除本轮测试账号，超时失败，不改写任务状态。 */
async function waitFor(predicate){const deadline=Date.now()+30000;while(!predicate()){assert(Date.now()<deadline,'Original worker cleanup timed out');await new Promise(resolve=>setTimeout(resolve,250));}}
try{
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 for(const label of ['owner','other']){const credentials={email:runID+'-'+label+'@example.invalid',password:'SyntheticLicense1970!',avatarColor:'blue',name:'License 1970 '+label};const user=(await request('create-'+label,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const token=(await request('login-'+label,'POST','/api/auth/login',201,credentials)).body.accessToken;if(label==='owner')owner={...user,token};else other={...user,token};}
 await request('clear-server-baseline','DELETE','/api/server/license',204,undefined,adminToken);
 for(const path of ['/api/users/me/license','/api/server/license'])for(const method of ['GET','PUT','DELETE'])await request('anonymous-'+method+path,method,path,401,method==='PUT'?fixtures.client:undefined);
 for(const method of ['GET','PUT','DELETE'])await request('ordinary-server-'+method,method,'/api/server/license',403,method==='PUT'?fixtures.server:undefined,owner.token);
 await request('missing-user','GET','/api/users/me/license',404,undefined,owner.token);await request('missing-server','GET','/api/server/license',404,undefined,adminToken);assert.equal((await request('about-unlicensed','GET','/api/server/about',200,undefined,owner.token)).body.licensed,false);
 for(const[label,input]of [['empty',{}],['null',null],['boolean',true],['number',123],['string','hello'],['long-string','abcdefghijklmnopqrstuv'],['array',[]],['types',{licenseKey:12,activationKey:false}],['bad-format',{licenseKey:'IMSV-bad',activationKey:''}],['lowercase',{...fixtures.server,licenseKey:fixtures.server.licenseKey.toLowerCase()}],['unknown-prefix',{...fixtures.server,licenseKey:fixtures.server.licenseKey.replace('IMSV','ABCD')}],['invalid-signature',{...fixtures.server,activationKey:'invalid'}],['empty-signature',{...fixtures.server,activationKey:''}],['wrong-key',{licenseKey:fixtures.server.licenseKey,activationKey:fixtures.client.activationKey}]])for(const[scope,token]of [['user',owner.token],['server',adminToken]])await request(scope+'-invalid-'+label,'PUT',scope==='user'?'/api/users/me/license':'/api/server/license',400,input,token);
 await request('server-client-license-denied','PUT','/api/server/license',400,fixtures.client,adminToken);assert.equal(persisted(),'null');
 const wrong=(await request('wrong-key','POST','/api/api-keys',201,{name:runID+' wrong',permissions:['user.read']},owner.token)).body;
 for(const[method,scope]of [['GET','read'],['PUT','update'],['DELETE','delete']]){
  await request('wrong-user-scope-'+method,method,'/api/users/me/license',403,method==='PUT'?fixtures.client:undefined,undefined,{'x-api-key':wrong.secret});
  const adminWrong=(await request('wrong-admin-'+method,'POST','/api/api-keys',201,{name:runID+' wrong '+method,permissions:['server.about']},adminToken)).body;adminKeys.push(adminWrong.id);await request('wrong-server-scope-'+method,method,'/api/server/license',403,method==='PUT'?fixtures.server:undefined,undefined,{'x-api-key':adminWrong.secret});
  const ordinary=(await request('ordinary-admin-key-'+method,'POST','/api/api-keys',201,{name:runID+' ordinary '+method,permissions:['serverLicense.'+scope]},owner.token)).body;await request('ordinary-admin-scope-'+method,method,'/api/server/license',403,method==='PUT'?fixtures.server:undefined,undefined,{'x-api-key':ordinary.secret});
 }
 if(environment==='production'){
  await request('production-rejects-staging-client','PUT','/api/users/me/license',400,fixtures.client,owner.token);await request('production-rejects-staging-server-user','PUT','/api/users/me/license',400,fixtures.server,owner.token);await request('production-rejects-staging-server','PUT','/api/server/license',400,fixtures.server,adminToken);
  observations.push({label:'production-signature-boundary',stagingSignaturesRejected:3,noUserLicensePersisted:persisted()==='null'});
 }else{
  const userKeys={};for(const scope of ['read','update','delete'])userKeys[scope]=(await request('user-'+scope+'-key','POST','/api/api-keys',201,{name:runID+' '+scope,permissions:['userLicense.'+scope]},owner.token)).body.secret;
  const saved=activation((await request('activate-client-key','PUT','/api/users/me/license',200,{...fixtures.client,ignored:true,activatedAt:'1970-01-01T00:00:00Z'},undefined,{'x-api-key':userKeys.update})).body,fixtures.client);assert.deepEqual(JSON.parse(persisted()),saved);
  assert.deepEqual((await request('read-user-key','GET','/api/users/me/license',200,undefined,undefined,{'x-api-key':userKeys.read})).body,saved);
  assert.deepEqual((await request('profile-includes-license','GET','/api/users/me',200,undefined,owner.token)).body.license,saved);
  assert.deepEqual((await request('admin-detail-includes-license','GET','/api/admin/users/'+owner.id,200,undefined,adminToken)).body.license,saved);
  assert.deepEqual((await request('admin-list-includes-license','GET','/api/admin/users',200,undefined,adminToken)).body.find(u=>u.id===owner.id).license,saved);
  assert.deepEqual((await request('profile-update-includes-license','PUT','/api/users/me',200,{name:'Licensed 1970'},owner.token)).body.license,saved);
  await request('other-cannot-read-owner','GET','/api/users/me/license',404,undefined,other.token);
  await request('delete-user-key','DELETE','/api/users/me/license',204,undefined,undefined,{'x-api-key':userKeys.delete});assert.equal(persisted(),'null');await request('delete-user-repeat','DELETE','/api/users/me/license',204,undefined,owner.token);
  activation((await request('activate-server-signature-for-user','PUT','/api/users/me/license',200,fixtures.server,owner.token)).body,fixtures.server);
  const serverKeys={};for(const scope of ['read','update','delete']){const key=(await request('server-'+scope+'-key','POST','/api/api-keys',201,{name:runID+' server '+scope,permissions:['serverLicense.'+scope]},adminToken)).body;adminKeys.push(key.id);serverKeys[scope]=key.secret;}
  const serverSaved=activation((await request('activate-server-key','PUT','/api/server/license',200,{...fixtures.server,ignored:true},undefined,{'x-api-key':serverKeys.update})).body,fixtures.server);assert.deepEqual((await request('read-server-key','GET','/api/server/license',200,undefined,undefined,{'x-api-key':serverKeys.read})).body,serverSaved);assert.deepEqual(JSON.parse(sql("SELECT value FROM system_metadata WHERE key='license';")),serverSaved);assert.equal((await request('about-licensed','GET','/api/server/about',200,undefined,owner.token)).body.licensed,true);
  const permissive={...fixtures.client,activationKey:' \n'+fixtures.client.activationKey.replaceAll('+','-').replaceAll('/','_').replace(/=+$/,'')+'!!'};activation((await request('permissive-base64','PUT','/api/users/me/license',200,permissive,owner.token)).body,permissive);
  await request('delete-server-key','DELETE','/api/server/license',204,undefined,undefined,{'x-api-key':serverKeys.delete});await request('delete-server-repeat','DELETE','/api/server/license',204,undefined,adminToken);await request('server-missing-after-delete','GET','/api/server/license',404,undefined,adminToken);assert.equal((await request('about-unlicensed-after-delete','GET','/api/server/about',200,undefined,owner.token)).body.licensed,false);assert.notEqual(persisted(),'null');
  observations.push({label:'testing-signature-lifecycle',clientAndServerSignaturesVerified:true,serverAndUserIndependent:true,exactScopeKeysVerified:true,embeddedLicenseVerified:true,actualMetadataVerified:true,permissiveBase64Verified:true});
 }
 const rawFixtures=[null,false,0,'',[],{},{licenseKey:'synthetic',activationKey:'fixture',activatedAt:'1970-01-02T08:30:01.123+08:00',extra:true},{activatedAt:'not-a-date'},{activatedAt:null}];
 // SQL 仅注入历史/损坏 metadata 边界，公开 HTTP 独立验证读值和真值语义。
 for(const [i,value]of rawFixtures.entries()){
  sql(`INSERT INTO system_metadata(key,value)VALUES('license',${sqlJSON(value)})ON CONFLICT(key)DO UPDATE SET value=excluded.value;`);const got=await request('raw-server-'+i,'GET','/api/server/license',value?200:404,undefined,adminToken);if(value)assert.deepEqual(got.body,value);assert.equal((await request('raw-about-'+i,'GET','/api/server/about',200,undefined,owner.token)).body.licensed,!!value);
  sql(`INSERT INTO user_metadata("userId",key,value)VALUES(${uuid(owner.id)},'license',${sqlJSON(value)})ON CONFLICT("userId",key)DO UPDATE SET value=excluded.value;`);const user=await request('raw-user-'+i,'GET','/api/users/me/license',value===null?500:200,undefined,owner.token);
  const expected=value===null?null:{...(value??{}),activatedAt:value&&Object.hasOwn(value,'activatedAt')?(Number.isNaN(new Date(value.activatedAt).getTime())?null:new Date(value.activatedAt).toISOString()):null};if(value!==null)assert.deepEqual(user.body,expected);assert.deepEqual((await request('raw-profile-'+i,'GET','/api/users/me',200,undefined,owner.token)).body.license,value?expected:null);
 }
 observations.push({label:'raw-license-metadata',serverTruthyFixtures:9,userDateAndProfileFixtures:9});await request('clear-user-final','DELETE','/api/users/me/license',204,undefined,owner.token);assert.equal((await request('profile-unlicensed-final','GET','/api/users/me',200,undefined,owner.token)).body.license,null);
}catch(error){failure={message:error.message};}
finally{
 try{const before=JSON.parse(systemBefore);if(before.present)sql(`INSERT INTO system_metadata(key,value)VALUES('license',${sqlJSON(before.value)})ON CONFLICT(key)DO UPDATE SET value=excluded.value;`);else sql("DELETE FROM system_metadata WHERE key='license';");for(const id of adminKeys)await request('cleanup-admin-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor(()=>sql(`SELECT count(*) FROM "user" WHERE id=${uuid(user.id)};`)==='0');}if(users.length){const ids=users.map(u=>uuid(u.id)).join(',');assert.equal(sql(`SELECT count(*) FROM user_metadata WHERE "userId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM api_key WHERE "userId" IN (${ids});`),'0');}assert.deepEqual(JSON.parse(sql("SELECT COALESCE((SELECT json_build_object('present',true,'value',value) FROM system_metadata WHERE key='license'),'{\"present\":false}'::json);")),JSON.parse(systemBefore));cleanup={remainingUsers:0,remainingMetadata:0,remainingKeys:0,serverBaselineRestored:true};}catch(error){failure??={message:error.message};cleanup={error:error.message};}
 writeFileSync(resolve(output,'observations.json'),JSON.stringify(observations,null,2));const summary={kind:'license_http_subset',apiImage:identity.api,environment,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
