/** 冻结 Node 原仓库/服务在专属数据库上产生维护任务参考；只使用合成通知/用户/资产关系，不访问媒体。 */
const assert=require('node:assert/strict'),fs=require('node:fs');
const {createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {Pool}=r('pg'),{Kysely,PostgresDialect}=r('kysely'),{DateTime,Settings}=r('luxon');
const {NotificationRepository}=r('./dist/repositories/notification.repository.js'),{UserRepository}=r('./dist/repositories/user.repository.js');
const {NotificationService}=r('./dist/services/notification.service.js'),{UserService}=r('./dist/services/user.service.js');
const {AuthChallengeRepository}=r('./dist/repositories/auth-challenge.repository.js'),{TagRepository}=r('./dist/repositories/tag.repository.js'),{MemoryRepository}=r('./dist/repositories/memory.repository.js');
const {PasskeyService}=r('./dist/services/passkey.service.js'),{TagService}=r('./dist/services/tag.service.js'),{MemoryService}=r('./dist/services/memory.service.js');
const {LoggingRepository}=r('./dist/repositories/logging.repository.js');
const NativeDate=Date;
let fixed=0;
/** FixtureDate 固定应用 new Date()/Date.now()；带参构造保留驱动的日期解析行为。 */
class FixtureDate extends NativeDate{
 constructor(...args){if(args.length)super(...args);else super(fixed);}
 static now(){return fixed;}
}
/** snapshot 独立读取数据库终态，bigint 作为十进制字符串保留精度，时间统一 ISO。 */
async function snapshot(pool){return {
 notifications:(await pool.query('SELECT id FROM notification ORDER BY id')).rows.map(row=>row.id),
 challenges:(await pool.query('SELECT id FROM auth_challenge ORDER BY id')).rows.map(row=>row.id),
 tags:(await pool.query('SELECT id FROM tag ORDER BY id')).rows.map(row=>row.id),
 closures:(await pool.query('SELECT id_ancestor,id_descendant FROM tag_closure ORDER BY id_ancestor,id_descendant')).rows.map(row=>[row.id_ancestor,row.id_descendant]),
 memories:(await pool.query('SELECT id FROM memory ORDER BY id')).rows.map(row=>row.id),
 memoryAssets:(await pool.query('SELECT "memoriesId","assetId" FROM memory_asset ORDER BY "memoriesId","assetId"')).rows.map(row=>[row.memoriesId,row.assetId]),
 users:(await pool.query('SELECT id,"quotaUsageInBytes"::text AS usage,"updatedAt" FROM "user" ORDER BY id')).rows.map(row=>({id:row.id,usage:row.usage,updatedAt:row.updatedAt.toISOString()}))};}
/** main 在 loopback 专属测试库串行执行真实原方法，记录结果和可重放建表数据；finally 回收连接。 */
async function main(){
 const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const pool=new Pool({connectionString:url.toString()}),db=new Kysely({dialect:new PostgresDialect({pool})});
 const notifications=Object.create(NotificationService.prototype),users=Object.create(UserService.prototype);
 Object.defineProperty(notifications,'notificationRepository',{value:new NotificationRepository(db)});Object.defineProperty(users,'userRepository',{value:new UserRepository(db)});
 const passkeys=Object.create(PasskeyService.prototype),tags=Object.create(TagService.prototype),memories=Object.create(MemoryService.prototype);
 Object.defineProperty(passkeys,'logger',{value:new LoggingRepository(undefined,undefined)});
 Object.defineProperty(passkeys,'authChallengeRepository',{value:new AuthChallengeRepository(db)});Object.defineProperty(tags,'tagRepository',{value:new TagRepository(db,new LoggingRepository(undefined,undefined))});Object.defineProperty(memories,'memoryRepository',{value:new MemoryRepository(db)});
 const cases=[];
 try{
  for(const [zone,date]of [['UTC','2026-12-08T12:00:00'],['America/New_York','2026-03-10T12:00:00'],['America/New_York','2026-11-03T12:00:00']]){
   process.env.TZ=zone;Settings.defaultZone=zone;fixed=DateTime.fromISO(date,{zone}).toMillis();Settings.now=()=>fixed;global.Date=FixtureDate;
   for(const failure of ['none','notification','usage','auth','tag','memory-links','memory']){
    const now=DateTime.fromMillis(fixed),d3=now.minus({days:3}).toISO(),d2=now.minus({days:2}).toISO(),d15=now.minus({days:15}).toISO(),d30=now.minus({days:30}).toISO();
    // 所有 SQL 字面值来自固定测试日期/枚举；没有用户输入、生产连接或真实用户标识。
    const setup=`DROP TABLE IF EXISTS notification,asset_exif,asset,"user",auth_challenge,tag,tag_asset,tag_closure,memory,memory_asset CASCADE;
CREATE TABLE notification(id integer PRIMARY KEY,"deletedAt" timestamptz,"readAt" timestamptz,"createdAt" timestamptz NOT NULL);
CREATE TABLE "user"(id uuid PRIMARY KEY,"deletedAt" timestamptz,"quotaUsageInBytes" bigint NOT NULL,"updatedAt" timestamptz NOT NULL);
CREATE TABLE asset(id integer PRIMARY KEY,"ownerId" uuid NOT NULL,"libraryId" uuid,visibility text NOT NULL DEFAULT 'timeline',"deletedAt" timestamptz,"isOffline" boolean NOT NULL DEFAULT false);
CREATE TABLE asset_exif("assetId" integer PRIMARY KEY,"fileSizeInByte" bigint);
INSERT INTO notification SELECT id,d,r,c FROM (VALUES
(1,'${d3}'::timestamptz-interval '1 microsecond',NULL::timestamptz,'${d2}'::timestamptz),
(2,'${d3}'::timestamptz,NULL,'${d2}'::timestamptz),
(3,'${d3}'::timestamptz+interval '1 microsecond',NULL,'${d2}'::timestamptz),
(4,NULL,'${d2}'::timestamptz+interval '1 microsecond','${d15}'::timestamptz-interval '1 microsecond'),
(5,NULL,'${d2}'::timestamptz,'${d30}'::timestamptz),
(6,NULL,'${d2}'::timestamptz-interval '1 microsecond','${d30}'::timestamptz),
(7,NULL,'${d2}'::timestamptz+interval '1 day','${d15}'::timestamptz),
(8,NULL,NULL,'${d30}'::timestamptz-interval '1 microsecond'),
(9,NULL,NULL,'${d30}'::timestamptz),
(10,'${d2}'::timestamptz,'${d2}'::timestamptz+interval '1 day','${d30}'::timestamptz),
(11,NULL,'${now.toISO()}'::timestamptz+interval '1 day','${d30}'::timestamptz),
(12,NULL,'${d2}'::timestamptz+interval '1 day','${now.toISO()}'::timestamptz+interval '1 day'),
(13,'${d3}'::timestamptz-interval '1 day',NULL,'${d30}'::timestamptz),
(14,NULL,'${d2}'::timestamptz+interval '1 day','${d15}'::timestamptz-interval '1 microsecond'),
(15,'${d3}'::timestamptz-interval '1 microsecond',NULL,'${now.toISO()}'::timestamptz+interval '1 day'),
(16,NULL,NULL,'${now.toISO()}'::timestamptz)) AS v(id,d,r,c);
INSERT INTO "user" SELECT ('aaaaaaaa-aaaa-4aaa-8aaa-'||lpad(id::text,12,'0'))::uuid,CASE WHEN id=3 THEN '2000-01-01'::timestamptz END,777,'2000-01-01' FROM generate_series(1,4) AS id;
INSERT INTO asset(id,"ownerId","libraryId") SELECT id,('aaaaaaaa-aaaa-4aaa-8aaa-'||lpad(owner::text,12,'0'))::uuid,CASE WHEN id=4 THEN 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb'::uuid END FROM (VALUES(1,1),(2,1),(3,1),(4,1),(5,3),(6,1),(7,4)) AS v(id,owner);
UPDATE asset SET visibility='archive',"deletedAt"='2000-01-01',"isOffline"=true WHERE id=6;
INSERT INTO asset_exif VALUES(1,10),(2,NULL),(4,999999),(5,123),(6,9007199254740993),(7,-3);
CREATE TABLE auth_challenge(id integer PRIMARY KEY,"expiresAt" timestamptz NOT NULL);
INSERT INTO auth_challenge VALUES(1,'${now.toISO()}'::timestamptz-interval '1 microsecond'),(2,'${now.toISO()}'),(3,'${now.toISO()}'::timestamptz+interval '1 microsecond'),(4,'${now.toISO()}'::timestamptz+interval '1 day');
CREATE TABLE tag(id integer PRIMARY KEY,"parentId" integer REFERENCES tag(id) ON DELETE CASCADE);
CREATE TABLE tag_closure(id_ancestor integer REFERENCES tag(id) ON DELETE CASCADE,id_descendant integer REFERENCES tag(id) ON DELETE CASCADE,PRIMARY KEY(id_ancestor,id_descendant));
CREATE TABLE tag_asset("tagId" integer REFERENCES tag(id) ON DELETE CASCADE,"assetId" integer REFERENCES asset(id) ON DELETE CASCADE,PRIMARY KEY("tagId","assetId"));
INSERT INTO tag VALUES(1,NULL),(2,1),(3,2),(4,1),(5,NULL),(6,5),(7,NULL);
INSERT INTO tag_closure VALUES(1,1),(2,2),(3,3),(4,4),(5,5),(6,6),(7,7),(1,2),(1,3),(2,3),(1,4),(5,6);
INSERT INTO tag_asset VALUES(3,1),(7,4);
CREATE TABLE memory(id integer PRIMARY KEY,"createdAt" timestamptz NOT NULL,"isSaved" boolean NOT NULL,"deletedAt" timestamptz);
CREATE TABLE memory_asset("memoriesId" integer REFERENCES memory(id) ON DELETE CASCADE,"assetId" integer REFERENCES asset(id) ON DELETE CASCADE,PRIMARY KEY("memoriesId","assetId"));
INSERT INTO memory VALUES(1,'${d30}'::timestamptz-interval '1 microsecond',false,NULL),(2,'${d30}',false,NULL),(3,'${d30}'::timestamptz-interval '1 day',true,NULL),(4,'${now.toISO()}',false,NULL),(5,'${d30}'::timestamptz-interval '1 day',false,'2000-01-01');
INSERT INTO memory_asset VALUES(1,1),(1,6),(2,1),(2,6),(3,1),(3,6),(4,1),(4,4),(5,1);
DROP FUNCTION IF EXISTS worker_maintenance_failure() CASCADE;
${failure==='none'?'':`CREATE FUNCTION worker_maintenance_failure() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'maintenance fixture ${failure} failure'; END $$;
CREATE TRIGGER worker_maintenance_failure BEFORE ${{notification:'DELETE ON notification',usage:'UPDATE ON "user"',auth:'DELETE ON auth_challenge',tag:'DELETE ON tag','memory-links':'DELETE ON memory_asset',memory:'DELETE ON memory'}[failure]} FOR EACH ROW EXECUTE FUNCTION worker_maintenance_failure();`}`;
    await pool.query(setup);const steps=[];
    for(const name of ['NotificationsCleanup','UserSyncUsage','AuthChallengeCleanup','TagCleanup','MemoryCleanup','NotificationsCleanup','UserSyncUsage','AuthChallengeCleanup','TagCleanup','MemoryCleanup']){
     let outcome='',error='';try{
      let value;
      switch(name){case 'NotificationsCleanup':value=await notifications.onNotificationsCleanup();break;case 'UserSyncUsage':value=await users.handleUserSyncUsage();break;case 'AuthChallengeCleanup':value=await passkeys.handleCleanup();break;case 'TagCleanup':value=await tags.handleTagCleanup();break;case 'MemoryCleanup':value=await memories.onMemoriesCleanup();break;}
      outcome=value??'';
     }catch(cause){error=cause.message;}
     steps.push({name,outcome,error,state:await snapshot(pool)});
    }
    if(failure==='none'){
     assert.deepEqual(steps[0].state.notifications,[2,3,5,6,7,8,9,12,16],'Original notification boundary behavior changed');
     assert.deepEqual(steps[1].state.users.map(user=>user.usage),['9007199254741003','0','777','-3'],'Original usage/null/external/deleted behavior changed');
     assert.deepEqual(steps[2].state.challenges,[3,4],'Original auth expiry boundary changed');
     assert.deepEqual(steps[3].state.tags,[1,2,3,7],'Original ancestor/descendant retention changed');
     assert.deepEqual(steps[4].state.memories,[2,3,4],'Original memory saved/expiry boundary changed');
     assert.deepEqual(steps[4].state.memoryAssets,[[2,1],[3,1],[4,1],[4,4]],'Original memory visibility/cascade changed');
    }
    cases.push({name:zone+'/'+date+'/'+failure,zone,now:new NativeDate(fixed).toISOString(),setup,steps});
   }
  }
  fs.writeFileSync('/tmp/worker-maintenance-original.json',JSON.stringify({kind:'original_worker_maintenance',cases}));
  console.log(JSON.stringify({kind:'original_worker_maintenance',cases:cases.length,steps:cases.reduce((n,item)=>n+item.steps.length,0)}));
 }finally{global.Date=NativeDate;Settings.now=()=>NativeDate.now();await db.destroy();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
