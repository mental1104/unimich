/** 冻结原 UserService/UserRepository/JobRepository，在专属 PostgreSQL/Valkey 比较 UserDeleteCheck。 */
const assert=require('node:assert/strict'),fs=require('node:fs');
const {createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {Pool}=r('pg'),{Kysely}=r('kysely'),{PostgresJSDialect}=r('kysely-postgres-js'),postgres=r('postgres'),{Queue}=r('bullmq'),{getQueueToken}=r('@nestjs/bullmq'),{DateTime,Settings}=r('luxon');
const {UserService}=r('./dist/services/user.service.js'),{UserRepository}=r('./dist/repositories/user.repository.js'),{JobRepository}=r('./dist/repositories/job.repository.js');
const NativeDate=Date;let fixed=0;
/** FixtureDate 固定 ESM/CJS 同用的全局时钟；args 非空保留数据库日期解析。 */
class FixtureDate extends NativeDate{constructor(...args){if(args.length)super(...args);else super(fixed);}static now(){return fixed;}}
let queue;
/** jobs 独立读取真实等待队列；原 id 之外不得生成 force、删除磁盘参数或自定义去重 ID。 */
async function jobs(){const rows=await queue.getJobs(['waiting'],0,-1,true);for(const job of rows){assert.match(job.id,/^[0-9]+$/);assert.deepEqual(Object.keys(job.data),['id']);}return rows.map(job=>({name:job.name,data:job.data,attempts:job.opts.attempts,removeOnComplete:job.opts.removeOnComplete,removeOnFail:job.opts.removeOnFail??false}));}
/** userHash 回读用户表有序摘要，确认生成任务没有更改任何用户字段。 */
async function userHash(pool){return(await pool.query('SELECT md5(COALESCE(jsonb_agg(to_jsonb(u) ORDER BY id)::text,\'\')) AS value FROM "user" u')).rows[0].value;}
/** main 的 original/prepare/check 分别执行原服务、准备 Go 场景、独立核验 Go 真实入队；所有客户端最终关闭。 */
async function main(){
 const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 assert.equal(process.env.UNIMICH_WORKER_USER_CHECK_TEST,'isolated');assert.equal(r('bullmq/package.json').version,'6.4.0');
 // 通过隔离守卫后才创建有连接副作用的队列，绝不先连接宿主 localhost。
 queue=new Queue('backgroundTask',{prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379},defaultJobOptions:{attempts:1,removeOnComplete:true,removeOnFail:false}});
 const pool=new Pool({connectionString:url.toString(),max:1}),db=new Kysely({dialect:new PostgresJSDialect({postgres:postgres(url.toString(),{max:1,connect_timeout:3})})});
 try{
  const action=process.argv[2]||'original';
  if(action!=='original'){
   const reference=JSON.parse(fs.readFileSync('/tmp/worker-user-check-original.json','utf8')),index=Number(process.argv[3]);assert(Number.isInteger(index)&&index>=0&&index<reference.cases.length);
   const fixture=reference.cases[index];
   if(action==='prepare'){await queue.obliterate({force:true});await pool.query(fixture.setup);console.log(JSON.stringify({phase:'prepare',index}));return;}
   assert.equal(action,'check');assert.deepEqual(await jobs(),fixture.steps.at(-1).jobs);assert.equal(await userHash(pool),fixture.userHash);
   console.log(JSON.stringify({phase:'independent-node-check',index,name:fixture.name,jobs:fixture.steps.at(-1).jobs.length,usersUnchanged:true}));return;
  }
  const definitions=[{name:'default',defaults:true},{name:'one-day',days:1},{name:'thirty-days',days:30},{name:'spring',zone:'America/New_York',now:'2026-03-14T12:00:00Z'},{name:'autumn',zone:'America/New_York',now:'2026-11-07T12:00:00Z'},{name:'spring-gap',zone:'America/New_York',now:'2026-03-15T06:30:00Z'},{name:'autumn-fold',zone:'America/New_York',now:'2026-11-08T06:30:00Z'},{name:'empty',empty:true},{name:'all-in-one-batch',additional:1001},{name:'config-change',changeConfig:true},{name:'query-error',queryError:true},{name:'enqueue-error',enqueueError:true}];
  const cases=[];
  for(const fixture of definitions){
   const zone=fixture.zone||'UTC',now=fixture.now||'2026-12-08T12:00:00.123Z',instant=DateTime.fromISO(now,{zone});process.env.TZ=zone;Settings.defaultZone=zone;fixed=instant.toMillis();Settings.now=()=>fixed;global.Date=FixtureDate;
   const days=fixture.days??7,cutoff=instant.minus({days}).toISO();
   const setup=`DROP TABLE IF EXISTS "user",system_metadata CASCADE;CREATE TABLE system_metadata(key text PRIMARY KEY,value jsonb NOT NULL);CREATE TABLE "user"(id uuid PRIMARY KEY,"deletedAt" timestamptz,status text,"isAdmin" boolean);
INSERT INTO "user" SELECT ('20000000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid,d,s,a FROM (VALUES(1,'${cutoff}'::timestamptz-interval '1 microsecond','deleted',false),(2,'${cutoff}'::timestamptz,'deleted',false),(3,'${cutoff}'::timestamptz+interval '1 microsecond','deleted',false),(4,NULL::timestamptz,'deleted',true),(5,'${now}'::timestamptz+interval '1 day','deleted',false),(6,'-infinity'::timestamptz,'active',true),(7,'infinity'::timestamptz,'deleted',false),(8,'${cutoff}'::timestamptz-interval '1 day',NULL::text,false))v(n,d,s,a);
${fixture.additional?`INSERT INTO "user" SELECT ('20000000-0000-4000-8000-'||lpad((n+100)::text,12,'0'))::uuid,'${cutoff}'::timestamptz-interval '1 day','deleted',false FROM generate_series(1,${fixture.additional})n;`:''}
${fixture.empty?'DELETE FROM "user";':''}`;
   await queue.obliterate({force:true});await pool.query(setup);const hash=await userHash(pool),steps=[];
   for(let iteration=0;iteration<2;iteration++){
    const currentDays=fixture.changeConfig&&iteration===1?1:days,config=fixture.defaults?{}:{user:{deleteDelay:currentDays}};
    const originalRepo=Object.create(JobRepository.prototype);Object.defineProperty(originalRepo,'handlers',{value:{UserDelete:{queueName:'backgroundTask'}}});Object.defineProperty(originalRepo,'moduleRef',{value:{get(token){assert.equal(token,getQueueToken('backgroundTask'));return queue;}}});
    const batches=[];let configReads=0;
    const producer={async queueAll(items){batches.push(items.length);if(fixture.enqueueError)throw new Error('user check fixture enqueue failure');return originalRepo.queueAll(items);}};
    const service=Object.create(UserService.prototype);Object.defineProperty(service,'jobRepository',{value:producer});Object.defineProperty(service,'userRepository',{value:new UserRepository(db)});
    Object.defineProperty(service,'getConfig',{value:async options=>{assert.deepEqual(options,{withCache:false});configReads++;return {user:{deleteDelay:currentDays}};}});
    if(fixture.queryError)await pool.query(`CREATE OR REPLACE FUNCTION fixture_user_read_fail() RETURNS uuid LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'user check fixture query failure'; END $$; ALTER TABLE "user" RENAME TO user_hidden; CREATE VIEW "user" AS SELECT fixture_user_read_fail() AS id, now()-interval '100 years' AS "deletedAt";`);
    let outcome='',error='';try{outcome=await service.handleUserDeleteCheck();}catch(cause){error=cause.message;}finally{if(fixture.queryError)await pool.query('DROP VIEW "user"; ALTER TABLE user_hidden RENAME TO "user"');}
    assert.equal(error,fixture.queryError?'user check fixture query failure':fixture.enqueueError?'user check fixture enqueue failure':'');
    assert.equal(await userHash(pool),hash);steps.push({config,configReads,batches,outcome,error,jobs:await jobs()});
   }
   if(fixture.name==='default')assert.deepEqual(steps[0].jobs.map(job=>job.data.id),[1,6,8].map(n=>'20000000-0000-4000-8000-'+String(n).padStart(12,'0')));
   cases.push({...fixture,zone,now,setup,userHash:hash,steps});
  }
  fs.writeFileSync('/tmp/worker-user-check-original.json',JSON.stringify({kind:'original_worker_user_check',cases}));console.log(JSON.stringify({kind:'original_worker_user_check',cases:cases.length,steps:cases.length*2}));
 }finally{global.Date=NativeDate;await queue.close();await db.destroy();await pool.end();}
}
main().catch(async error=>{console.error(error);if(queue)await queue.close().catch(()=>{});process.exitCode=1;});
