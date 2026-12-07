/** 通过独立 HTTP 客户端验证全部手动任务线名/队列/负载及原 worker 实际执行；只接受归属明确的隔离栈。 */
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
// --queue-jobs 额外验收实际作业查询；保留不带选项的手动任务历史测试口径。
const searchJobs=process.argv.includes('--queue-jobs');
const runID=`${searchJobs?'queuejobs1970':'manual1970'}-${Date.now()}-${randomBytes(3).toString('hex')}`;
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



const adminKeys=[];const pauseReceipts=[];const createdJobs=[];const protocolEvidence=[];
/** control 仅在已验证的原 worker 内使用官方 BullMQ 客户端管理三个私有夹具队列；不调用应用业务实现。
 * action 为 snapshot/pause/restore/remove，name 为固定三种队列，data 只包含本轮精确任务 ID 或暂停布尔状态。
 */
function control(action,name,data={}){assert(['backgroundTask','backupDatabase','integrityCheck'].includes(name));const program='const {Queue}=require("/usr/src/app/server/node_modules/bullmq");let input="";process.stdin.on("data",x=>input+=x).on("end",async()=>{let q;try{const v=JSON.parse(input);if(!["backgroundTask","backupDatabase","integrityCheck"].includes(v.name))throw Error("invalid fixture queue");q=new Queue(v.name,{connection:{host:process.env.REDIS_HOSTNAME||"redis",port:Number(process.env.REDIS_PORT||6379),password:process.env.REDIS_PASSWORD||undefined,db:Number(process.env.REDIS_DBINDEX||0)},prefix:"immich_bull",skipMetasUpdate:true});if(v.action==="seed"){if(!await q.isPaused())throw Error("Fixture queue must be paused");await q.addBulk(v.data.jobs);}else if(v.action==="pause")await q.pause();else if(v.action==="restore"){if(v.data.paused)await q.pause();else await q.resume();}else if(v.action==="remove"){for(const id of v.data.ids){if(!/^[0-9]+$/.test(id))throw Error("invalid fixture job ID");const job=await q.getJob(id);if(job)await job.remove();}}else if(v.action!=="snapshot")throw Error("invalid fixture action");const jobs=await q.getJobs(["wait","paused","prioritized","delayed"],0,-1,true);process.stdout.write(JSON.stringify({paused:await q.isPaused(),version:await q.getVersion(),active:await q.getActiveCount(),jobs:jobs.map(x=>({id:x.id,name:x.name,data:x.data,timestamp:x.timestamp}))}));}catch(e){process.stderr.write(e.message);process.exitCode=1;}finally{if(q)await q.close();}});';return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',program],{input:JSON.stringify({action,name,data}),encoding:'utf8',timeout:15000}));}
/** restoreQueues 移除本轮精确收据中的尚未执行任务，再恢复原暂停状态；绝不清空队列或删除既有任务。 */
function restoreQueues(){for(const row of createdJobs.splice(0))control('remove',row.queue,{ids:[row.id]});for(const row of pauseReceipts.splice(0)){const restored=control('restore',row.name,{paused:row.paused});assert.equal(restored.paused,row.paused);assert.equal(restored.version,row.version);assert(row.initialIDs.every(id=>restored.jobs.some(x=>x.id===id)),'Pre-existing queue job disappeared');}}
try{
 const creds=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,creds)).body.accessToken;const credentials={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:'Manual job',shouldChangePassword:false};const user=(await request('create-user','POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});const actor=(await request('login-user','POST','/api/auth/login',201,credentials)).body;
 const goodKey=(await request('admin-job-key','POST','/api/api-keys',201,{name:'Manual create',permissions:['job.create']},adminToken)).body;adminKeys.push(goodKey.id);const readKey=(await request('admin-read-key','POST','/api/api-keys',201,{name:'Manual read',permissions:['job.read']},adminToken)).body;adminKeys.push(readKey.id);const userKey=(await request('user-job-key','POST','/api/api-keys',201,{name:'No admin elevation',permissions:['job.create']},actor.accessToken)).body;
 let queueKey;if(searchJobs){queueKey=(await request('admin-queue-job-key','POST','/api/api-keys',201,{name:'Queue job read',permissions:['queueJob.read']},adminToken)).body;adminKeys.push(queueKey.id);for(const name of ['thumbnailGeneration','metadataExtraction','videoMetadataExtraction','nikonPairing','videoConversion','faceDetection','facialRecognition','smartSearch','duplicateDetection','backgroundTask','storageTemplateMigration','migration','search','sidecar','library','notifications','backupDatabase','ocr','workflow','integrityCheck','editor']){const response=await request('queue-search-empty-'+name,'GET','/api/queues/'+name+'/jobs',200,undefined,adminToken);assert(Array.isArray(response.body));}}
 const specs=[['person-cleanup','backgroundTask','PersonCleanup',{}],['tag-cleanup','backgroundTask','TagCleanup',{}],['user-cleanup','backgroundTask','UserDeleteCheck',{}],['memory-cleanup','backgroundTask','MemoryCleanup',{}],['memory-create','backgroundTask','MemoryGenerate',{}],['backup-database','backupDatabase','DatabaseBackup',{}],['integrity-missing-files','integrityCheck','IntegrityMissingFilesQueueAll',{}],['integrity-untracked-files','integrityCheck','IntegrityUntrackedFilesQueueAll',{}],['integrity-checksum-mismatch','integrityCheck','IntegrityChecksumFiles',{}],['integrity-missing-files-refresh','integrityCheck','IntegrityMissingFilesQueueAll',{refreshOnly:true}],['integrity-untracked-files-refresh','integrityCheck','IntegrityUntrackedFilesQueueAll',{refreshOnly:true}],['integrity-checksum-mismatch-refresh','integrityCheck','IntegrityChecksumFiles',{refreshOnly:true}],['integrity-missing-files-delete-all','integrityCheck','IntegrityDeleteReportType',{type:'missing_file'}],['integrity-untracked-files-delete-all','integrityCheck','IntegrityDeleteReportType',{type:'untracked_file'}],['integrity-checksum-mismatch-delete-all','integrityCheck','IntegrityDeleteReportType',{type:'checksum_mismatch'}]];
 // 暂停仅是 Redis 协议夹具，不计作 Go 队列管理 API 验收；不执行备份/报告删除等全局任务来伪造入口成功。
 for(const name of ['backgroundTask','backupDatabase','integrityCheck']){const before=control('snapshot',name);assert.equal(before.active,0,'Fixture requires quiescent worker queues');pauseReceipts.push({name,paused:before.paused,version:before.version,initialIDs:before.jobs.map(x=>x.id)});const paused=control('pause',name);assert.equal(paused.paused,true);assert.equal(paused.version,before.version);}writeFileSync(resolve(output,'queue-fixture-before.json'),JSON.stringify(pauseReceipts,null,2));
 const verified=[];for(const [name,queue,wire,data]of specs){const before=control('snapshot',queue);const keyHeaders=name==='backup-database'?{'x-api-key':goodKey.secret}:{};await request('manual-'+name,'POST','/api/jobs',204,{name,ignored:'stripped'},name==='backup-database'?undefined:adminToken,keyHeaders);const after=control('snapshot',queue),delta=after.jobs.filter(x=>!before.jobs.some(y=>y.id===x.id));for(const job of delta)createdJobs.push({queue,id:job.id});assert.equal(delta.length,1,'Manual API must enqueue exactly one task');const job=delta[0];assert.equal(job.name,wire);assert.deepEqual(job.data,data);assert(Number.isInteger(job.timestamp)&&job.timestamp>0);assert.equal(after.version,before.version);verified.push({manual:name,queue,wire,data,id:job.id,timestamp:job.timestamp});
 // 对同一暂停任务逐项比较真实 ID/名称/负载/时间，不能只用 200 或空列表证明查询正确。
 if(searchJobs){for(const [suffix,includes] of [['',true],['?status=paused',true],['?status=waiting',true],['?status=paused,waiting',true],['?status=paused&status=waiting',true],['?status=waiting,waiting',true],['?status=completed',false],['?status=failed',false],['?status=delayed',false],['?status=active',false]]){const response=await request('queue-search-'+name+'-'+(suffix||'default'),'GET','/api/queues/'+queue+'/jobs'+suffix,200,undefined,undefined,{'x-api-key':queueKey.secret});assert.equal(response.body.filter(x=>x.id===job.id).length,includes?1:0);if(includes)assert.deepEqual(response.body.find(x=>x.id===job.id),job);}}
 control('remove',queue,{ids:[job.id]});createdJobs.splice(createdJobs.findIndex(x=>x.queue===queue&&x.id===job.id),1);}
 writeFileSync(resolve(output,'manual-wire-evidence.json'),JSON.stringify(verified,null,2));
 for(const [label,token,headers,status]of [['anonymous',undefined,{},401],['non-admin',actor.accessToken,{},403],['non-admin-key',undefined,{'x-api-key':userKey.secret},403],['wrong-scope',undefined,{'x-api-key':readKey.secret},403]])await request('manual-'+label,'POST','/api/jobs',status,{name:'tag-cleanup'},token,headers);
 for(const [label,body]of [['missing',{}],['empty',{name:''}],['wire-name',{name:'TagCleanup'}],['null',{name:null}],['wrong-type',{name:7}],['unknown',{name:'not-a-job'}]])await request('invalid-manual-'+label,'POST','/api/jobs',400,body,adminToken);
 if(searchJobs){
 // 只在已暂停的自有队列写入带本轮标识的协议夹具，验证真实排序、每状态 1001 上限与 delayed 数据。
 const fixtureQueue='integrityCheck',beforeSeed=control('snapshot',fixtureQueue);const seeded=control('seed',fixtureQueue,{jobs:[...Array.from({length:1005},(_,index)=>({name:'IntegrityDeleteReportType',data:{type:'missing_file',testRun:runID,index}})),...Array.from({length:3},(_,index)=>({name:'IntegrityDeleteReportType',data:{type:'untracked_file',testRun:runID,index},opts:{delay:3600000}}))]});const owned=seeded.jobs.filter(x=>x.data.testRun===runID);for(const job of owned)createdJobs.push({queue:fixtureQueue,id:job.id});assert.equal(owned.length,1008);assert(beforeSeed.jobs.every(x=>seeded.jobs.some(y=>y.id===x.id)));
 const wait=(await request('queue-search-pagination-cap','GET','/api/queues/'+fixtureQueue+'/jobs?status=waiting',200,undefined,adminToken)).body;assert.equal(wait.length,1001);assert.deepEqual(wait,owned.filter(x=>x.data.type==='missing_file').sort((a,b)=>Number(b.id)-Number(a.id)).slice(0,1001));
 const delayed=(await request('queue-search-real-delayed','GET','/api/queues/'+fixtureQueue+'/jobs?status=delayed',200,undefined,adminToken)).body;assert.deepEqual(delayed,owned.filter(x=>x.data.type==='untracked_file').sort((a,b)=>Number(b.id)-Number(a.id)));
 control('remove',fixtureQueue,{ids:owned.map(x=>x.id)});for(let index=createdJobs.length-1;index>=0;index--)if(createdJobs[index].queue===fixtureQueue&&owned.some(x=>x.id===createdJobs[index].id))createdJobs.splice(index,1);
 for(const [label,token,headers,status]of [['anonymous',undefined,{},401],['non-admin',actor.accessToken,{},403],['non-admin-key',undefined,{'x-api-key':userKey.secret},403],['wrong-scope',undefined,{'x-api-key':readKey.secret},403]])await request('queue-search-'+label,'GET','/api/queues/backgroundTask/jobs',status,undefined,token,headers);for(const query of ['?status=','?status=unknown','?status=wait','?status=paused,unknown','?status=paused,waiting&status=failed'])await request('invalid-queue-search-'+query,'GET','/api/queues/backgroundTask/jobs'+query,400,undefined,adminToken);await request('invalid-queue-name','GET','/api/queues/unknown/jobs',400,undefined,adminToken);protocolEvidence.push({kind:'Actual HTTP queue job search',allQueueNames:21,manualTasksCompared:15,statusQueriesPerTask:10,paginationCap1001:true,realDelayedJobs:3,pausedIncludesWaiting:true,exactJobDTOMatches:true,scope:'No queue control/progress/scheduler acceptance'});}
 const current=pauseReceipts.map(x=>({name:x.name,...control('snapshot',x.name)}));assert(current.every(x=>x.paused));writeFileSync(resolve(output,'queue-fixture-after.json'),JSON.stringify(current,null,2));restoreQueues();
 // 在恢复后的真实队列执行安全的 TagCleanup，用本轮 HTTP 创建的空标签证明原 worker 消费，而非只有 Redis 记录。
 const tag=(await request('manual-tag-fixture','POST','/api/tags',201,{name:'Manual worker cleanup'},actor.accessToken)).body;assert.equal(sql('SELECT count(*) FROM tag WHERE id='+uuid(tag.id)+' AND "userId"='+uuid(user.id)+';'),'1');await request('manual-tag-execute','POST','/api/jobs',204,{name:'tag-cleanup'},adminToken);const end=Date.now()+30000;while(sql('SELECT count(*) FROM tag WHERE id='+uuid(tag.id)+';')!=='0'){assert(Date.now()<end,'Original worker did not consume native manual TagCleanup');await new Promise(ok=>setTimeout(ok,100));}await request('manual-tag-gone','GET','/api/tags/'+tag.id,400,undefined,actor.accessToken);protocolEvidence.push({kind:'All 15 manual names -> actual original BullMQ queues and exact wire payloads',manualMappings:verified.length,metadataVersionPreserved:true,preExistingJobsPreserved:true,queuePausesRestored:true,onlyOwnedCapturedJobsRemoved:true,tagCleanupExecutedByOriginalWorker:true,scope:'Manual POST /jobs only. Pausing/inspection/removal are explicit isolated Redis fixtures, not queue API acceptance. Backup/integrity execution and scheduler/queue management/fault/client contracts remain open.'});
}catch(error){failure={message:error.message};}
finally{
 try{restoreQueues();for(const id of adminKeys){await request('cleanup-admin-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);}for(const user of users){await request('cleanup-user-worker','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);const end=Date.now()+30000;while(sql('SELECT count(*) FROM "user" WHERE id='+uuid(user.id)+';')!=='0'){assert(Date.now()<end,'Original worker user cleanup timed out');await new Promise(ok=>setTimeout(ok,200));}}cleanup={remainingAdminKeys:0,remainingUsers:0,queuePauseRestored:true,onlyOwnedJobsRemoved:true};}
 catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:searchJobs?'partial_queue_job_search_http_evidence':'partial_manual_job_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(x=>x.result==='passed').length,failed:records.filter(x=>x.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:searchJobs?'Actual queue job queries and manual task creation; queue control/progress/scheduler and failure recovery remain open':'Manual task creation with all wire mappings and actual TagCleanup terminal only; other queue/scheduler/manual execution/fault/client contracts remain open',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
