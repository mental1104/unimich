/** 验证真实 FUTO 计划列表、安装身份默认值与权限；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync,unlinkSync} from 'node:fs';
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
let base=`http://${network.IPAddress}:2283`;
const runID=`futoschedules1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let cleanup;let adminToken;

/** redact 递归隐藏 value 中的会话和密钥字符串，保留正文结构供独立评审；布尔密码状态保留。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

/** 对 method/path 发起实际请求并严格核对 status；body 为协议 DTO，token 为本次内存会话。
 * 返回解析正文和响应头；只保存状态、标签与正文摘要，不把登录或密钥凭据写入证据。
 */
async function request(label,method,path,status,body,token,headers={}){
 const h={...headers};if(token)h.Authorization=`Bearer ${token}`;if(body!==undefined)h['content-type']='application/json';
 const response=await fetch(base+path,{method,headers:h,body:body===undefined?undefined:JSON.stringify(body),redirect:'manual',signal:AbortSignal.timeout(30000)});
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
const path='/api/futo-backups/schedule',ids={backend:randomUUID(),repository:randomUUID(),second:randomUUID(),firstSchedule:randomUUID(),secondSchedule:randomUUID()},aliases=Object.fromEntries(Object.entries(ids).map(([k,v])=>[v,'<'+k+'>'])),keys=[];
let originalIdentity,identityTouched=false;const observations=[];
/** valueSQL 仅将受控 JSON 值转成安全 SQL 表达式，避免引号插值；不写日志。 */
function valueSQL(value){return `convert_from(decode('${Buffer.from(JSON.stringify(value)).toString('hex')}','hex'),'UTF8')::jsonb`;}
/** waitFor 用实际数据库终态确认原 worker 删除本轮账号；超时保留失败。 */
async function waitFor(read,check,label){const end=Date.now()+30000;while(Date.now()<end){const value=read();if(check(value))return;await new Promise(r=>setTimeout(r,50));}throw Error(label+' timed out');}
/** defaults 使用独立 Node 的原模板/哈希规则验证完整三个预设，不依赖 Go 内部函数。 */
function defaults(value){const hash=createHash('sha256').update(`backup-schedule:${value.id}`).digest(),m=hash.readUInt32BE(0)%60;return {daily:`${m} 3 * * *`,weekly:`${m} 3 * * ${hash.readUInt32BE(4)%7}`,monthly:`${m} 3 ${hash.readUInt32BE(8)%28+1} * *`};}
/** install 修改本轮独占配置夹具，原值已保存在私有恢复文件；不修改密钥或 session secret。 */
function install(value){sql(`INSERT INTO futo_backups_config(key,value)VALUES('installation-id',${valueSQL(value)})ON CONFLICT(key)DO UPDATE SET value=excluded.value;`);identityTouched=true;}
/** listing 发起真实 GET 后独立核对默认值及 UTC 环境；期待错误时不做成功投影断言。 */
async function listing(label,value,expected=200,token=adminToken,headers={}){const result=(await request(label,'GET',path,expected,undefined,token,headers)).body;if(expected===200){assert.deepEqual(result.defaults,defaults(value));assert.equal(result.tz,'UTC');assert(Array.isArray(result.schedules));}return result;}
try{
 for(const table of ['futo_backups_backends','futo_backups_repositories','futo_backups_schedule','futo_backups_jobs','futo_backups_integrations_immich_config'])assert.equal(sql('SELECT count(*)FROM '+table+';'),'0');
 // 空计划表先控制堆布局，两端仍按原无 ORDER BY 查询，不在响应比较器中排序。
 sql('VACUUM FULL futo_backups_schedule;ANALYZE futo_backups_schedule;');
 assert.equal(container.Config.Env.find(v=>v.startsWith('TZ=')),'TZ=UTC');
 originalIdentity=JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='installation-id';"));writeFileSync(resolve(output,'private-identity-restore.json'),JSON.stringify(originalIdentity),{mode:0o600});
 const fixed={id:'public-schedule-fixture1970',preserved1970:{value:true}};install(fixed);
 adminToken=(await request('administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 assert.deepEqual((await listing('empty',fixed)).schedules,[]);assert.equal(sql("SELECT value FROM futo_backups_config WHERE key='installation-id';"),sql(`SELECT ${valueSQL(fixed)};`));
 await listing('anonymous',fixed,401,null);await listing('invalid-token',fixed,401,'invalid1970');
 const credentials={email:runID+'@example.invalid',password:'SyntheticSchedule1970!',name:'Schedules 1970'},user=(await request('create-user','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const member=(await request('login-user','POST','/api/auth/login',201,credentials)).body.accessToken;await listing('member-forbidden',fixed,403,member);
 const min=(await request('minimal-key','POST','/api/api-keys',201,{name:runID,permissions:['user.read']},adminToken)).body;keys.push(min.apiKey.id);await listing('minimum-key-forbidden',fixed,403,null,{'x-api-key':min.secret});const all=(await request('all-key','POST','/api/api-keys',201,{name:runID,permissions:['all']},adminToken)).body;keys.push(all.apiKey.id);assert.deepEqual((await listing('all-key-empty',fixed,200,null,{'x-api-key':all.secret})).schedules,[]);
 sql(`INSERT INTO futo_backups_backends(id,configuration)VALUES(${uuid(ids.backend)},'{"type":"local","path":"/data/no-media-schedule1970"}');INSERT INTO futo_backups_repositories(id,"remoteId","backendId",name)VALUES(${uuid(ids.repository)},${uuid(randomUUID())},${uuid(ids.backend)},'Repo1970'),(${uuid(ids.second)},${uuid(randomUUID())},${uuid(ids.backend)},'RepoSecond1970');INSERT INTO futo_backups_schedule(id,name,paused,cron,ordering,"lastRun","lastFinished")VALUES(${uuid(ids.firstSchedule)},'计划1970',true,'@weekly',ARRAY[${uuid(ids.second)},${uuid(ids.repository)}]::uuid[],'1970-01-02T03:04:05.123456Z','1970-01-02T03:04:06.987654Z'),(${uuid(ids.secondSchedule)},'Empty1970',true,'0 3 * * *','{}',NULL,NULL);INSERT INTO futo_backups_repository_schedule("scheduleId","repositoryId")VALUES(${uuid(ids.firstSchedule)},${uuid(ids.repository)}),(${uuid(ids.firstSchedule)},${uuid(ids.second)});`);
 const expected=[{id:ids.firstSchedule,name:'计划1970',paused:true,cron:'@weekly',lastRun:'1970-01-02T03:04:05.123Z',lastFinished:'1970-01-02T03:04:06.987Z',repositories:[ids.second,ids.repository]},{id:ids.secondSchedule,name:'Empty1970',paused:true,cron:'0 3 * * *',repositories:[]}];
 assert.deepEqual((await listing('ordered-with-dates',fixed)).schedules,expected);assert.deepEqual((await request('unknown-query-ignored','GET',path+'?ignored1970=1',200,undefined,adminToken)).body,{schedules:expected,defaults:defaults(fixed),tz:'UTC'});
 for(const [label,value]of Object.entries({emptyString:{id:''},absent:{},nullID:{id:null},numeric:{id:123456789.25},boolean:{id:false},array:{id:['a',null,2,['b',false]]},object:{id:{public1970:true}}})){install(value);assert.deepEqual((await listing('defaults-'+label,value)).schedules,expected);assert.equal(sql("SELECT value FROM futo_backups_config WHERE key='installation-id';"),sql(`SELECT ${valueSQL(value)};`));}
 install(null);const invalid=await listing('null-configuration',{},500);assert.equal(invalid.message,'Failed to get schedules');install(fixed);
 sql('ALTER TABLE futo_backups_schedule RENAME TO schedule_missing1970;');try{const failed=await listing('database-dependency-failure',fixed,500);assert.equal(failed.message,'Failed to get schedules')}finally{sql('ALTER TABLE schedule_missing1970 RENAME TO futo_backups_schedule;')}
 assert.deepEqual((await listing('dependency-recovered',fixed)).schedules,expected);
 // 只在本轮独占配置键上验证缺失身份被原样补齐，再独立计算默认值；随后精确恢复原身份。
 sql("DELETE FROM futo_backups_config WHERE key='installation-id';");const created=(await request('missing-identity-created','GET',path,200,undefined,adminToken)).body;const generated=JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='installation-id';"));assert.match(generated.id,/^[a-f0-9-]{36}$/);assert.deepEqual(created.defaults,defaults(generated));assert.deepEqual(created.schedules,expected);assert.equal(created.tz,'UTC');const stable=(await request('generated-identity-stable','GET',path,200,undefined,adminToken)).body;assert.deepEqual(stable,created);assert.equal(JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='installation-id';")).id,generated.id);
 observations.push({defaultsMatchIndependentNode:true,existingIdentityUnchanged:true,missingIdentityCreatedAndStable:true,orderedRepositories:true,privateJobDataAbsent:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{sql(`DELETE FROM futo_backups_schedule WHERE id IN(${uuid(ids.firstSchedule)},${uuid(ids.secondSchedule)});DELETE FROM futo_backups_repositories WHERE id IN(${uuid(ids.repository)},${uuid(ids.second)});DELETE FROM futo_backups_backends WHERE id=${uuid(ids.backend)};`);if(identityTouched){install(originalIdentity);assert.equal(sql("SELECT value FROM futo_backups_config WHERE key='installation-id';"),sql(`SELECT ${valueSQL(originalIdentity)};`));unlinkSync(resolve(output,'private-identity-restore.json'));}for(const id of keys)await request('cleanup-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor(()=>sql(`SELECT count(*)FROM "user"WHERE id=${uuid(user.id)};`),v=>v==='0','user deletion');}for(const table of ['futo_backups_backends','futo_backups_repositories','futo_backups_schedule','futo_backups_jobs'])assert.equal(sql('SELECT count(*)FROM '+table+';'),'0');cleanup={remainingFixtures:0,remainingUsers:0,remainingKeys:0,installationIdentityRestored:true};}catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 writeFileSync(resolve(output,'aliases.json'),JSON.stringify({ids:aliases,runID},null,2));writeFileSync(resolve(output,'observations.json'),JSON.stringify(observations,null,2));const summary={kind:'futo_schedules_read_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Read schedules and actual installation defaults; SQL schedule fixtures do not claim provisioning or execution'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
