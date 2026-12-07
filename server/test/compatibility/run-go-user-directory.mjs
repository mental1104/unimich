/** 通过独立 HTTP 客户端验证用户目录、系统元数据和可见性开关；只接受归属明确的隔离栈。 */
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
const runID=`directory1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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


const keys=['admin-onboarding','reverse-geocoding-state','version-check-state'];
const originals=new Map();let originalConfig;const adminKeys=[];
/** metadataFixture 仅为固定 key 设置合成 value/null/缺失夹具；业务写入仍通过 HTTP 验证。 */
function metadataFixture(key,value){assert(keys.includes(key));if(value===undefined){sql(`DELETE FROM system_metadata WHERE key='${key}';`);return;}const hex=Buffer.from(JSON.stringify(value)).toString('hex');sql(`INSERT INTO system_metadata(key,value) VALUES('${key}',convert_from(decode('${hex}','hex'),'UTF8')::jsonb) ON CONFLICT(key) DO UPDATE SET value=excluded.value;`);}
/** publicRow 独立断言公开 DTO 六字段及姓名，拒绝暴露 password、isAdmin、quota 等内部字段。 */
function publicRow(row,user){assert.deepEqual(Object.keys(row).sort(),['id','email','name','profileImagePath','avatarColor','profileChangedAt'].sort());for(const key of ['id','email','name','profileImagePath','avatarColor','profileChangedAt'])assert.equal(row[key],user[key],key);assert.equal(row.profileImagePath,'');assert.equal(typeof row.avatarColor,'string');assert(Number.isFinite(Date.parse(row.profileChangedAt)));}
/** visible 根据 expectedIDs 核对 label 对应的实际用户列表；不排序响应，从数据库创建时间独立核对顺序。 */
async function visible(label,token,expectedIDs,headers={}){const rows=(await request(label,'GET','/api/users',200,undefined,token,headers)).body;assert.deepEqual(rows.map(x=>x.id),expectedIDs);for(const row of rows){const fixture=users.find(x=>x.id===row.id);if(fixture)publicRow(row,fixture);}return rows;}
/** configPublic 经公开管理协议切换 server.publicUsers，所有其他字段沿用本轮开始的有效配置。 */
async function configPublic(value){const config={...originalConfig,server:{...originalConfig.server,publicUsers:value}};await request('public-users-'+value,'PUT','/api/admin/config',200,config,adminToken);}
try{
 const admin=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));
 adminToken=(await request('admin-login','POST','/api/auth/login',201,{email:admin.email,password:admin.password})).body.accessToken;
 originalConfig=(await request('original-config','GET','/api/admin/config',200,undefined,adminToken)).body;
 for(const key of keys){const raw=sql(`BEGIN READ ONLY; SELECT value::text FROM system_metadata WHERE key='${key}'; COMMIT;`);originals.set(key,raw?JSON.parse(raw):undefined);}
 const tokens=[];
 for(const label of ['one','two']){const user=(await request('create-'+label,'POST','/api/admin/users',201,{email:runID+'-'+label+'@example.invalid',password:'SyntheticDirectory1970!',name:'Directory 1970 '+label,avatarColor:'blue'},adminToken)).body;users.push(user);tokens.push((await request('login-'+label,'POST','/api/auth/login',201,{email:user.email,password:'SyntheticDirectory1970!'})).body.accessToken);}
 const ordered=JSON.parse(sql(`BEGIN READ ONLY; SELECT json_agg(id ORDER BY "createdAt" DESC) FROM "user" WHERE "deletedAt" IS NULL; COMMIT;`));
 await configPublic(false);await visible('private-user-one',tokens[0],[users[0].id]);await visible('private-user-two',tokens[1],[users[1].id]);await visible('private-admin',adminToken,ordered);
 const byID=(await request('private-known-id','GET','/api/users/'+users[1].id,200,undefined,tokens[0])).body;publicRow(byID,users[1]);
 const adminView=(await request('private-admin-id','GET','/api/users/'+users[1].id,200,undefined,adminToken)).body;assert.deepEqual(adminView,byID);
 await request('anonymous-list','GET','/api/users',401);await request('anonymous-id','GET','/api/users/'+users[0].id,401);
 await request('missing-id','GET','/api/users/'+randomUUID(),400,undefined,tokens[0]);await request('invalid-id','GET','/api/users/not-a-uuid',400,undefined,tokens[0]);
 await request('missing-upper-id','GET','/api/users/'+randomUUID().toUpperCase(),400,undefined,tokens[0]);
 const readKey=(await request('directory-key','POST','/api/api-keys',201,{name:runID+' user read',permissions:['user.read']},tokens[0])).body;
 await visible('private-key',undefined,[users[0].id],{'x-api-key':readKey.secret});await request('key-known-id','GET','/api/users/'+users[1].id,200,undefined,undefined,{'x-api-key':readKey.secret});
 const limited=(await request('limited-key','POST','/api/api-keys',201,{name:runID+' limited',permissions:['server.about']},tokens[0])).body;await request('limited-key-list','GET','/api/users',403,undefined,undefined,{'x-api-key':limited.secret});await request('limited-key-id','GET','/api/users/'+users[1].id,403,undefined,undefined,{'x-api-key':limited.secret});
 await configPublic(true);await visible('public-user-one',tokens[0],ordered);await visible('public-user-two',tokens[1],ordered);await visible('public-admin',adminToken,ordered);await visible('public-key',undefined,ordered,{'x-api-key':readKey.secret});
 await configPublic(false);await visible('private-again-without-restart',tokens[0],[users[0].id]);
 const routes=['admin-onboarding','reverse-geocoding-state','version-check-state'];
 for(const path of routes){await request('metadata-anonymous-'+path,'GET','/api/system-metadata/'+path,401);await request('metadata-regular-'+path,'GET','/api/system-metadata/'+path,403,undefined,tokens[0]);}
 await request('write-anonymous','POST','/api/system-metadata/admin-onboarding',401,{isOnboarded:true});await request('write-regular','POST','/api/system-metadata/admin-onboarding',403,{isOnboarded:true},tokens[0]);
 const metadataRead=(await request('metadata-read-key','POST','/api/api-keys',201,{name:runID+' metadata read',permissions:['systemMetadata.read']},adminToken)).body;adminKeys.push(metadataRead.id);
 const metadataWrite=(await request('metadata-write-key','POST','/api/api-keys',201,{name:runID+' metadata write',permissions:['systemMetadata.update']},adminToken)).body;adminKeys.push(metadataWrite.id);
 const nonAdmin=(await request('nonadmin-metadata-key','POST','/api/api-keys',201,{name:runID+' nonadmin',permissions:['systemMetadata.read','systemMetadata.update']},tokens[0])).body;
 await request('nonadmin-key-read','GET','/api/system-metadata/admin-onboarding',403,undefined,undefined,{'x-api-key':nonAdmin.secret});await request('nonadmin-key-write','POST','/api/system-metadata/admin-onboarding',403,{isOnboarded:true},undefined,{'x-api-key':nonAdmin.secret});
 for(const key of keys)metadataFixture(key,undefined);
 assert.deepEqual((await request('onboarding-missing','GET','/api/system-metadata/admin-onboarding',200,undefined,adminToken)).body,{isOnboarded:false});
 assert.deepEqual((await request('geocoding-missing','GET','/api/system-metadata/reverse-geocoding-state',200,undefined,adminToken)).body,{lastUpdate:null,lastImportFileName:null});
 assert.deepEqual((await request('version-missing','GET','/api/system-metadata/version-check-state',200,undefined,adminToken)).body,{checkedAt:null,releaseVersion:null});
 for(const key of keys)metadataFixture(key,null);
 assert.deepEqual((await request('onboarding-null','GET','/api/system-metadata/admin-onboarding',200,undefined,adminToken)).body,{isOnboarded:false});
 assert.deepEqual((await request('geocoding-null','GET','/api/system-metadata/reverse-geocoding-state',200,undefined,adminToken)).body,{lastUpdate:null,lastImportFileName:null});
 assert.deepEqual((await request('version-null','GET','/api/system-metadata/version-check-state',200,undefined,adminToken)).body,{checkedAt:null,releaseVersion:null});
 const geo={lastUpdate:'1970-01-02T12:00:00.123Z',lastImportFileName:'directory-1970.txt',fixture:'preserved-extra'};const version={checkedAt:'1970-01-02T12:00:00.000Z',releaseVersion:'v3.4.2',fixture:'preserved-extra'};
 metadataFixture(keys[1],geo);metadataFixture(keys[2],version);metadataFixture(keys[0],{isOnboarded:false,fixture:'replaced-on-write'});
 assert.deepEqual((await request('geocoding-existing','GET','/api/system-metadata/reverse-geocoding-state',200,undefined,adminToken)).body,geo);
 assert.deepEqual((await request('version-existing','GET','/api/system-metadata/version-check-state',200,undefined,adminToken)).body,version);
 assert.deepEqual((await request('onboarding-existing','GET','/api/system-metadata/admin-onboarding',200,undefined,adminToken)).body,{isOnboarded:false,fixture:'replaced-on-write'});
 await request('read-key-geocoding','GET','/api/system-metadata/reverse-geocoding-state',200,undefined,undefined,{'x-api-key':metadataRead.secret});await request('read-key-write-denied','POST','/api/system-metadata/admin-onboarding',403,{isOnboarded:true},undefined,{'x-api-key':metadataRead.secret});await request('write-key-read-denied','GET','/api/system-metadata/admin-onboarding',403,undefined,undefined,{'x-api-key':metadataWrite.secret});
 for(const body of [{},{isOnboarded:null},{isOnboarded:'true'},{isOnboarded:1},{isOnboarded:[]},{isOnboarded:{}},{IsOnboarded:true}])await request('invalid-onboarding-'+JSON.stringify(body),'POST','/api/system-metadata/admin-onboarding',400,body,adminToken);
 await request('onboarding-true','POST','/api/system-metadata/admin-onboarding',204,{isOnboarded:true,ignored:'unknown'},adminToken);assert.deepEqual((await request('onboarding-read-true','GET','/api/system-metadata/admin-onboarding',200,undefined,adminToken)).body,{isOnboarded:true});assert.equal(JSON.parse(sql("SELECT value::text FROM system_metadata WHERE key='admin-onboarding';")).isOnboarded,true);
 await request('onboarding-false-key','POST','/api/system-metadata/admin-onboarding',204,{isOnboarded:false},undefined,{'x-api-key':metadataWrite.secret});assert.deepEqual((await request('onboarding-read-false-key','GET','/api/system-metadata/admin-onboarding',200,undefined,undefined,{'x-api-key':metadataRead.secret})).body,{isOnboarded:false});
 assert.deepEqual(JSON.parse(sql("SELECT value::text FROM system_metadata WHERE key='reverse-geocoding-state';")),geo);assert.deepEqual(JSON.parse(sql("SELECT value::text FROM system_metadata WHERE key='version-check-state';")),version);
}catch(error){failure={message:error.message};}
finally{
 try{if(originalConfig)await request('restore-config','PUT','/api/admin/config',200,originalConfig,adminToken);for(const [key,value]of originals)metadataFixture(key,value);for(const id of adminKeys)await request('cleanup-admin-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);
  for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);const deadline=Date.now()+30000;while(sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id=${uuid(user.id)}; COMMIT;`)!=='0'){assert(Date.now()<deadline,'Original worker cleanup timed out');await new Promise(resolve=>setTimeout(resolve,250));}}
  if(originalConfig)assert.deepEqual((await request('verify-restored-config','GET','/api/admin/config',200,undefined,adminToken)).body,originalConfig);
  for(const [key,value]of originals){const raw=sql(`SELECT value::text FROM system_metadata WHERE key='${key}';`);assert.deepEqual(raw?JSON.parse(raw):undefined,value);}
  if(users.length){const ids=users.map(u=>uuid(u.id)).join(',');assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM api_key WHERE "userId" IN (${ids});`),'0');}for(const id of adminKeys)assert.equal(sql(`SELECT count(*) FROM api_key WHERE id=${uuid(id)};`),'0');
  cleanup={remainingUsers:0,remainingAssets:0,remainingScenarioKeys:0,adminKeysRemoved:adminKeys.length,configRestored:true,metadataRestored:true};
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'user_directory_system_metadata_http_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,scope:'Six normal contracts: user directory visibility/known ID and admin metadata reads/writes; exact isolated metadata fixtures, no production or media writes',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
