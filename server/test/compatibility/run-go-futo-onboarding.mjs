/** 验证真实 FUTO 恢复密钥与引导操作，秘密仅在内存和私有恢复文件中保存；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync,spawn} from 'node:child_process';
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
const runID=`futoonboarding1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];const statusFixture=randomUUID(),statusBackend=randomUUID(),statusRepository=randomUUID(),statusSchedule=randomUUID();let statusRowsOwned=false;let failure;let cleanup;let adminToken;let unknownOutcome=false;

/** redact 递归隐藏 value 中的会话和密钥字符串，保留正文结构供独立评审；布尔密码状态保留。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

/** 对 method/path 发起实际请求并严格核对 status；body 为协议 DTO，token 为本次内存会话。
 * 返回解析正文和响应头；只保存状态、标签与正文摘要，不把登录或密钥凭据写入证据。
 */
async function request(label,method,path,status,body,token,headers={}){
 const h={...headers};if(token)h.Authorization=`Bearer ${token}`;if(body!==undefined)h['content-type']='application/json';
 let response;try{response=await fetch(base+path,{method,headers:h,body:body===undefined?undefined:JSON.stringify(body),redirect:'manual',signal:AbortSignal.timeout(30000)});}catch(error){unknownOutcome=true;throw error;}
 let bytes;try{bytes=Buffer.from(await response.arrayBuffer());}catch(error){unknownOutcome=true;throw error;}const value=bytes.length?(response.headers.get("content-type")?.includes("json")?JSON.parse(bytes.toString()):bytes.toString()):null;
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
import {createServer} from'node:http';
const prefix='/api/futo-backups/onboarding',configKeys=['encryption-key','onboarded-key','skipped-onboarding-extra-config','telemetry','restore-awaiting-continue'],keySQL=configKeys.map(k=>`'${k}'`).join(','),keys=[],observations=[],calls=[];let savedRows,touched=false,cloudOwned=false,providerStatus=200;
const cloudID='d0368cdd-39ae-40e1-91d6-d81815c65c7e',cookie=randomBytes(20).toString('hex'),gateway=JSON.parse(execFileSync('docker',['network','inspect',network.NetworkID]))[0].IPAM.Config[0].Gateway;
/** provider 只接收本轮假云的实际遥测请求，保存认证是否正确，不保存凭据或恢复密钥。 */
async function provider(req,res){let bytes=[];for await(const chunk of req)bytes.push(chunk);const raw=Buffer.concat(bytes).toString();calls.push({method:req.method,path:req.url,cookieValid:req.headers.cookie==='yucca-access-token='+cookie,accept:req.headers.accept,status:providerStatus,body:JSON.parse(raw)});res.writeHead(providerStatus,{'content-type':'application/json'});res.end(providerStatus===200?'{}':'{"message":"Synthetic unavailable"}');}
const server=createServer(provider);await new Promise((yes,no)=>{server.once('error',no);server.listen(0,gateway,yes)});const providerRoot='http://'+gateway+':'+server.address().port;
/** valueSQL 通过受控十六进制构造 JSON 参数，不把私有值插进 shell 命令或输出。 */
function valueSQL(value){return `convert_from(decode('${Buffer.from(JSON.stringify(value)).toString('hex')}','hex'),'UTF8')::jsonb`;}
/** putConfig 只修改已保存恢复资料的本轮配置键。 */
function putConfig(key,value){assert(configKeys.includes(key));sql(`INSERT INTO futo_backups_config(key,value)VALUES('${key}',${valueSQL(value)})ON CONFLICT(key)DO UPDATE SET value=excluded.value;`);}
/** readConfig 只在内存返回本轮配置，调用者不得直接写入公开测试证据。 */
function readConfig(key){assert(configKeys.includes(key));const raw=sql(`SELECT value FROM futo_backups_config WHERE key='${key}';`);return raw?JSON.parse(raw):undefined;}
/** waitFor 按实际协议/数据库终态等待，不用受理响应推断异步遥测或用户删除完成。 */
async function waitFor(read,check,label){const end=Date.now()+30000;while(Date.now()<end){const value=await read();if(check(value))return;await new Promise(r=>setTimeout(r,50));}throw Error(label+' timed out');}
/** action 经公开引导接口发起操作，空响应必须保留空正文；敏感 GET 正文由外层只保存相等性断言。 */
async function action(label,method,suffix,status,body,token=adminToken,headers={}){const r=await request(label,method,prefix+suffix,status,body,token,headers);if(status>=200&&status<300&&method!=='GET'&&suffix!=='/restore/continue')assert.equal(r.body,null);return r.body;}
try{
 assert.equal(sql(`SELECT count(*)FROM futo_backups_backends WHERE id=${uuid(cloudID)};`),'0');assert.equal(sql('SELECT count(*)FROM futo_backups_repositories;'),'0');assert.equal(sql('SELECT count(*)FROM futo_backups_jobs;'),'0');
 savedRows=JSON.parse(sql(`SELECT coalesce(json_agg(t ORDER BY key),'[]')FROM(SELECT key,value FROM futo_backups_config WHERE key IN(${keySQL}))t;`));writeFileSync(resolve(output,'private-config-restore.json'),JSON.stringify(savedRows),{mode:0o600});touched=true;sql("DELETE FROM futo_backups_config WHERE key='telemetry';");
 adminToken=(await request('administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 // 只保存公开布尔/状态字段；确认标志是行存在判断，null/false 也应返回 true。
 const initialStatus=await action('status-initial','GET','',200);assert.equal(initialStatus.status,'ready');assert.equal(initialStatus.requiresAuthentication,false);assert.equal(initialStatus.isAuthenticated,false);assert(!('error' in initialStatus));
 for(const key of ['onboarded-key','skipped-onboarding-extra-config','telemetry','restore-awaiting-continue'])sql("DELETE FROM futo_backups_config WHERE key='"+key+"';");
 const emptyStatus=await action('status-no-confirmations','GET','',200);assert.equal(emptyStatus.hasTelemetry,'none');assert.equal(emptyStatus.hasOnboardedKey,false);assert.equal(emptyStatus.hasSkippedExtraConfig,false);assert(!('restoreJobId' in emptyStatus));
 for(const value of [null,false,{}]){putConfig('onboarded-key',value);putConfig('skipped-onboarding-extra-config',value);putConfig('telemetry',value);const v=await action('status-row-exists-'+JSON.stringify(value),'GET','',200);assert.equal(v.hasTelemetry,'full');assert.equal(v.hasOnboardedKey,true);assert.equal(v.hasSkippedExtraConfig,true);}
 sql("DELETE FROM futo_backups_config WHERE key='telemetry';");
 statusRowsOwned=true;
 sql(`INSERT INTO futo_backups_jobs(id,name,data,"repositoryId",status,"logFilePath","queuedAt")VALUES(${uuid(statusFixture)},'repository-restore-from-point','{}','synthetic1970','complete','','1970-01-01T00:00:00Z');`);
 assert(!('restoreJobId' in await action('status-no-continue-marker','GET','',200)));putConfig('restore-awaiting-continue',null);
 for(const terminal of ['complete','warn','failed','cancelled','incomplete']){sql(`UPDATE futo_backups_jobs SET status='${terminal}' WHERE id=${uuid(statusFixture)};`);const v=await action('status-terminal-'+terminal,'GET','',200);if(['complete','warn'].includes(terminal))assert.equal(v.restoreJobId,statusFixture);else assert(!('restoreJobId' in v));}
 sql('DELETE FROM futo_backups_jobs WHERE id='+uuid(statusFixture)+';');
 sql(`INSERT INTO futo_backups_backends(id,configuration)VALUES(${uuid(statusBackend)},'{"type":"local","path":"/tmp/status1970"}');INSERT INTO futo_backups_repositories(id,"remoteId","backendId",name)VALUES(${uuid(statusRepository)},'synthetic1970',${uuid(statusBackend)},'Synthetic 1970');INSERT INTO futo_backups_schedule(id,name,paused,cron)VALUES(${uuid(statusSchedule)},'Synthetic 1970',true,'0 0 1 1 *');`);
 const configuredStatus=await action('status-configured-without-successful-backup','GET','',200);assert.equal(configuredStatus.hasBackend,true);assert.equal(configuredStatus.hasBackup,true);assert.equal(configuredStatus.hasSchedule,true);
 sql('DELETE FROM futo_backups_schedule WHERE id='+uuid(statusSchedule)+';DELETE FROM futo_backups_repositories WHERE id='+uuid(statusRepository)+';DELETE FROM futo_backups_backends WHERE id='+uuid(statusBackend)+';');statusRowsOwned=false;
 const original=await action('existing-recovery-key','GET','/recovery-key',200);assert(original.recoveryKey===readConfig('encryption-key').key,'existing recovery key must match original state');
 const credentials={email:runID+'@example.invalid',password:'SyntheticOnboarding1970!',name:'Onboarding 1970'},user=(await request('create-user','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const member=(await request('login-user','POST','/api/auth/login',201,credentials)).body.accessToken;
 const min=(await request('minimal-key','POST','/api/api-keys',201,{name:runID,permissions:['user.read']},adminToken)).body;keys.push(min.apiKey.id);const all=(await request('all-key','POST','/api/api-keys',201,{name:runID,permissions:['all']},adminToken)).body;keys.push(all.apiKey.id);
 for(const [method,suffix,body]of[['GET',''],['GET','/recovery-key'],['PUT','/recovery-key',{recoveryKey:'Synthetic1970'}],['POST','/recovery-key'],['POST','/skip'],['POST','/telemetry'],['POST','/restore/continue'],['POST','/report-error']]){
  await action('anonymous-'+method+suffix,method,suffix,401,body,null);await action('member-'+method+suffix,method,suffix,403,body,member);await action('minimum-key-'+method+suffix,method,suffix,403,body,null,{'x-api-key':min.secret});
 }
 await action('status-all-key','GET','',200,undefined,null,{'x-api-key':all.secret});
 for(const [label,value]of Object.entries({empty:'',text:'Synthetic recovery 1970',hex:'01'.repeat(32),unicode:'测试恢复1970'})){
  await action('import-'+label,'PUT','/recovery-key',200,{recoveryKey:value,ignored1970:true});const stored=readConfig('encryption-key');assert(JSON.stringify(stored)===JSON.stringify({key:value}),'import must replace only original key payload');const got=await action('read-'+label,'GET','/recovery-key',200);assert(got.recoveryKey===value,'imported recovery key must round-trip');
 }
 const beforeNul=JSON.stringify(readConfig('encryption-key'));await action('null-byte-database-rejection','PUT','/recovery-key',500,{recoveryKey:'1970\u0000key'});assert(JSON.stringify(readConfig('encryption-key'))===beforeNul,'database rejection must preserve existing key');
 for(const [label,body]of Object.entries({missing:{},null:{recoveryKey:null},number:{recoveryKey:1970},array:{recoveryKey:[]},object:{recoveryKey:{}},rootArray:[]}))await action('invalid-'+label,'PUT','/recovery-key',400,body);
 putConfig('encryption-key',{});assert.deepEqual(await action('missing-key-field','GET','/recovery-key',200),{});for(const value of [null,1970,false,['public1970'],{public1970:true}]){putConfig('encryption-key',{key:value});assert.deepEqual(await action('historical-key-'+JSON.stringify(value),'GET','/recovery-key',200),{recoveryKey:value});}
 putConfig('encryption-key',null);assert.equal((await action('null-key-config','GET','/recovery-key',500)).message,'Failed to current recovery key');sql("DELETE FROM futo_backups_config WHERE key='encryption-key';");assert.equal((await action('missing-key-config','GET','/recovery-key',500)).message,'Failed to current recovery key');
 // 在实际原密钥缺失时确认操作仍只写确认标志，不偷偷重新生成加密密钥。
 await action('confirm-without-key','POST','/recovery-key',201,{ignored1970:true});assert.deepEqual(readConfig('onboarded-key'),{isOnboarded:true});assert.equal(readConfig('encryption-key'),undefined);putConfig('encryption-key',{key:'Synthetic recovered1970'});await action('confirm-idempotent','POST','/recovery-key',201,[]);await action('import-preserves-confirmation','PUT','/recovery-key',200,{recoveryKey:'Synthetic later1970'});assert.deepEqual(readConfig('onboarded-key'),{isOnboarded:true});
 await action('all-key-read','GET','/recovery-key',200,undefined,null,{'x-api-key':all.secret});await action('skip','POST','/skip',201,{ignored1970:true});assert.deepEqual(readConfig('skipped-onboarding-extra-config'),{isSkipped:true});await action('skip-idempotent','POST','/skip',201,[]);
 for(const [label,value,expected]of [['absent',undefined,false],['true',{isAwaiting:true,databaseRestored:true},true],['false',{databaseRestored:false},false],['null-field',{databaseRestored:null},false],['null-config',null,false],['missing-field',{isAwaiting:true},false],['string',{databaseRestored:'public1970'},'public1970'],['zero',{databaseRestored:0},0],['array',{databaseRestored:[false]},[false]]]){if(value===undefined)sql("DELETE FROM futo_backups_config WHERE key='restore-awaiting-continue';");else putConfig('restore-awaiting-continue',value);assert.deepEqual(await action('continue-'+label,'POST','/restore/continue',201,{}),{databaseRestored:expected});assert.equal(readConfig('restore-awaiting-continue'),undefined);}
 // 原错误遥测也读取配置表，故只令本轮单键写入失败，保留正常错误上报依赖。
 // 独立会话持有本轮标志行锁；确认实际 SQL 已等待后主动断开 HTTP，再释放锁验证写入仍完成。
 putConfig('skipped-onboarding-extra-config',{isSkipped:false});
 const blocker=spawn('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{stdio:['pipe','pipe','pipe']});let lockedOutput='',blockerError='';blocker.stdout.on('data',b=>lockedOutput+=b.toString());blocker.stderr.on('data',b=>blockerError+=b.toString());
 const blockerDone=new Promise(resolve=>blocker.once('close',code=>resolve(code)));blocker.stdin.write("BEGIN;SET LOCAL statement_timeout='30s';SELECT 1 FROM futo_backups_config WHERE key='skipped-onboarding-extra-config' FOR UPDATE;SELECT 'LOCKED1970';\n");
 try{await waitFor(()=>lockedOutput.includes('LOCKED1970'),v=>v,'owned row lock');const control=new AbortController();const pending=fetch(base+prefix+'/skip',{method:'POST',headers:{Authorization:'Bearer '+adminToken},signal:control.signal}).then(r=>({status:r.status}),e=>({error:e.name}));await waitFor(()=>Number(sql("SELECT count(*)FROM pg_stat_activity WHERE datname=current_database()AND pid<>pg_backend_pid()AND wait_event_type='Lock'AND lower(query)LIKE'%insert into%futo_backups_config%';")),v=>v>0,'accepted skip waiting on database');control.abort();assert.deepEqual(await pending,{error:'AbortError'});blocker.stdin.end('COMMIT;\n');assert.equal(await blockerDone,0);await waitFor(()=>readConfig('skipped-onboarding-extra-config')?.isSkipped,v=>v===true,'detached accepted skip completion');observations.push({intentionallyAbortedHTTPRequests:1,acceptedSkipCompletedAfterDisconnect:true});}finally{if(blocker.exitCode===null&&!blocker.stdin.destroyed){blocker.stdin.end('ROLLBACK;\n');await blockerDone;}}
 sql("CREATE FUNCTION onboarding_write_failure1970()RETURNS trigger LANGUAGE plpgsql AS $test1970$BEGIN IF NEW.key='skipped-onboarding-extra-config' THEN RAISE EXCEPTION 'Synthetic onboarding write failure';END IF;RETURN NEW;END$test1970$;CREATE TRIGGER onboarding_write_failure1970 BEFORE INSERT OR UPDATE ON futo_backups_config FOR EACH ROW EXECUTE FUNCTION onboarding_write_failure1970();");try{await action('dependency-failure','POST','/skip',500)}finally{sql('DROP TRIGGER onboarding_write_failure1970 ON futo_backups_config;DROP FUNCTION onboarding_write_failure1970();')}
 assert.equal(calls.length,0);sql(`INSERT INTO futo_backups_backends(id,configuration)VALUES(${uuid(cloudID)},${valueSQL({type:'yucca',url:providerRoot,accessToken:cookie})});`);cloudOwned=true;
 await action('consent-telemetry','POST','/telemetry',201,{});assert.deepEqual(readConfig('telemetry'),{level:'full'});await waitFor(()=>calls.length,v=>v===1,'telemetry consent');providerStatus=503;await action('consent-provider-failure','POST','/telemetry',201);await waitFor(()=>calls.length,v=>v===2,'failed telemetry delivery');assert.deepEqual(readConfig('telemetry'),{level:'full'});for(const call of calls){assert.equal(call.method,'POST');assert.equal(call.path,'/api/metrics/submit/log');assert.equal(call.cookieValid,true);assert.deepEqual(call.body,{summary:'Telemetry consent granted',data:{version:'1.18.1'}});}
 // 用户主动上报不依赖普通遥测同意；报告无错误时必须省略 undefined error，忽略任意无 DTO 正文。
 sql("DELETE FROM futo_backups_config WHERE key='telemetry';");providerStatus=200;
 await action('report-error-without-consent','POST','/report-error',201,{ignored1970:true});await waitFor(()=>calls.length,v=>v===3,'forced error report');assert.equal(readConfig('telemetry'),undefined);
 providerStatus=503;await action('report-error-provider-failure','POST','/report-error',201,[]);await waitFor(()=>calls.length,v=>v===4,'forced error delivery failure');assert.equal(readConfig('telemetry'),undefined);
 for(const call of calls.slice(2)){assert.equal(call.method,'POST');assert.equal(call.path,'/api/metrics/submit/log');assert.equal(call.cookieValid,true);assert.deepEqual(call.body,{summary:'Bootstrap error',data:{version:'1.18.1'}});}
 const digest=()=>sql("SELECT md5(coalesce(json_agg(t ORDER BY key)::text,''))FROM futo_backups_config t;"),beforeReset=digest();
 for(const [label,token,headers,status]of[['anonymous',null,{},401],['member',member,{},403],['minimum-key',null,{'x-api-key':min.secret},403],['administrator',adminToken,{},400],['all-key',null,{'x-api-key':all.secret},400]]){const result=await request('production-reset-'+label,'POST','/api/futo-backups/debug/reset',status,{ignored1970:true},token,headers);if(status===400)assert.deepEqual(result.body,{message:'Not in development mode'});assert.equal(digest(),beforeReset);}
 observations.push({existingRecoveryKeyMatchesDatabase:true,importedKeyRoundTrips:true,confirmationDoesNotGenerateOrResetKey:true,continueClearsOnlyAwaitingKey:true,telemetryDeliveredAfterConsent:true,providerFailurePreservesConsent:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{if(unknownOutcome||failure)throw Error('Failed validation or unknown outcome; private recovery and fixtures retained for reconciliation');if(statusRowsOwned){sql('DELETE FROM futo_backups_jobs WHERE id='+uuid(statusFixture)+';DELETE FROM futo_backups_schedule WHERE id='+uuid(statusSchedule)+';DELETE FROM futo_backups_repositories WHERE id='+uuid(statusRepository)+';DELETE FROM futo_backups_backends WHERE id='+uuid(statusBackend)+';');}if(cloudOwned)sql(`DELETE FROM futo_backups_backends WHERE id=${uuid(cloudID)};`);if(touched){sql(`DELETE FROM futo_backups_config WHERE key IN(${keySQL});`);for(const row of savedRows)putConfig(row.key,row.value);const restored=JSON.parse(sql(`SELECT coalesce(json_agg(t ORDER BY key),'[]')FROM(SELECT key,value FROM futo_backups_config WHERE key IN(${keySQL}))t;`));assert(JSON.stringify(restored)===JSON.stringify(savedRows),'original private configuration must be restored');unlinkSync(resolve(output,'private-config-restore.json'));}for(const id of keys)await request('cleanup-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor(()=>sql(`SELECT count(*)FROM "user"WHERE id=${uuid(user.id)};`),v=>v==='0','user deletion');}assert.equal(sql('SELECT count(*)FROM futo_backups_jobs;'),'0');cleanup={originalConfigurationRestored:true,privateRecoveryFileRemoved:true,remainingUsers:0,remainingKeys:0,remainingCloudBackends:0,noJobsCreated:true};}catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 await new Promise(resolve=>server.close(resolve));writeFileSync(resolve(output,'observations.json'),JSON.stringify(observations,null,2));writeFileSync(resolve(output,'provider.json'),JSON.stringify(calls,null,2));const summary={kind:'futo_onboarding_actions_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Recovery configuration, consent, explicit bootstrap error reporting without opt-in and production reset rejection; failed bootstrap, development reset and backup/restore execution are separate'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
