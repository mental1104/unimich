/** 通过公开 HTTP 验证队列清理；官方 BullMQ 创建可核验的状态夹具，禁止触碰生产或含既有任务的队列。 */
import assert from 'node:assert/strict';
import {runLegacyQueueCommands} from './legacy-queue-client.mjs';
import {execFileSync} from 'node:child_process';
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
const base=`http://${network.IPAddress}:2283`;
const statusChecks=process.argv.includes('--queue-status');
const legacyChecks=process.argv.includes('--legacy-commands');
const runID=`queuedrain1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let cleanup;let adminToken;

/** redact 递归隐藏 value 中的会话和密钥字符串，保留正文结构供独立评审；布尔密码状态保留。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

/** 对 method/path 发起实际请求并严格核对 status；body 为协议 DTO，token 为本次内存会话。
 * 返回解析正文和响应头；只保存状态、标签与正文摘要，不把登录或密钥凭据写入证据。
 */
async function request(label,method,path,status,body,token,headers={}){
 // 旧 empty 与 clear-failed 分别复用受控状态夹具；旧 clear-failed 必须保留等待项。
 if(legacyChecks&&label.startsWith('drain-')){method='PUT';path='/api/jobs/editor';if(status===204)status=200;body={command:body?.failed?'clear-failed':'empty'};}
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



const fixtureContainer=identity.project+'-queue-fixture',fixtureQueue='editor',adminKeys=[];let fixtureStarted=false,workerStopped=false;
/** fixture 仅在本轮临时 Node 工具容器调用官方 Queue/Worker；action 控制自有队列状态，任何既有异源任务都会阻止操作。
 * failedCount 是本轮待生成的失败项数；实际失败/完成/执行中状态均通过 Worker.getNextJob 和 Job 生命周期方法产生。
 */
function fixture(action,failedCount=0){
 const program=`const {Queue,Worker}=require('/usr/src/app/server/node_modules/bullmq');let input='';process.stdin.on('data',x=>input+=x).on('end',async()=>{let q,w;try{const v=JSON.parse(input),connection={host:process.env.REDIS_HOSTNAME||'redis',port:Number(process.env.REDIS_PORT||6379),password:process.env.REDIS_PASSWORD||undefined,db:Number(process.env.REDIS_DBINDEX||0)};if(v.queue!=='editor'||!/^queuedrain1970-[0-9]+-[a-f0-9]+$/.test(v.runID))throw Error('Invalid fixture');q=new Queue(v.queue,{connection,prefix:'immich_bull',skipMetasUpdate:true});const types=['active','failed','completed','delayed','waiting','paused','prioritized','waiting-children'];const before=await q.getJobs(types,0,-1,true);if(before.some(x=>x.data.testRun!==v.runID))throw Error('Foreign queue jobs prevent fixture operation');if(v.action==='seed'){if(before.length)throw Error('Fixture requires empty queue');await q.resume();w=new Worker(v.queue,async()=>null,{connection,prefix:'immich_bull',autorun:false,lockDuration:180000});await w.waitUntilReady();for(let i=0;i<v.failedCount;i++){await q.add('AssetEditThumbnailGeneration',{testRun:v.runID,kind:'failed',index:i});const job=await w.getNextJob(v.runID);if(!job)throw Error('Missing next job');await job.moveToFailed(Error('Synthetic isolated failure'),v.runID,false);}await q.add('AssetEditThumbnailGeneration',{testRun:v.runID,kind:'completed'});let job=await w.getNextJob(v.runID);await job.moveToCompleted({testRun:v.runID},v.runID,false);await q.add('AssetEditThumbnailGeneration',{testRun:v.runID,kind:'active'});job=await w.getNextJob(v.runID);if(!job)throw Error('Missing active job');await q.pause();await q.add('AssetEditThumbnailGeneration',{testRun:v.runID,kind:'delayed'},{delay:3600000});}else if(v.action==='waiting'){if(!await q.isPaused())throw Error('Fixture queue not paused');await q.add('AssetEditThumbnailGeneration',{testRun:v.runID,kind:'waiting'});await q.add('AssetEditThumbnailGeneration',{testRun:v.runID,kind:'prioritized'},{priority:1});}else if(v.action==='cleanup'){for(const job of before){if(await job.getState()==='active')await job.moveToCompleted(null,v.runID,false);await job.remove();}}else if(v.action==='restore'){if(v.failedCount)await q.pause();else await q.resume();}else if(v.action!=='snapshot'&&v.action!=='all')throw Error('Unknown action');if(v.action==='all'){const rows=[];for(const name of ['thumbnailGeneration','metadataExtraction','videoMetadataExtraction','nikonPairing','videoConversion','faceDetection','facialRecognition','smartSearch','duplicateDetection','backgroundTask','storageTemplateMigration','migration','search','sidecar','library','notifications','backupDatabase','ocr','workflow','integrityCheck','editor']){const current=new Queue(name,{connection,prefix:'immich_bull',skipMetasUpdate:true});try{rows.push({name,isPaused:await current.isPaused(),statistics:await current.getJobCounts('active','completed','failed','delayed','waiting','paused')});}finally{await current.close();}}process.stdout.write(JSON.stringify(rows));return;}const jobs=await q.getJobs(types,0,-1,true);process.stdout.write(JSON.stringify({paused:await q.isPaused(),version:await q.getVersion(),statistics:await q.getJobCounts('active','completed','failed','delayed','waiting','paused'),jobs:await Promise.all(jobs.map(async x=>({id:x.id,name:x.name,data:x.data,timestamp:x.timestamp,state:await x.getState()})))}));}catch(e){process.stderr.write(e.stack);process.exitCode=1;}finally{if(w)await w.close(true);if(q)await q.close();}});`;
 return JSON.parse(execFileSync('docker',['exec','-i',fixtureContainer,'node','-e',program],{input:JSON.stringify({action,queue:fixtureQueue,runID,failedCount}),encoding:'utf8',timeout:60000,maxBuffer:10*1024*1024}));
}
/** assertProtected 验证 snapshot 内真实 active/completed/delayed 的 ID、状态与负载保持 seed 原样，不把 HTTP 204 当作安全证据。 */
function assertProtected(snapshot,seed){for(const kind of ['active','completed','delayed']){const before=seed.jobs.find(x=>x.data.kind===kind),after=snapshot.jobs.find(x=>x.id===before.id);assert.deepEqual(after,before,kind+' fixture was modified');}assert.equal(snapshot.paused,seed.paused);assert.equal(snapshot.version,seed.version);}
/** statusSnapshot 对同一 label 的 editor 状态、现代列表及旧 /jobs 做真实公开读取；counts 是官方 BullMQ 只读夹具计数。 */
async function statusSnapshot(label){const expected=fixture('snapshot');const item=(await request('status-'+label,'GET','/api/queues/'+fixtureQueue,200,undefined,adminToken)).body;assert.equal(item.isPaused,expected.paused);assert.deepEqual(item.statistics,expected.statistics);assert.equal(item.name,fixtureQueue);assert.equal('metadataProgress' in item,false);const all=(await request('status-all-'+label,'GET','/api/queues',200,undefined,adminToken)).body;assert.equal(all.length,21);const localOracle=fixture('all');assert.deepEqual(all.map(({name,isPaused,statistics})=>({name,isPaused,statistics})),localOracle);writeFileSync(resolve(output,'queue-all-oracle-'+label+'.json'),JSON.stringify(localOracle,null,2));assert.deepEqual(all.find(x=>x.name===fixtureQueue),item);assert.deepEqual(all.map(x=>x.name),['thumbnailGeneration','metadataExtraction','videoMetadataExtraction','nikonPairing','videoConversion','faceDetection','facialRecognition','smartSearch','duplicateDetection','backgroundTask','storageTemplateMigration','migration','search','sidecar','library','notifications','backupDatabase','ocr','workflow','integrityCheck','editor']);const legacy=(await request('status-legacy-'+label,'GET','/api/jobs',200,undefined,adminToken)).body;assert.equal(Object.keys(legacy).length,21);for(const row of localOracle)assert.deepEqual(legacy[row.name],{queueStatus:{isActive:row.statistics.active>0,isPaused:row.isPaused},jobCounts:row.statistics});assert.deepEqual(legacy[fixtureQueue],{queueStatus:{isActive:expected.statistics.active>0,isPaused:expected.paused},jobCounts:expected.statistics});}
let initial,seed;const evidence=[];
try{
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const userCredentials={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:'Queue fixture',shouldChangePassword:false};const user=(await request('create-user','POST','/api/admin/users',201,userCredentials,adminToken)).body;users.push(user);const actor=(await request('login-user','POST','/api/auth/login',201,userCredentials)).body;
 const goodKey=(await request('admin-delete-key','POST','/api/api-keys',201,{name:'Queue delete',permissions:legacyChecks?['job.create']:['queueJob.delete']},adminToken)).body;adminKeys.push(goodKey.id);const readKey=(await request('admin-read-key','POST','/api/api-keys',201,{name:'Queue read only',permissions:['queueJob.read']},adminToken)).body;adminKeys.push(readKey.id);const userKey=(await request('user-delete-key','POST','/api/api-keys',201,{name:'No admin elevation',permissions:legacyChecks?['job.create']:statusChecks?['queueJob.delete','queue.read','job.read']:['queueJob.delete']},actor.accessToken)).body;
 assert.equal(JSON.parse(execFileSync('docker',['inspect',identity.project+'-worker-1'],{encoding:'utf8'}))[0].State.Running,true);
 // 独立工具容器只带固定 worker 镜像中的官方 BullMQ 库；不挂载媒体、不启动 TypeScript 应用或代理 API。
 const options=['run','-d','--name',fixtureContainer,'--label','immich.contract.fixture='+identity.project,'--network',identity.project+'_default'];for(const entry of worker.Config.Env.filter(x=>/^REDIS_/.test(x)))options.push('--env',entry);options.push('--entrypoint','node',identity.worker||identity.api,'-e','setInterval(()=>{},1000)');execFileSync('docker',options,{encoding:'utf8'});fixtureStarted=true;
 initial=fixture('snapshot');assert.equal(initial.jobs.length,0,'Fixture requires zero pre-existing jobs');writeFileSync(resolve(output,'queue-before.json'),JSON.stringify(initial,null,2));
 execFileSync('docker',['stop','--time','15',identity.project+'-worker-1'],{encoding:'utf8',timeout:30000});workerStopped=true;
 seed=fixture('seed',1005);assert.equal(seed.jobs.filter(x=>x.state==='failed').length,1005);assert.equal(seed.jobs.filter(x=>x.state==='active').length,1);writeFileSync(resolve(output,'queue-seed.json'),JSON.stringify(seed,null,2));
 const path='/api/queues/'+fixtureQueue+'/jobs';
 if(statusChecks){await statusSnapshot('seed');const allowed=(await request('admin-status-key','POST','/api/api-keys',201,{name:'Queue state read',permissions:['queue.read','job.read']},adminToken)).body;adminKeys.push(allowed.id);await request('status-valid-key','GET','/api/queues/'+fixtureQueue,200,undefined,undefined,{'x-api-key':allowed.secret});await request('status-legacy-valid-key','GET','/api/jobs',200,undefined,undefined,{'x-api-key':allowed.secret});for(const endpoint of ['/api/queues','/api/queues/editor','/api/jobs'])for(const [label,token,headers,status]of [['anonymous',undefined,{},401],['non-admin',actor.accessToken,{},403],['non-admin-key',undefined,{'x-api-key':userKey.secret},403],['wrong-scope',undefined,{'x-api-key':readKey.secret},403]])await request('status-'+endpoint+'-'+label,'GET',endpoint,status,undefined,token,headers);await request('invalid-status-name','GET','/api/queues/unknown',400,undefined,adminToken);}

 for(const [label,token,headers,status]of [['anonymous',undefined,{},401],['non-admin',actor.accessToken,{},403],['non-admin-key',undefined,{'x-api-key':userKey.secret},403],['wrong-scope',undefined,{'x-api-key':readKey.secret},403]])await request('drain-'+label,'DELETE',path,status,{failed:true},token,headers);
 for(const [label,body]of [['missing',undefined],['null',{failed:null}],['string',{failed:'true'}],['number',{failed:1}],['array',[]]])await request('invalid-drain-'+label,'DELETE',path,400,body,adminToken);
 await request('invalid-drain-name','DELETE','/api/queues/not-a-queue/jobs',400,{failed:true},adminToken);assert.deepEqual(fixture('snapshot'),seed,'Denied request changed queue');
 for(const [label,body]of [['empty',{}],['false',{failed:false}],['unknown',{ignored:true}]]){const before=fixture('waiting');assert.equal(before.jobs.filter(x=>['waiting','prioritized'].includes(x.data.kind)).length,2);if(statusChecks&&label==='empty')await statusSnapshot('waiting');await request('drain-'+label,'DELETE',path,204,body,adminToken);const after=fixture('snapshot');assert.equal(after.jobs.filter(x=>['waiting','prioritized'].includes(x.data.kind)).length,0);assert.equal(after.jobs.filter(x=>x.state==='failed').length,1005);assertProtected(after,seed);}
 const failed=(await request('read-nonempty-failed','GET',path+'?status=failed',200,undefined,adminToken)).body;assert.equal(failed.length,1001);assert.deepEqual(failed,seed.jobs.filter(x=>x.state==='failed').slice().reverse().slice(0,1001).map(({state,...job})=>job));const active=(await request('read-nonempty-active','GET',path+'?status=active',200,undefined,adminToken)).body;assert.equal(active.length,1);assert.deepEqual(active,seed.jobs.filter(x=>x.data.kind==='active').map(({state,...job})=>job));const completed=(await request('read-nonempty-completed','GET',path+'?status=completed',200,undefined,adminToken)).body;assert.equal(completed.length,1);assert.deepEqual(completed,seed.jobs.filter(x=>x.data.kind==='completed').map(({state,...job})=>job));
 fixture('waiting');await request('drain-failed-first-1000','DELETE',path,204,{failed:true},undefined,{'x-api-key':goodKey.secret});let after=fixture('snapshot');assert.equal(after.jobs.filter(x=>x.state==='failed').length,5);assertProtected(after,seed);if(statusChecks)await statusSnapshot('after-first-clean');if(legacyChecks)assert.equal(after.jobs.filter(x=>['waiting','prioritized'].includes(x.data.kind)).length,2);writeFileSync(resolve(output,'queue-after-first-clean.json'),JSON.stringify(after,null,2));await request('drain-failed-remainder','DELETE',path,204,{failed:true},adminToken);after=fixture('snapshot');assert.equal(after.jobs.filter(x=>x.state==='failed').length,0);assertProtected(after,seed);await request('drain-idempotent','DELETE',path,204,{failed:true},adminToken);assert.deepEqual(fixture('snapshot'),after);if(statusChecks){await statusSnapshot('after-clean');evidence.push({kind:'Modern and legacy queue state APIs',queueNames:21,nonemptyEditorStates:['failed','active','completed','delayed','waiting','prioritized'],statisticsMatchOfficialNode:true,legacyActiveChecked:true,scope:'Zero-asset metadata progress here; actual assets and pending import progress require library supplement'});}
 if(legacyChecks)evidence.push(await runLegacyQueueCommands({request,fixtureContainer,token:adminToken,key:goodKey.secret,userToken:actor.accessToken,userKey:readKey.secret,output}));
 evidence.push({kind:'Queue deletion with actual official BullMQ lifecycle fixtures',failedCreated:1005,firstFailedCleanup:1000,failedRemainder:5,waitingAndPrioritizedRemoved:true,activeCompletedDelayedPreserved:true,pausedAndMetadataPreserved:true,nonemptyReadStatuses:['active','failed','completed'],scope:'Editor queue fixture only; original application worker stopped during controlled fixture, no production or business media touched'});
}catch(error){failure={message:error.message};}
finally{
 try{
 if(fixtureStarted){if(seed||workerStopped){const before=fixture('snapshot');assert(before.jobs.every(x=>x.data.testRun===runID));const removed=fixture('cleanup');assert.equal(removed.jobs.length,0);if(initial){const restored=fixture('restore',initial.paused?1:0);assert.equal(restored.paused,initial.paused);assert.equal(restored.version,initial.version);}writeFileSync(resolve(output,'queue-cleanup.json'),JSON.stringify({remainingOwnedJobs:0,initialPauseRestored:true},null,2));}execFileSync('docker',['rm','-f',fixtureContainer],{encoding:'utf8'});fixtureStarted=false;}
 if(workerStopped){execFileSync('docker',['start',identity.project+'-worker-1'],{encoding:'utf8'});workerStopped=false;}
 for(const id of adminKeys)await request('cleanup-admin-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);
 for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);const end=Date.now()+45000;while(sql('SELECT count(*) FROM "user" WHERE id='+uuid(user.id)+';')!=='0'){assert(Date.now()<end,'Original worker cleanup timed out');await new Promise(ok=>setTimeout(ok,200));}}
 assert.equal(JSON.parse(execFileSync('docker',['inspect',identity.project+'-worker-1'],{encoding:'utf8'}))[0].Image,identity.worker||identity.api);cleanup={remainingUsers:0,remainingAdminKeys:0,remainingOwnedJobs:0,workerRestored:true,queuePauseRestored:true};
 }catch(error){failure??={message:error.message};cleanup={error:error.message};if(workerStopped){execFileSync('docker',['start',identity.project+'-worker-1'],{encoding:'utf8'});workerStopped=false;}}
 const summary={kind:legacyChecks?'partial_queue_legacy_http_evidence':statusChecks?'partial_queue_status_http_evidence':'partial_queue_drain_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(x=>x.result==='passed').length,failed:records.filter(x=>x.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence:evidence,scope:'Queue job deletion and selected nonempty queries only; other controls/progress/scheduler/invalid DTO detail/fault/concurrency remain open',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
