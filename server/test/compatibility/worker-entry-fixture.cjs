/**
 * 作为独立客户端启动真实 Go worker 二进制，验证角色、队列、维护/恢复租约、错误与指标。
 * 仅接受显式专属 loopback 库；所有照片为关系夹具，不读取媒体，不启动原 TS worker。
 */
const assert=require('node:assert/strict'),fs=require('node:fs');
const {spawn,spawnSync,execFileSync}=require('node:child_process');
const {createRequire}=require('node:module'),{setTimeout:delay}=require('node:timers/promises');
const r=createRequire('/usr/src/app/server/package.json');
const {Queue}=r('bullmq'),Redis=r('ioredis'),{Pool}=r('pg'),{Kysely,PostgresDialect}=r('kysely');
const {AssetJobRepository}=r('./dist/repositories/asset-job.repository.js'),{StackRepository}=r('./dist/repositories/stack.repository.js');
const parser=createRequire(r.resolve('@socket.io/redis-adapter'))('notepack.io');
const {reset}=require('/tmp/raw-pairing-fixture.cjs');

/** until 以明确终态为依据有界等待，本轮测试失败绝不靠重启被测进程掩盖。 */
async function until(label,predicate){const deadline=Date.now()+12000;while(Date.now()<deadline){if(await predicate())return;await delay(25);}throw new Error('Timed out: '+label);}
/** ready 访问真实内部 readiness，连接拒绝按尚未就绪处理。 */
async function ready(){try{const response=await fetch('http://127.0.0.1:2284/readyz');return response.status===200;}catch{return false;}}
/** metrics 读取实际 jobs 导出值，不把日志中的 completed 当作指标。 */
async function metrics(){const response=await fetch('http://127.0.0.1:8082/metrics');assert(response.ok);const text=await response.text();return Object.fromEntries(text.split('\n').filter(line=>line.startsWith('immich_')).map(line=>{const[name,value]=line.trim().split(/\s+/);return[name,Number(value)]}));}
/** exclusiveLease 在同一专用会话上尝试并释放原后台独占锁，不把锁遗留回连接池。 */
async function exclusiveLease(pool){const connection=await pool.connect();try{const acquired=(await connection.query("SELECT pg_try_advisory_lock(hashtext('unimich_microservices_active')) AS acquired")).rows[0].acquired;if(acquired)await connection.query("SELECT pg_advisory_unlock(hashtext('unimich_microservices_active'))");return acquired;}finally{connection.release();}}

/** main 串行推进真实二进制与原生产者，每个阶段独立核验终态并在 finally 终止本轮子进程。 */
async function main(){
 const url=new URL(process.env.UNIMICH_RAW_PAIR_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const input=JSON.parse(fs.readFileSync('/tmp/raw-pairing-cases.json','utf8')).cases[0];
 const pool=new Pool({connectionString:url.toString(),max:4}),db=new Kysely({dialect:new PostgresDialect({pool})}),repo=new AssetJobRepository(db);
 const queue=new Queue('nikonPairing',{prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379},defaultJobOptions:{attempts:1,removeOnComplete:true,removeOnFail:false}});
 const unrelated=new Queue('backgroundTask',{prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379}});
 const subscriber=new Redis({host:'127.0.0.1',port:6379});const notifications=[];let subscriptionError,worker,exited,output='';
 try{
  await reset(pool,fs.readFileSync('/tmp/raw-pairing-schema.sql','utf8'),input);
  await pool.query('CREATE TABLE public.system_metadata(key varchar PRIMARY KEY,value jsonb NOT NULL); INSERT INTO public.system_metadata VALUES(\'maintenance-mode\',\'{"isMaintenanceMode":false}\'); CREATE TABLE public."user"(id uuid PRIMARY KEY,"isAdmin" boolean NOT NULL,"deletedAt" timestamptz)');
  await pool.query('INSERT INTO public."user" VALUES($1,true,NULL)',[input.ownerId]);
  const originalText=execFileSync(process.execPath,['/tmp/worker-metrics-original.cjs'],{encoding:'utf8',stdio:['ignore','pipe','pipe']});
  const originalMetrics=JSON.parse(originalText.trim().split('\n').find(line=>line.startsWith('{')&&line.includes('original_raw_job_metrics')));assert.equal(originalMetrics.rows.length,3);
  // 错误接管范围必须在创建网络服务/消费者之前失败，不接受默认部分运行。
  const rejected=spawnSync('/tmp/unimich-worker',[],{env:{...process.env,UNIMICH_WORKER_QUEUES:'backgroundTask'},encoding:'utf8',timeout:3000});assert.equal(rejected.status,1);assert.match(rejected.stderr,/migrated worker queue set/);
  subscriber.on('pmessageBuffer',(_pattern,channel,raw)=>{try{const packet=parser.decode(raw);assert.equal(channel.toString(),'socket.io#/#'+input.ownerId+'#');assert.deepEqual(packet[1].data,['on_asset_stack_update']);assert.deepEqual(packet[2].rooms,[input.ownerId]);notifications.push(packet[1].data);}catch(error){subscriptionError=error;}});
  await subscriber.psubscribe('socket.io#/#*');
  worker=spawn('/tmp/unimich-worker',[],{env:process.env,stdio:['ignore','pipe','pipe']});worker.stdout.on('data',data=>{output+=data});worker.stderr.on('data',data=>{output+=data});
  exited=new Promise((resolve,reject)=>{worker.once('error',reject);worker.once('close',(code,signal)=>resolve({code,signal}));});
  await until('worker readiness',ready);assert.equal(await exclusiveLease(pool),false,'Running worker failed to hold shared lease');
  const beforeProbe=(await queue.getWorkers()).length;assert.equal(beforeProbe,1,'Native worker discovery missing');
  execFileSync('/tmp/unimich-worker',['--healthcheck']);assert.equal((await queue.getWorkers()).length,beforeProbe,'Health probe created another consumer');
  let apiStarted=false;try{await fetch('http://127.0.0.1:2283/api/server/ping');apiStarted=true;}catch{}assert.equal(apiStarted,false,'Worker started API service');
  /** enqueue 调用原 Node 任务账本和原 jobId 规则，不用直接写 Redis 状态模拟完成。 */
  async function enqueue(assetId=input.assetId){await repo.queueAssetTasks('raw-pairing',[assetId]);await queue.add('AssetStackNikonPair',{assetId,ownerId:input.ownerId},{jobId:assetId});}
  /** completed 等待精确代次及原完成移除，拒绝用另一个任务的成功作为旁证。 */
  async function completed(generation){await until('completed generation '+generation,async()=>{if(subscriptionError)throw subscriptionError;const row=(await pool.query('SELECT status,attempts,generation FROM public.fork_asset_task_status WHERE "assetId"=$1 AND "taskName"=\'raw-pairing\'',[input.assetId])).rows[0];return row?.status==='completed'&&row.generation===generation&&row.attempts===generation&&!await queue.getJob(input.assetId);});}
  await enqueue();await completed(1);await until('owner stack notification',async()=>notifications.length===1);
  await enqueue();await completed(2);assert.equal(notifications.length,1);
  // 在另一个合成组上制造事务写入失败；原仓库直接执行给出确切 Node pg.message 参照。
  const failureId='20000000-0000-4000-8000-000000000003';
  await pool.query('INSERT INTO public.asset(id,"ownerId","originalFileName","originalPath") VALUES($1,$3,\'FAILURE.NEF\',\'/Synthetic/1970/FAILURE.NEF\'),($2,$3,\'FAILURE.JPG\',\'/Synthetic/1970/FAILURE.JPG\')',[failureId,'20000000-0000-4000-8000-000000000004',input.ownerId]);
  await pool.query('CREATE FUNCTION public.worker_entry_failure() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW."originalFileName" LIKE \'FAILURE%\' AND NEW."stackId" IS NOT NULL THEN RAISE EXCEPTION \'worker fixture assignment failure\'; END IF; RETURN NEW; END $$; CREATE TRIGGER worker_entry_failure BEFORE UPDATE OF "stackId" ON public.asset FOR EACH ROW EXECUTE FUNCTION public.worker_entry_failure()');
  let originalFailure;try{await new StackRepository(db).autoStackRawPair(failureId,input.ownerId);}catch(error){originalFailure=error.message;}assert.equal(originalFailure,'worker fixture assignment failure');
  await enqueue(failureId);await until('native failed job',async()=>await queue.getJobState(failureId)==='failed');
  const failed=await queue.getJob(failureId);assert.equal(failed.failedReason,originalFailure);assert.equal(failed.attemptsMade,1);
  const failedLedger=(await pool.query('SELECT status,"errorMessage" FROM public.fork_asset_task_status WHERE "assetId"=$1',[failureId])).rows[0];assert.equal(failedLedger.status,'failed');assert.equal(failedLedger.errorMessage,originalFailure);
  const metricValues=await metrics();for(const row of originalMetrics.rows){const[name,value]=row.trim().split(/\s+/);assert.equal(metricValues[name],Number(value),'Original metric mismatch: '+name);}
  await unrelated.add('SessionCleanup',{}, {jobId:'must-remain-unimplemented'});
  // 维护标志使消费者实际停止并释放共享租约；期间保持队列工作，不清空或错误确认。
  await pool.query('UPDATE public.system_metadata SET value=\'{"isMaintenanceMode":true}\' WHERE key=\'maintenance-mode\'');
  await until('maintenance pause',async()=>!await ready()&&await exclusiveLease(pool));
  await enqueue();await delay(1100);assert.equal(await queue.getJobState(input.assetId),'waiting');
  await pool.query('UPDATE public.system_metadata SET value=\'{"isMaintenanceMode":false}\' WHERE key=\'maintenance-mode\'');await until('maintenance resume',ready);await completed(3);
  const operation=await pool.connect();try{
   await operation.query('SELECT pg_advisory_lock(621)');await until('621 operation pause',async()=>!await ready()&&await exclusiveLease(pool));
   await enqueue();await delay(1100);assert.equal(await queue.getJobState(input.assetId),'waiting');
  }finally{await operation.query('SELECT pg_advisory_unlock(621)');operation.release();}
  await until('621 operation resume',ready);await completed(4);
  /** leasePID 读取原键上的真实共享租约，不用进程日志推测持锁或恢复。 */
  async function leasePID(){const rows=(await pool.query("SELECT l.pid FROM pg_locks l JOIN pg_stat_activity a ON a.pid=l.pid WHERE l.locktype='advisory' AND l.mode='ShareLock' AND l.objid=hashtext('unimich_microservices_active')::oid AND a.application_name='unimich-worker' AND l.granted")).rows;return rows[0]?.pid;}
  const oldPID=await leasePID();assert(oldPID);assert((await pool.query('SELECT pg_terminate_backend($1) AS stopped',[oldPID])).rows[0].stopped);
  await until('lease reconnect',async()=>{const pid=await leasePID();return pid&&pid!==oldPID&&await ready();});await enqueue();await completed(5);
  assert.equal(notifications.length,1);assert.equal(await unrelated.getJobState('must-remain-unimplemented'),'waiting');
  const finalMetrics=await metrics();assert.equal(finalMetrics['immich_jobs_asset_stack_nikon_pair_success_total{otel_scope_name="nestjs-otel"}'],5);assert.equal(finalMetrics['immich_jobs_asset_stack_nikon_pair_failed_total{otel_scope_name="nestjs-otel"}'],1);assert.equal(finalMetrics['immich_queues_nikon_pairing_active{otel_scope_name="nestjs-otel"}'],0);
  worker.kill('SIGTERM');const exit=await exited;assert.deepEqual(exit,{code:0,signal:null});worker=undefined;assert(await exclusiveLease(pool),'SIGTERM leaked worker lease');assert.equal((await queue.getWorkers()).length,0);
  const afterProbe=spawnSync('/tmp/unimich-worker',['--healthcheck'],{encoding:'utf8',timeout:3000});assert.equal(afterProbe.status,1);
  assert.match(output,/\| INFO\s+\|/);assert.match(output,/state=maintenance-paused/);assert.match(output,/Unable to run job handler/);
  console.log(JSON.stringify({kind:'native_worker_entry_fixture',originalMetrics,metricValues,finalMetrics,failedReason:failed.failedReason,notifications:notifications.length,maintenanceResume:true,operation621Resume:true,leaseReconnected:true,healthProbeNoConsumer:true,noAPI:true,unimplementedQueueUntouched:true,exit}));
  fs.writeFileSync('/tmp/worker-entry-process.log',output);
 }finally{
  fs.writeFileSync('/tmp/worker-entry-process.log',output);
  if(worker){worker.kill('SIGKILL');await exited.catch(()=>{});}
  await subscriber.quit();await unrelated.close();await queue.close();await db.destroy();
 }
}
main().catch(error=>{console.error(error);process.exitCode=1;});
