/** 冻结原资产/回收站服务和 JobRepository，独立核对筛选、批次及真实 BullMQ 6.4 删除任务。 */
const assert=require('node:assert/strict'),fs=require('node:fs');
const {createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {Pool}=r('pg'),{Kysely}=r('kysely'),{PostgresJSDialect}=r('kysely-postgres-js'),postgres=r('postgres'),{Queue}=r('bullmq'),{getQueueToken}=r('@nestjs/bullmq'),{DateTime,Settings}=r('luxon');
const {AssetService}=r('./dist/services/asset.service.js'),{TrashService}=r('./dist/services/trash.service.js'),{AssetJobRepository}=r('./dist/repositories/asset-job.repository.js'),{TrashRepository}=r('./dist/repositories/trash.repository.js'),{JobRepository}=r('./dist/repositories/job.repository.js'),{LoggingRepository}=r('./dist/repositories/logging.repository.js');
const NativeDate=Date;let fixed=0;
/** FixtureDate 同时固定 CJS/ESM Luxon 使用的全局时钟；带参构造保留数据库日期解析。 */
class FixtureDate extends NativeDate{constructor(...args){if(args.length)super(...args);else super(fixed);}static now(){return fixed;}}
let queue;
/** jobs 独立读取真实等待任务，补全省略的默认 false，不以生产者返回值冒充已入队。 */
async function jobs(){const rows=await queue.getJobs(['waiting'],0,-1,true);assert(new Set(rows.map(job=>job.id)).size===rows.length);for(const job of rows)assert.match(job.id,/^[0-9]+$/);return rows.map(job=>({name:job.name,data:job.data,attempts:job.opts.attempts,removeOnComplete:job.opts.removeOnComplete,removeOnFail:job.opts.removeOnFail??false}));}
/** assetHash 仅对专属合成表生成有序摘要，验证任务生成没有修改业务资产。 */
async function assetHash(pool){return(await pool.query("SELECT md5(COALESCE(jsonb_agg(to_jsonb(a) ORDER BY id)::text,'')) AS value FROM asset a")).rows[0].value;}
/** referenceIndex 从驱动参数读取有限整数，不接受自由 SQL 或生产队列名称。 */
function referenceIndex(reference){const index=Number(process.argv[3]);assert(Number.isInteger(index)&&index>=0&&index<reference.cases.length);return index;}
/** main 只操作 loopback 专属库/Valkey，original 生成参照，prepare/check 分别隔离和回读 Go 真实任务。 */
async function main(){
 const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 assert.equal(process.env.UNIMICH_WORKER_TRASH_PROTOCOL_TEST,'isolated','Explicit isolated fixture marker required');
 // 守卫通过后才构造有连接副作用的队列；误在宿主运行时不得先写入其 localhost Redis 元数据。
 queue=new Queue('backgroundTask',{prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379},defaultJobOptions:{attempts:1,removeOnComplete:true,removeOnFail:false}});
 const pool=new Pool({connectionString:url.toString(),max:1}),db=new Kysely({dialect:new PostgresJSDialect({postgres:postgres(url.toString(),{max:1,connect_timeout:3})})});
 try{
  const action=process.argv[2]||'original';
  if(action!=='original'){
   const reference=JSON.parse(fs.readFileSync('/tmp/worker-trash-original.json','utf8')),index=referenceIndex(reference),fixture=reference.cases[index];
   if(action==='prepare'){await queue.obliterate({force:true});await pool.query(fixture.setup);console.log(JSON.stringify({phase:'prepare',index}));return;}
   assert.equal(action,'check');assert.deepEqual(await jobs(),fixture.steps.at(-1).jobs);assert.equal(await assetHash(pool),fixture.assetHash);
   console.log(JSON.stringify({phase:'independent-node-check',index,name:fixture.name,jobs:fixture.steps.at(-1).jobs.length,assetUnchanged:true}));return;
  }
  const definitions=[
   {name:'check-default',job:'AssetDeleteCheck',defaults:true},
   {name:'check-disabled',job:'AssetDeleteCheck',enabled:false},
   {name:'check-zero',job:'AssetDeleteCheck',days:0},
   {name:'check-spring',job:'AssetDeleteCheck',zone:'America/New_York',now:'2026-03-20T12:00:00Z'},
   {name:'check-autumn',job:'AssetDeleteCheck',zone:'America/New_York',now:'2026-11-10T12:00:00Z'},
   {name:'check-empty',job:'AssetDeleteCheck',empty:true},
   {name:'check-1000',job:'AssetDeleteCheck',additional:995},
   {name:'check-1001',job:'AssetDeleteCheck',additional:996},
   {name:'check-2001',job:'AssetDeleteCheck',additional:1996},
   {name:'empty-basic',job:'AssetEmptyTrash'},
   {name:'empty-1001',job:'AssetEmptyTrash',additional:998},
   {name:'empty-empty',job:'AssetEmptyTrash',empty:true},
   {name:'check-enqueue-failure',job:'AssetDeleteCheck',additional:1996,failBatch:2},
   {name:'check-config-change',job:'AssetDeleteCheck',changeConfig:true},
  ];
  const cases=[];
  for(const fixture of definitions){
   const zone=fixture.zone||'UTC',now=fixture.now||'2026-12-08T12:00:00Z',instant=DateTime.fromISO(now,{zone});process.env.TZ=zone;Settings.defaultZone=zone;fixed=instant.toMillis();Settings.now=()=>fixed;global.Date=FixtureDate;
   const initial={enabled:fixture.enabled??true,days:fixture.days??30},cutoff=instant.minus({days:initial.enabled?initial.days:0}).toISO();
   const setup=`DROP TABLE IF EXISTS asset,system_metadata CASCADE;CREATE TABLE system_metadata(key text PRIMARY KEY,value jsonb NOT NULL);CREATE TABLE asset(id uuid PRIMARY KEY,"deletedAt" timestamptz,status text NOT NULL,"ownerId" uuid,"isOffline" boolean DEFAULT false);
INSERT INTO asset SELECT ('10000000-0000-4000-8000-'||lpad(id::text,12,'0'))::uuid,d,s,'20000000-0000-4000-8000-000000000001'::uuid,false FROM (VALUES(1,'${cutoff}'::timestamptz-interval '1 microsecond','active'),(2,'${cutoff}'::timestamptz,'trashed'),(3,'${cutoff}'::timestamptz+interval '1 microsecond','deleted'),(4,NULL::timestamptz,'deleted'),(5,'${now}'::timestamptz+interval '1 day','active'),(6,'${now}'::timestamptz-interval '90 days','deleted'),(7,'${cutoff}'::timestamptz-interval '1 day','active'),(8,'${cutoff}'::timestamptz-interval '1 day','trashed')) v(id,d,s);
UPDATE asset SET "ownerId"='20000000-0000-4000-8000-000000000002',"isOffline"=true WHERE id='10000000-0000-4000-8000-000000000008';
${fixture.additional?`INSERT INTO asset SELECT ('10000000-0000-4000-8000-'||lpad((n+100)::text,12,'0'))::uuid,'${cutoff}'::timestamptz-interval '1 day','deleted','20000000-0000-4000-8000-000000000001',false FROM generate_series(1,${fixture.additional}) n;`:''}
${fixture.empty?'DELETE FROM asset;':''}`;
   await queue.obliterate({force:true});await pool.query(setup);const hash=await assetHash(pool),steps=[];
   for(let iteration=0;iteration<2;iteration++){
    const policy=fixture.changeConfig&&iteration===1?{enabled:false,days:30}:initial,config=fixture.defaults?{}:{trash:policy};
    const originalRepo=Object.create(JobRepository.prototype);Object.defineProperty(originalRepo,'handlers',{value:{AssetDelete:{queueName:'backgroundTask'}}});Object.defineProperty(originalRepo,'moduleRef',{value:{get(token){assert.equal(token,getQueueToken('backgroundTask'));return queue;}}});
    const batches=[];let configReads=0;
    const producer={async queueAll(items){batches.push(items.length);if(fixture.failBatch===batches.length)throw new Error('trash fixture enqueue failure');return originalRepo.queueAll(items);}};
    const service=Object.create((fixture.job==='AssetDeleteCheck'?AssetService:TrashService).prototype);Object.defineProperty(service,'logger',{value:new LoggingRepository(undefined,undefined)});Object.defineProperty(service,'jobRepository',{value:producer});
    Object.defineProperty(service,'assetJobRepository',{value:new AssetJobRepository(db)});Object.defineProperty(service,'trashRepository',{value:new TrashRepository(db)});
    Object.defineProperty(service,'getConfig',{value:async options=>{assert.deepEqual(options,{withCache:false});configReads++;return {trash:policy};}});
    let outcome='',error='';try{outcome=fixture.job==='AssetDeleteCheck'?await service.handleAssetDeletionCheck():await service.handleEmptyTrash();}catch(cause){error=cause.message;}
    assert.equal(error,fixture.failBatch?'trash fixture enqueue failure':'','Unexpected original service failure');
    assert.equal(await assetHash(pool),hash);steps.push({config,configReads,batches,outcome,error,jobs:await jobs()});
   }
   if(fixture.name==='check-default')assert.deepEqual(steps[0].jobs.map(job=>job.data.id),[1,2,6,7,8].map(n=>'10000000-0000-4000-8000-'+String(n).padStart(12,'0')));
   if(fixture.name==='empty-basic')assert.deepEqual(steps[0].jobs.map(job=>job.data.id),[3,4,6].map(n=>'10000000-0000-4000-8000-'+String(n).padStart(12,'0')));
   cases.push({...fixture,zone,now,setup,assetHash:hash,steps});
  }
  fs.writeFileSync('/tmp/worker-trash-original.json',JSON.stringify({kind:'original_worker_trash',cases}));console.log(JSON.stringify({kind:'original_worker_trash',cases:cases.length,steps:cases.length*2}));
 }finally{global.Date=NativeDate;await queue.close();await db.destroy();await pool.end();}
}
main().catch(async error=>{console.error(error);if(queue)await queue.close().catch(()=>{});process.exitCode=1;});
