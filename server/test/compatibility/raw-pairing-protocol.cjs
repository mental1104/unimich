/** 在隔离 loopback 用真实 Node 生产者/任务账本和 Socket.IO Redis 报文观察原生 Go RAW 任务。 */
const assert=require('node:assert/strict'),fs=require('node:fs');
const {createRequire}=require('node:module'),{setTimeout:delay}=require('node:timers/promises');
const r=createRequire('/usr/src/app/server/package.json');
const {Queue}=r('bullmq'),Redis=r('ioredis'),{Pool}=r('pg'),{Kysely,PostgresDialect}=r('kysely');
const {AssetJobRepository}=r('./dist/repositories/asset-job.repository.js');
const parser=createRequire(r.resolve('@socket.io/redis-adapter'))('notepack.io');
const {reset}=require('/tmp/raw-pairing-fixture.cjs');

/** main 用独立订阅回读无参数/单用户通知，原生产者在每轮完成后按同一 jobId 再次入队。 */
async function main(){
 const url=new URL(process.env.UNIMICH_RAW_PAIR_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 assert.equal(r('bullmq/package.json').version,'6.4.0');
 const input=JSON.parse(fs.readFileSync('/tmp/raw-pairing-cases.json','utf8')).cases[0],schema=fs.readFileSync('/tmp/raw-pairing-schema.sql','utf8');
 const pool=new Pool({connectionString:url.toString()}),db=new Kysely({dialect:new PostgresDialect({pool})}),repo=new AssetJobRepository(db);
 const queue=new Queue('nikonPairing',{prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379},defaultJobOptions:{attempts:1,removeOnComplete:true,removeOnFail:false}});
 const subscriber=new Redis({host:'127.0.0.1',port:6379}),control=new Redis({host:'127.0.0.1',port:6379}),notifications=[];
 let subscriptionError;
 subscriber.on('pmessageBuffer',(_pattern,channel,raw)=>{try{const packet=parser.decode(raw);assert.equal(channel.toString(),'socket.io#/#'+input.ownerId+'#');assert.deepEqual(packet[1],{type:2,nsp:'/',data:['on_asset_stack_update']});assert.deepEqual(packet[2].rooms,[input.ownerId]);assert.deepEqual(packet[2].except,[]);notifications.push({event:packet[1].data,rooms:packet[2].rooms});}catch(error){subscriptionError=error;}});
 try{
  await reset(pool,schema,input);await subscriber.psubscribe('socket.io#/#*');
  // 完成订阅后才标记准备就绪；Go 消费者不会依赖猜测的启动 sleep。
  await control.set('unimich-raw-pair-test-ready','ready');
  for(let generation=1;generation<=2;generation++){
   await repo.queueAssetTasks('raw-pairing',[input.assetId]);
   await queue.add('AssetStackNikonPair',{assetId:input.assetId,ownerId:input.ownerId},{jobId:input.assetId});
   const deadline=Date.now()+15000;
   while(true){
    if(subscriptionError)throw subscriptionError;
    const row=(await pool.query('SELECT status,attempts,generation FROM public.fork_asset_task_status WHERE "assetId"=$1 AND "taskName"=\'raw-pairing\'',[input.assetId])).rows[0];
    if(row?.status==='completed'&&row.generation===generation&&row.attempts===generation&&notifications.length===1&&!await queue.getJob(input.assetId))break;
    assert(Date.now()<deadline,'Native raw pairing completion timed out');await delay(25);
   }
  }
  assert.equal(notifications.length,1,'No-op repeat sent an extra notification');
  const rows=(await pool.query('SELECT "stackId" FROM public.asset ORDER BY id')).rows;assert(rows[0].stackId&&rows[0].stackId===rows[1].stackId);
  const ledger=(await pool.query('SELECT status,attempts,generation FROM public.fork_asset_task_status WHERE "assetId"=$1',[input.assetId])).rows[0];
  console.log(JSON.stringify({phase:'raw-pair-protocol',notifications,ledger,sameStack:true,jobRemoved:true}));
 }finally{await subscriber.quit();await control.quit();await queue.close();await db.destroy();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
