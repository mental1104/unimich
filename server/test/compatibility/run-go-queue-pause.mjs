/** 通过公开 HTTP 验证队列暂停与持久化恢复；原生 BullMQ 和独立 PostgreSQL 锁提供隔离证据，不触碰生产。 */
import assert from 'node:assert/strict';
import {queuePauseFixture} from './queue-pause-fixture.mjs';
import {execFileSync,spawn} from 'node:child_process';
import {createHash,randomBytes} from 'node:crypto';
import {chmodSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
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
const runID=`queuepause1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 * 此入口只读核验本轮持久化及清理终态，不作为业务写 API 的替代。
 */
function sql(statement){return execFileSync('docker',['exec','-i',`${identity.project}-database-1`,'psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}

/** 验证 value 是本轮可安全用于精确 SQL 清理的 UUID，返回单引号包裹的 SQL UUID 常量。 */
function uuid(value){assert.match(value,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);return `'${value}'`;}



const control=queuePauseFixture(identity),enabled=container.Config.Env.includes('IMMICH_FORK_PIPELINE_AUTO_RESUME=true'),duration=Number(container.Config.Env.find(x=>x.startsWith('IMMICH_FORK_PIPELINE_PAUSE_MS='))?.split('=')[1]??900000),interval=Number(container.Config.Env.find(x=>x.startsWith('IMMICH_FORK_PIPELINE_CHECK_MS='))?.split('=')[1]??10000),adminKeys=[],before=[],evidence=[],intentChecks=[],observations=[];
const override=process.argv.find(x=>x.startsWith('--policy-override='))?.slice('--policy-override='.length);if(override)assert.equal(override,resolve(state,'queue-pause.override.json'));
/** record 校验本轮 name 的真实意图及 mode；有期限时必须精确为已配置 duration，而不是只检查 isPaused。 */
function record(name,mode){const row=control('snapshot',name);assert(row.paused);const pause=JSON.parse(row.intent);assert.equal(pause.mode,mode);assert(Number.isSafeInteger(pause.pausedAt));if(mode==='temporary')assert.equal(pause.resumeAt-pause.pausedAt,duration);else assert.equal(pause.resumeAt,null);intentChecks.push({name,mode,observedAt:Date.now(),...row});writeFileSync(resolve(output,'pause-intent-checkpoints.json'),JSON.stringify(intentChecks,null,2));return row;}
/** waitState 对真实 Redis 状态轮询 predicate；label/timeout 为当前场景说明和最大毫秒数，不改时钟或清缓存。 */
async function waitState(label,predicate,timeout=3000){const end=Date.now()+timeout;while(true){const row=control('snapshot','editor');if(predicate(row)){observations.push({label,observedAt:Date.now(),...row});writeFileSync(resolve(output,'pause-policy-observations.json'),JSON.stringify(observations,null,2));return row;}assert(Date.now()<end,label+' timed out');await new Promise(ok=>setTimeout(ok,100));}}
/** restart 重建同一已核验 API，使用现有私有覆盖配置并更新地址；worker/数据库/卷不重建。 */
async function restart(){const args=['compose','-p',identity.project,'-f',resolve(state,'compose.json')];if(override)args.push('-f',override);args.push('up','-d','--no-deps','--force-recreate','api');execFileSync('docker',args,{stdio:'ignore'});const end=Date.now()+45000;while(true){const api=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1'],{encoding:'utf8'}))[0];assert.equal(api.Image,identity.api);base='http://'+api.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';try{if((await fetch(base+'/api/server/ping',{signal:AbortSignal.timeout(1000)})).ok)return;}catch{}assert(Date.now()<end,'Restart readiness timed out');await new Promise(ok=>setTimeout(ok,200));}}
/** lockProbe 用独立 PostgreSQL 会话短暂持有原锁 853；只操作 advisory lock，不写业务表，验证 HTTP 写入确实等待跨进程锁。 */
async function lockProbe(){
 const child=spawn('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{stdio:['pipe','pipe','pipe']});let stderr='';child.stderr.on('data',x=>stderr+=x);const done=new Promise((ok,bad)=>{child.once('error',bad);child.once('exit',code=>code===0?ok():bad(Error('Lock fixture failed: '+stderr)));});child.stdin.end("SET application_name='"+runID+"'; SELECT pg_advisory_lock(853); SELECT pg_sleep(1.5); SELECT pg_advisory_unlock(853);\n");
 const end=Date.now()+5000;while(sql("SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a ON a.pid=l.pid WHERE l.locktype='advisory' AND l.objid=853 AND l.granted AND a.application_name='"+runID+"';")!=='1'){assert(Date.now()<end,'Lock fixture did not acquire lock');await new Promise(ok=>setTimeout(ok,20));}
 const old=control('snapshot','editor');let settled=false;const pending=request('pause-lock-serialized','PUT','/api/queues/editor',200,{isPaused:true},adminToken).then(value=>{settled=true;return value;});await new Promise(ok=>setTimeout(ok,150));assert.equal(settled,false,'Pause ignored PostgreSQL lock 853');assert.equal(control('snapshot','editor').intent,old.intent);await done;await pending;writeFileSync(resolve(output,'pause-lock-probe.json'),JSON.stringify({lockKey:853,requestDeferred:true,intentUnchangedWhileLocked:true},null,2));record('editor',enabled?'temporary':'persistent');await request('resume-after-lock','PUT','/api/queues/editor',200,{isPaused:false},adminToken);}
try{
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const userCredentials={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:'Queue pause fixture',shouldChangePassword:false},user=(await request('create-user','POST','/api/admin/users',201,userCredentials,adminToken)).body;users.push(user);const actor=(await request('login-user','POST','/api/auth/login',201,userCredentials)).body;
 const good=(await request('admin-update-key','POST','/api/api-keys',201,{name:'Queue update',permissions:['queue.update']},adminToken)).body;adminKeys.push(good.id);const read=(await request('admin-read-key','POST','/api/api-keys',201,{name:'Queue read only',permissions:['queue.read']},adminToken)).body;adminKeys.push(read.id);const ordinary=(await request('user-update-key','POST','/api/api-keys',201,{name:'No administrator elevation',permissions:['queue.update']},actor.accessToken)).body;
 for(const name of ['editor','backupDatabase','backgroundTask','videoConversion','storageTemplateMigration','migration']){const row=control('snapshot',name);if(name==='editor'||name==='backupDatabase')assert.equal(row.pendingIDs.length,0,'Pause fixture requires empty work queue');before.push(row);}writeFileSync(resolve(output,'queue-pause-before.json'),JSON.stringify(before,null,2));
 for(const [label,token,headers,status]of [['anonymous',undefined,{},401],['ordinary',actor.accessToken,{},403],['ordinary-key',undefined,{'x-api-key':ordinary.secret},403],['wrong-scope',undefined,{'x-api-key':read.secret},403]])await request('pause-'+label,'PUT','/api/queues/editor',status,{isPaused:true},token,headers);
 for(const [label,body]of [['missing',undefined],['null',{isPaused:null}],['string',{isPaused:'true'}],['number',{isPaused:1}],['array',[]]])await request('invalid-pause-'+label,'PUT','/api/queues/editor',400,body,adminToken);
 await request('invalid-pause-name','PUT','/api/queues/unknown',400,{isPaused:true},adminToken);assert.deepEqual(control('snapshot','editor'),before[0]);
 await request('pause-editor-key','PUT','/api/queues/editor',200,{isPaused:true,ignored:true},undefined,{'x-api-key':good.secret});const first=record('editor',enabled?'temporary':'persistent');for(const [label,body]of [['empty',{}],['unknown',{ignored:true}],['wrong-case',{IsPaused:false}]]){const response=(await request('pause-noop-'+label,'PUT','/api/queues/editor',200,body,adminToken)).body;assert(response.isPaused);assert.equal(control('snapshot','editor').intent,first.intent);}
 await new Promise(ok=>setTimeout(ok,30));await request('pause-renew','PUT','/api/queues/editor',200,{isPaused:true},adminToken);const renewed=record('editor',enabled?'temporary':'persistent');assert(JSON.parse(renewed.intent).pausedAt>JSON.parse(first.intent).pausedAt);
 await request('resume-editor','PUT','/api/queues/editor',200,{isPaused:false},adminToken);assert.equal(control('snapshot','editor').intent,null);assert.equal(control('snapshot','editor').paused,false);
 for(const name of ['videoConversion','storageTemplateMigration','migration']){const row=control('snapshot',name),response=(await request('resume-disabled-'+name,'PUT','/api/queues/'+name,400,{isPaused:false},adminToken)).body;assert.equal(response.message,'Queue is disabled: '+name);assert.deepEqual(control('snapshot',name),row);await request('pause-disabled-'+name,'PUT','/api/queues/'+name,200,{isPaused:true},adminToken);record(name,'persistent');}
 const bg=control('snapshot','backgroundTask'),response=(await request('pause-background-forbidden','PUT','/api/queues/backgroundTask',400,{isPaused:true},adminToken)).body;assert.equal(response.message,'The BackgroundTask queue cannot be paused');assert.deepEqual(control('snapshot','backgroundTask'),bg);
 await request('pause-nonpipeline','PUT','/api/queues/backupDatabase',200,{isPaused:true},adminToken);record('backupDatabase','persistent');await request('resume-nonpipeline','PUT','/api/queues/backupDatabase',200,{isPaused:false},adminToken);assert.equal(control('snapshot','backupDatabase').intent,null);
 await lockProbe();
 await request('pause-before-restart','PUT','/api/queues/editor',200,{isPaused:true},adminToken);const durable=record('editor',enabled?'temporary':'persistent');await restart();if(enabled){const deadline=JSON.parse(durable.intent).resumeAt;if(Date.now()<deadline-500){const after=record('editor','temporary');assert.equal(after.intent,durable.intent);}await waitState('Temporary pause expiry',x=>!x.paused&&x.intent===null,Math.max(2000,deadline-Date.now()+3000));}else{const after=record('editor','persistent');assert.equal(after.intent,durable.intent);await request('resume-after-restart','PUT','/api/queues/editor',200,{isPaused:false},adminToken);}
 if(enabled){
 control('unmanaged','editor');const adopted=await waitState('Historical pause adoption',x=>x.paused&&x.intent!==null);assert.equal(JSON.parse(adopted.intent).mode,'temporary');assert.equal(JSON.parse(adopted.intent).resumeAt-JSON.parse(adopted.intent).pausedAt,duration);await request('resume-adopted','PUT','/api/queues/editor',200,{isPaused:false},adminToken);
 const persistent=JSON.stringify({mode:'persistent',pausedAt:Date.now(),resumeAt:null});control('record','editor',{raw:persistent});await new Promise(ok=>setTimeout(ok,interval*3));assert.equal(control('snapshot','editor').intent,persistent);assert(control('snapshot','editor').paused);await request('resume-persistent','PUT','/api/queues/editor',200,{isPaused:false},adminToken);
 const corrupted=JSON.stringify({MODE:'temporary',pausedAt:1,resumeAt:1});control('record','editor',{raw:corrupted});await new Promise(ok=>setTimeout(ok,interval*3));const safe=control('snapshot','editor');assert(safe.paused);assert.equal(safe.intent,corrupted);writeFileSync(resolve(output,'pause-corrupt-preserved.json'),JSON.stringify(safe,null,2));await request('pause-corrupt-noop','PUT','/api/queues/editor',200,{},adminToken);await request('resume-corrupt','PUT','/api/queues/editor',200,{isPaused:false},adminToken);
 control('stale','editor',{raw:persistent});await waitState('Stale intent cleanup',x=>!x.paused&&x.intent===null);control('record','editor',{raw:'{"mode":"temporary","pausedAt":1e3,"resumeAt":1e3}'});await waitState('Exponent timestamp expiry',x=>!x.paused&&x.intent===null);
 }
 evidence.push({kind:'Native queue pause/update and durable intent',enabled,duration,interval,postgresLock853:true,restartChecked:true,temporaryExpiry:enabled,unmanagedAdopted:enabled,persistentPreserved:true,corruptRecordPreserved:enabled,staleIntentRemoved:enabled,scientificTimestampAccepted:enabled,backgroundForbidden:true,disabledQueueResumeRejected:true,scope:'Modern queue PUT only; legacy commands/policy HTTP/scheduler, Redis failures/lock cancellation and multi-replica load remain open'});
}catch(error){failure={message:error.message};}
finally{
 try{const restored=[];for(const row of before){const after=control('restore',row.name,row);assert.equal(after.paused,row.paused);assert.equal(after.intent,row.intent);assert.equal(after.version,row.version);assert(row.pendingIDs.every(id=>after.pendingIDs.includes(id)));restored.push(after);}writeFileSync(resolve(output,'queue-pause-restored.json'),JSON.stringify(restored,null,2));for(const id of adminKeys){await request('cleanup-admin-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);assert.equal(sql('SELECT count(*) FROM api_key WHERE id='+uuid(id)+';'),'0');}for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);const end=Date.now()+45000;while(sql('SELECT count(*) FROM "user" WHERE id='+uuid(user.id)+';')!=='0'){assert(Date.now()<end,'Original worker cleanup timed out');await new Promise(ok=>setTimeout(ok,200));}}cleanup={remainingUsers:0,remainingAdminKeys:0,queueStateAndIntentRestored:true,preExistingJobsPreserved:true};}catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'partial_queue_pause_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(x=>x.result==='passed').length,failed:records.filter(x=>x.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence:evidence,scope:'Modern queue update plus persisted pause/restart/expiry subset; other queue command/scheduler/full failure/concurrency/client contracts remain open',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
