/** 验证真实 FUTO 集成读取、警告与数据库备份设置；只接受归属明确的隔离栈并恢复配置。 */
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
let base=`http://${network.IPAddress}:2283`;
const runID=`futointegration1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
const root='/api/futo-backups/integrations',dump=root+'/immich/database-dump',warning=dump+'/ignore-warning';
const keys=[],libraryIDs=[],aliases={},observations=[];let savedConfig,adminID;const fixture={backend:randomUUID(),repository:randomUUID(),schedule:randomUUID()};
for(const[name,id]of Object.entries(fixture))aliases[id]='<'+name+'>';
const warningCount=sql("SELECT count(*)FROM futo_backups_config WHERE key='ignored-immich-database-dump-warning';");
/** until 等待原异步库刷新/worker 删除或 API 重启；超时必须失败，成功值返回调用者。 */
async function until(read,check,label,timeout=15000){const end=Date.now()+timeout;while(Date.now()<end){let v;try{v=await read();if(check(v))return v;}catch{}await new Promise(r=>setTimeout(r,100));}throw Error(label+' timed out');}
/** config 从公开接口读取完整管理配置，只有合成测试环境可以用于恢复。 */
async function config(){return(await request('read-admin-config','GET','/api/system-config',200,undefined,adminToken)).body;}
/** stateView 等待原模块库快照同步，再记录一次可对照的实际 HTTP 正文。 */
async function stateView(label,expected){await until(async()=>{const r=await fetch(base+root,{headers:{Authorization:'Bearer '+adminToken}});return r.json()},v=>JSON.stringify(v.immichState?.libraries)===JSON.stringify(expected),'library snapshot');return(await request(label,'GET',root,200,undefined,adminToken)).body;}
/** backupPart 仅提取数据库备份配置，避免把其余完整配置写入额外观察文件。 */
function backupPart(c){return c.backup.database;}
try{
 assert.equal(warningCount,'0');assert.equal(sql('SELECT count(*)FROM futo_backups_integrations_immich_config;'),'0');assert.equal(sql('SELECT count(*)FROM futo_backups_backends;'),'0');
 adminToken=(await request('administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 adminID=(await request('current-admin','GET','/api/users/me',200,undefined,adminToken)).body.id;savedConfig=await config();
 const empty=(await request('empty-integration','GET',root,200,undefined,adminToken)).body;assert.deepEqual(empty,{immichState:{dataPath:'/data',dataFolders:['encoded-video','library','upload','profile','thumbs','backups'],libraries:[]}});
 const credentials={email:runID+'@example.invalid',password:'SyntheticIntegration1970!',name:'Integration isolation 1970'};const user=(await request('create-user','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const member=(await request('login-user','POST','/api/auth/login',201,credentials)).body.accessToken;
 const min=(await request('minimal-key','POST','/api/api-keys',201,{name:runID,permissions:['user.read']},adminToken)).body;keys.push(min.apiKey.id);const all=(await request('all-key','POST','/api/api-keys',201,{name:runID,permissions:['all']},adminToken)).body;keys.push(all.apiKey.id);const memberKey=(await request('member-key','POST','/api/api-keys',201,{name:runID,permissions:['all']},member)).body;
 for(const[method,path]of[['GET',root],['POST',dump],['POST',warning]]){for(const[label,token,headers,status]of[['anonymous',undefined,{},401],['member',member,{},403],['member-key',undefined,{'x-api-key':memberKey.secret},403],['minimal',undefined,{'x-api-key':min.secret},403]])await request(label+'-'+path,method,path,status,method==='POST'?{}:undefined,token,headers);}
 await request('all-key-read','GET',root,200,undefined,undefined,{'x-api-key':all.secret});
 // 临时移走本隔离库的空集成表，验证实际依赖失败的错误封套，finally 必须恢复原表名。
 sql('ALTER TABLE futo_backups_integrations_immich_config RENAME TO integration_unavailable_1970;');
 try{await request('integration-storage-failure','GET',root,500,undefined,adminToken);}finally{sql('ALTER TABLE integration_unavailable_1970 RENAME TO futo_backups_integrations_immich_config;');}
 // 外部库通过公开 API 创建、编辑、删除；此处不扫描、不接触真实文件。
 const lib=(await request('create-library','POST','/api/libraries',201,{ownerId:adminID,name:runID,importPaths:['/data/'+runID],exclusionPatterns:['**/synthetic1970/**']},adminToken)).body;libraryIDs.push(lib.id);aliases[lib.id]='<library>';
 const view={id:lib.id,name:runID,importPaths:['/data/'+runID],exclusionPatterns:['**/synthetic1970/**']};await stateView('library-created',[view]);
 await request('update-library','PUT','/api/libraries/'+lib.id,200,{name:'Updated '+runID,importPaths:[],exclusionPatterns:[]},adminToken);view.name='Updated '+runID;view.importPaths=[];view.exclusionPatterns=[];await stateView('library-updated',[view]);
 await request('delete-library','DELETE','/api/libraries/'+lib.id,204,undefined,adminToken);await stateView('library-deleted',[]);
 // 原始行夹具只证明已有配置的读取，绝不冒充公开仓库创建/Restic 成功。
 sql(`INSERT INTO futo_backups_backends(id,configuration)VALUES(${uuid(fixture.backend)},'{"type":"local","path":"/nonexistent/synthetic1970"}');INSERT INTO futo_backups_repositories(id,"remoteId","backendId",name)VALUES(${uuid(fixture.repository)},'synthetic1970',${uuid(fixture.backend)},'Synthetic 1970');INSERT INTO futo_backups_schedule(id,name,paused,cron)VALUES(${uuid(fixture.schedule)},'Synthetic 1970',true,'0 0 * * *');INSERT INTO futo_backups_integrations_immich_config("repositoryId","scheduleId",configuration)VALUES(${uuid(fixture.repository)},${uuid(fixture.schedule)},'{"dataFolders":["upload"],"backupConfiguration":true,"libraries":["all"],"historical1970":null}');`);
 const stored=(await request('stored-integration','GET',root,200,undefined,adminToken)).body;assert.deepEqual(stored.immichIntegration,{id:fixture.repository,scheduleId:fixture.schedule,configuration:{dataFolders:['upload'],backupConfiguration:true,libraries:['all'],historical1970:null}});
 sql(`DELETE FROM futo_backups_integrations_immich_config WHERE "repositoryId"=${uuid(fixture.repository)};DELETE FROM futo_backups_repositories WHERE id=${uuid(fixture.repository)};DELETE FROM futo_backups_schedule WHERE id=${uuid(fixture.schedule)};DELETE FROM futo_backups_backends WHERE id=${uuid(fixture.backend)};`);
 await request('warning-no-body','POST',warning,201,undefined,adminToken);assert.deepEqual(JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='ignored-immich-database-dump-warning';")),{isIgnored:true});await request('warning-unknown-body','POST',warning,201,{ignored:false,unknown:'synthetic1970'},adminToken);
 const original=backupPart(savedConfig);let expected={...original};
 for(const[label,body]of[['empty',{}],['unknown',{unknown:true}],['keep-only',{keepLastAmount:2}],['enabled-only',{enabled:false}],['both',{enabled:true,keepLastAmount:3}],['all-key',{enabled:false,keepLastAmount:1}]]){await request('dump-'+label,'POST',dump,201,body,label==='all-key'?undefined:adminToken,label==='all-key'?{'x-api-key':all.secret}:{});for(const k of ['enabled','keepLastAmount'])if(k in body)expected[k]=body[k];const current=await config();assert.deepEqual(backupPart(current),expected);const copy=structuredClone(current);copy.backup.database={...original};assert.deepEqual(copy,savedConfig);}
 for(const[label,body]of[['null',null],['array',[]],['enabled-null',{enabled:null}],['enabled-string',{enabled:'false'}],['keep-null',{keepLastAmount:null}],['keep-string',{keepLastAmount:'2'}],['keep-fraction',{keepLastAmount:1.5}],['keep-zero',{keepLastAmount:0}],['keep-negative',{keepLastAmount:-1}],['keep-unsafe',{keepLastAmount:9007199254740992}],['both-invalid',{enabled:1,keepLastAmount:0}]]){await request('invalid-'+label,'POST',dump,400,body,adminToken);assert.deepEqual(backupPart(await config()),expected);}
 // 重启前已移除不完整配置夹具，避免触发原同步仓库路径逻辑。
 execFileSync('docker',['restart',identity.project+'-api-1'],{stdio:'pipe'});await until(async()=>fetch(base+'/api/server/ping').then(r=>r.status),v=>v===200,'restart',60000);assert.deepEqual(backupPart(await config()),expected);assert.deepEqual(JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='ignored-immich-database-dump-warning';")),{isIgnored:true});await request('restart-config','GET',root,200,undefined,adminToken);
 observations.push({originalFolderOrder:true,libraryCreateUpdateDeleteVisible:true,storedConfigurationPreserved:true,warningIdempotent:true,partialDumpMergePreservesCronAndOtherConfiguration:true,invalidInputsDoNotWrite:true,configurationAndWarningSurviveRestart:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{if(savedConfig)await request('restore-system-config','PUT','/api/system-config',200,savedConfig,adminToken);sql(`DELETE FROM futo_backups_integrations_immich_config WHERE "repositoryId"=${uuid(fixture.repository)};DELETE FROM futo_backups_repositories WHERE id=${uuid(fixture.repository)};DELETE FROM futo_backups_schedule WHERE id=${uuid(fixture.schedule)};DELETE FROM futo_backups_backends WHERE id=${uuid(fixture.backend)};`);if(warningCount==='0')sql("DELETE FROM futo_backups_config WHERE key='ignored-immich-database-dump-warning';");for(const id of keys)await request('cleanup-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await until(()=>sql(`SELECT count(*)FROM "user" WHERE id=${uuid(user.id)};`),n=>n==='0','worker deletion',30000);}for(const id of libraryIDs)await until(()=>sql(`SELECT count(*)FROM library WHERE id=${uuid(id)};`),n=>n==='0','library deletion',30000);assert.equal(sql('SELECT count(*)FROM futo_backups_backends;'),'0');assert.equal(sql('SELECT count(*)FROM futo_backups_integrations_immich_config;'),'0');assert.equal(sql("SELECT count(*)FROM futo_backups_config WHERE key='ignored-immich-database-dump-warning';"),warningCount);if(savedConfig)assert.deepEqual(await config(),savedConfig);cleanup={systemConfigurationRestored:true,warningBaselineRestored:true,remainingFixtures:0,remainingUsers:0,remainingLibraries:0,remainingAdminKeys:0};}catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 writeFileSync(resolve(output,'aliases.json'),JSON.stringify({ids:aliases,runID},null,2));writeFileSync(resolve(output,'observations.json'),JSON.stringify(observations,null,2));const summary={kind:'futo_integration_configuration_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Actual HTTP integration read, ignore warning and database dump configuration; repository configuration/status/rollback are not claimed'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
