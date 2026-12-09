/** 冻结原 MemoryService/各仓储，在专属 PG 生成合成记忆参考；不启动 worker 或访问媒体。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),{createRequire}=require('node:module');
// lodash 在模块加载时捕获 Math.random，因此必须在任何原服务依赖加载前固定随机源。
Math.random=()=>0.25;
const r=createRequire('/usr/src/app/server/package.json'),{Pool}=r('pg'),{Kysely}=r('kysely'),{getKyselyConfig}=r('./dist/utils/database.js'),AsyncLock=r('async-lock');
const NativeDate=Date;let fixed=Date.parse('2026-12-08T12:00:00.123Z');
/** FixtureDate 固定无参构造和 Date.now；有参构造保留数据库日期解析。 */
class FixtureDate extends NativeDate{constructor(...args){if(args.length)super(...args);else super(fixed);}static now(){return fixed;}}
global.Date=FixtureDate;Math.random=()=>0.25;
const {MemoryService}=r('./dist/services/memory.service.js'),{MemoryRepository}=r('./dist/repositories/memory.repository.js'),{AssetRepository}=r('./dist/repositories/asset.repository.js'),{PersonRepository}=r('./dist/repositories/person.repository.js'),{UserRepository}=r('./dist/repositories/user.repository.js'),{SystemMetadataRepository}=r('./dist/repositories/system-metadata.repository.js'),{DatabaseRepository}=r('./dist/repositories/database.repository.js'),{LoggingRepository}=r('./dist/repositories/logging.repository.js'),{columns}=r('./dist/database.js');
const owner='20000000-0000-4000-8000-000000000001',other='20000000-0000-4000-8000-000000000002',deleted='20000000-0000-4000-8000-000000000003',group='30000000-0000-4000-8000-000000000001';
/** uuid 仅按合成整数生成资产 ID，不读取真实资源。 */
function uuid(n){return '40000000-0000-4000-8000-'+String(n).padStart(12,'0');}
/** literal 将本轮固定数据编码为 SQL 字符串；禁止接收外部配置内容。 */
function literal(value){return "'"+String(value).replaceAll("'","''")+"'";}
const stateSQL=`SELECT jsonb_build_object('state',(SELECT value FROM system_metadata WHERE key='memories-state'),'memories',COALESCE((SELECT jsonb_agg(doc ORDER BY doc::text) FROM (SELECT jsonb_build_object('owner',"ownerId",'type',type,'data',data,'memoryAt',to_char("memoryAt" AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'),'showAt',to_char("showAt" AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'),'hideAt',to_char("hideAt" AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'),'saved',"isSaved",'assets',COALESCE((SELECT jsonb_agg("assetId" ORDER BY "assetId") FROM memory_asset WHERE "memoriesId"=memory.id),'[]'::jsonb))doc FROM memory) m),'[]'::jsonb)) AS state`;
/** setupSQL 返回可重放的最小关系/约束与合成数据，不宣称完整迁移 schema 已验证。 */
function setupSQL(f){
 const userFields=[...new Set(columns.userAdmin)].map(key=>'"'+key+'" '+(key==='id'?'uuid PRIMARY KEY':key==='deletedAt'?'timestamptz':key.endsWith('At')?'timestamptz DEFAULT now()':key==='isAdmin'||key==='shouldChangePassword'?'boolean DEFAULT false':key.startsWith('quota')?'bigint DEFAULT 0':"text DEFAULT ''")).join(',');
 let sql=`DROP SCHEMA public CASCADE;CREATE SCHEMA public;CREATE TABLE "user"(${userFields});CREATE TABLE user_metadata("userId" uuid,key text,value jsonb);CREATE TABLE system_metadata(key text PRIMARY KEY,value jsonb);CREATE TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid,"localDateTime" timestamptz,"fileCreatedAt" timestamptz,visibility text,"deletedAt" timestamptz);CREATE TABLE asset_job_status("assetId" uuid PRIMARY KEY);CREATE TABLE asset_file("assetId" uuid,type text);CREATE TABLE asset_exif("assetId" uuid,rating int);CREATE TABLE asset_face("assetId" uuid,"personGroupId" uuid,"deletedAt" timestamptz,"isVisible" boolean);CREATE TABLE person("ownerId" uuid,"personGroupId" uuid,name text,"birthDate" date,"isHidden" boolean);CREATE TABLE memory(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),"createdAt" timestamptz DEFAULT now(),"updatedAt" timestamptz DEFAULT now(),"deletedAt" timestamptz,"ownerId" uuid REFERENCES "user"(id),type text,data jsonb,"isSaved" boolean DEFAULT false,"memoryAt" timestamptz,"showAt" timestamptz,"hideAt" timestamptz);CREATE TABLE memory_asset("memoriesId" uuid REFERENCES memory(id) ON DELETE CASCADE,"assetId" uuid REFERENCES asset(id),PRIMARY KEY("memoriesId","assetId"));`;
 if(!f.noUsers)sql+=`INSERT INTO "user"(id,"createdAt","deletedAt")VALUES('${owner}','2020-01-01',NULL),('${other}','2021-01-01',NULL),('${deleted}','2022-01-01','2023-01-01');`;
 if(Object.hasOwn(f,'state'))sql+=`INSERT INTO system_metadata VALUES('memories-state',${literal(JSON.stringify(f.state))}::jsonb);`;
 const date=new NativeDate(f.now||'2026-12-08T12:00:00.123Z');date.setUTCDate(date.getUTCDate()-2);const month=date.getUTCMonth()+1,day=date.getUTCDate(),birthYear=f.birthYear||1900,years=f.years||2;
 if(!f.noAssets&&!f.noUsers){
  sql+=`INSERT INTO person VALUES('${owner}','${group}','Fixture',make_date(${birthYear},${month},${day}),false);`;
  for(let y=0;y<years;y++)for(let n=0;n<(f.perYear||2);n++){
   const id=uuid(y*100+n+1),year=1960+y;
   // 每年有明确不同时刻，birthday 的排序和年度预算可独立核验。
   sql+=`INSERT INTO asset VALUES('${id}','${owner}',make_date(${year},${month},${day})::timestamptz+interval '${n} hours',make_date(${year},${month},${day}),'timeline',NULL);INSERT INTO asset_job_status VALUES('${id}');INSERT INTO asset_file VALUES('${id}','preview');INSERT INTO asset_face VALUES('${id}','${group}',NULL,true);`;
  }
  if(f.filters)sql+=`UPDATE asset_exif SET rating=1;INSERT INTO asset_exif VALUES('${uuid(1)}',1);UPDATE asset SET visibility='hidden' WHERE id='${uuid(2)}';DELETE FROM asset_job_status WHERE "assetId"='${uuid(101)}';UPDATE asset_face SET "isVisible"=false WHERE "assetId"='${uuid(102)}';`;
  if(f.hidden)sql+='UPDATE person SET "isHidden"=true;';
  if(f.blank)sql+="UPDATE person SET name='';";
 }
 if(f.leapPerson)sql+=`INSERT INTO person VALUES('${owner}','${group}','Leap','1904-02-29',false);INSERT INTO asset VALUES('${uuid(9999)}','${owner}','2020-02-29','2020-02-29','timeline',NULL);INSERT INTO asset_file VALUES('${uuid(9999)}','preview');INSERT INTO asset_face VALUES('${uuid(9999)}','${group}',NULL,true);`;
 if(f.ownerError)sql+='DROP TABLE user_metadata;';
 if(f.queryError)sql+='DROP TABLE asset_job_status;';
 if(f.insertError)sql+=`ALTER TABLE memory ADD CONSTRAINT fixture_insert CHECK(type!='on_this_day');`;
 if(f.linkError)sql+=`ALTER TABLE memory_asset ADD CONSTRAINT fixture_link CHECK("assetId"!='${uuid(1)}');`;
 if(f.stateError)sql+=`ALTER TABLE system_metadata ADD CONSTRAINT fixture_state CHECK(key!='memories-state');`;
 return sql;
}
/** main 使用冻结原公开方法写真实 PG；每步等已启动子链结束后独立读取归一化终态。 */
async function main(){
 const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(process.env.UNIMICH_WORKER_MEMORY_GENERATE_TEST,'isolated');assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const pool=new Pool({connectionString:url.toString()}),db=new Kysely(getKyselyConfig({connectionType:'url',url:url.toString()}));
 const definitions=[{name:'initial'},{name:'old-progress',state:{lastOnThisDayDate:'2020-01-01',extra:{keep:1}}},{name:'recent-progress',state:{lastOnThisDayDate:'2026-12-08T00:00:00Z'}},{name:'future-progress',state:{lastOnThisDayDate:'2030-01-01'}},{name:'invalid-progress',state:{lastOnThisDayDate:'invalid'}},{name:'false-progress',state:{lastOnThisDayDate:false}},{name:'null-state',state:null},{name:'array-state',state:[1,'keep']},{name:'string-state',state:'x😀'},{name:'empty-users',noUsers:true},{name:'empty-assets',noAssets:true},{name:'rating-visibility-job-face-filters',filters:true},{name:'hidden-person',hidden:true},{name:'blank-person',blank:true},{name:'five-years',years:5,perYear:8},{name:'six-years',years:6,perYear:8},{name:'twenty-five-years',years:25,perYear:2},{name:'twenty-six-years-shuffle',years:26,perYear:2},{name:'forty-years-shuffle',years:40,perYear:2},{name:'year-limit-20',perYear:24},{name:'birth-year-future',birthYear:2026},{name:'nonleap-observed',now:'2025-03-02T10:00:00Z',noAssets:true,leapPerson:true},{name:'leap-target-sql-failure',now:'2024-03-02T10:00:00Z',noAssets:true,leapPerson:true},{name:'owner-read-error',ownerError:true},{name:'day-query-error',queryError:true},{name:'memory-insert-error',insertError:true},{name:'member-insert-rollback',linkError:true},{name:'state-write-error',stateError:true}];
 const cases=[];
 try{for(const fixture of definitions){fixed=NativeDate.parse(fixture.now||'2026-12-08T12:00:00.123Z');const setup=setupSQL(fixture);await pool.query(setup);
  const database=Object.create(DatabaseRepository.prototype);Object.defineProperty(database,'db',{value:db});Object.defineProperty(database,'asyncLock',{value:new AsyncLock()});
  const service=Object.create(MemoryService.prototype);for(const[key,value]of Object.entries({userRepository:new UserRepository(db),databaseRepository:database,systemMetadataRepository:new SystemMetadataRepository(db),assetRepository:new AssetRepository(db),personRepository:new PersonRepository(db),memoryRepository:new MemoryRepository(db),logger:new LoggingRepository(undefined,undefined)}))Object.defineProperty(service,key,{value});
  const pending=new Set();for(const name of ['createOnThisDayMemories','createBirthdayMemories']){const original=service[name].bind(service);Object.defineProperty(service,name,{value:(...args)=>{const promise=original(...args);pending.add(promise);promise.then(()=>pending.delete(promise),()=>pending.delete(promise));return promise;}});}
  const steps=[];for(let repeat=0;repeat<2;repeat++){let error='';try{assert.equal(await service.onMemoriesCreate(),undefined);}catch(cause){error=cause.message;}while(pending.size)await Promise.allSettled([...pending]);steps.push({error,outcome:'',state:(await pool.query(stateSQL)).rows[0].state});}
  if(fixture.name==='initial'){assert.equal(steps[0].state.memories.length,3);assert.equal(steps[0].state.state.lastOnThisDayDate,'2026-12-11T00:00:00.000Z');assert.deepEqual(steps[0].state,steps[1].state);}
  if(fixture.name==='twenty-six-years-shuffle')assert.equal(steps[0].state.memories.find(m=>m.type==='birthday').assets.length,25);
  cases.push({...fixture,setup,steps});
 }}finally{await db.destroy();await pool.end();global.Date=NativeDate;}
 fs.writeFileSync('/tmp/worker-memory-generate-original.json',JSON.stringify({kind:'original_worker_memory_generate',stateSQL,cases}));console.log(JSON.stringify({kind:'original_worker_memory_generate',cases:cases.length,steps:cases.length*2}));
}
main().catch(error=>{console.error(error);process.exitCode=1;});
