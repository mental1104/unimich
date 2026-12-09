/** 在本轮私有 Valkey 入队/独立核验六个后台任务；业务为明确边界，不操作真实媒体。 */
const assert=require('node:assert/strict'),{createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
/** main 只在隔离标志和专属 loopback PG URL 验证后创建原 BullMQ Queue，避免构造时写入外部服务。 */
async function main(){
 const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(process.env.UNIMICH_WORKER_BACKGROUND_TEST,'isolated');assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const {Queue}=r('bullmq'),queue=new Queue('backgroundTask',{connection:{host:'127.0.0.1',port:6379},prefix:'immich_bull'});
 const definitions=[['known-success','TagCleanup','completed'],['known-failed-status','VersionCheck','completed'],['known-void','MemoryGenerate','completed'],['known-exception','SessionCleanup','completed'],['unknown-job','FutureJob','failed'],['wrong-queue-job','DatabaseBackup','failed']];
 try{if(process.argv[2]==='seed'){
  assert.equal(await queue.count(),0);for(const[id,name]of definitions)await queue.add(name,{fixture:true},{jobId:id,attempts:3,removeOnComplete:false,removeOnFail:false});
  console.log(JSON.stringify({kind:'worker_background_queue_seed',tasks:definitions.length}));
 }else{assert.equal(process.argv[2],'verify');for(const[id,name,state]of definitions){const job=await queue.getJob(id);assert(job);assert.equal(job.name,name);assert.deepEqual(job.data,{fixture:true});assert.equal(await job.getState(),state);assert.equal(job.attemptsMade,1);if(state==='failed')assert.equal(job.failedReason,'unsupported background worker job: '+name);else assert.equal(job.returnvalue,null);}
  assert.equal(await queue.getWaitingCount(),0);assert.equal(await queue.getDelayedCount(),0);assert.equal(await queue.getActiveCount(),0);
  console.log(JSON.stringify({kind:'worker_background_queue_independent_check',tasks:6,completed:4,failedUnknown:2,attemptsEach:1,mediaTouched:false,fullQueueAcceptance:false}));
 }}finally{await queue.close();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
