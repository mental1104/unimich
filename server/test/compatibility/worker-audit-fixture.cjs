/** 在专属 PostgreSQL 上调用冻结 SyncService/SyncRepository，记录 16 表清理顺序、31 日边界及部分提交。 */
const assert=require('node:assert/strict'),fs=require('node:fs');
const {createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {Pool}=r('pg'),{Kysely,PostgresDialect}=r('kysely');
const {SyncService}=r('./dist/services/sync.service.js'),{SyncRepository}=r('./dist/repositories/sync.repository.js');
const tables=['album_audit','album_user_audit','album_asset_audit','asset_audit','asset_face_audit','asset_metadata_audit','asset_edit_audit','memory_audit','memory_asset_audit','partner_audit','person_audit','person_group_audit','stack_audit','user_audit','user_metadata_audit','asset_ocr_audit'];
/** snapshot 独立读取固定审计表的留存 ID 和事务提交的删除轨迹，不读取实际用户数据。 */
async function snapshot(pool){const state={tables:{},trace:[]};for(const table of tables)state.tables[table]=(await pool.query('SELECT id FROM '+table+' ORDER BY id')).rows.map(row=>row.id);state.trace=(await pool.query('SELECT name FROM worker_audit_trace ORDER BY sequence')).rows.map(row=>row.name);return state;}
/** main 使用本测试库的 public.now() 和显式 search_path 固定数据库时钟，生产代码仍使用原 SQL now()。 */
async function main(){
 const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const pool=new Pool({connectionString:url.toString(),max:1}),db=new Kysely({dialect:new PostgresDialect({pool})});
 const service=Object.create(SyncService.prototype);Object.defineProperty(service,'syncRepository',{value:new SyncRepository(db)});const cases=[];
 try{for(const [zone,now]of [['UTC','2026-12-08T12:00:00Z'],['America/New_York','2026-03-20T12:00:00Z'],['America/New_York','2026-11-10T12:00:00Z']]){
  for(let failed=-1;failed<tables.length;failed++){
   // 此函数、触发器及 DDL 仅存在于随机专属容器；名称和日期均为固定夹具值，不来自用户输入。
   const setup=`SET TIME ZONE '${zone}';SET search_path=public,pg_catalog;
CREATE OR REPLACE FUNCTION public.now() RETURNS timestamptz LANGUAGE SQL STABLE AS $$ SELECT '${now}'::timestamptz $$;
DROP TABLE IF EXISTS ${tables.join(',')},worker_audit_trace CASCADE;
CREATE TABLE worker_audit_trace(sequence bigint GENERATED ALWAYS AS IDENTITY,name text NOT NULL);
CREATE OR REPLACE FUNCTION worker_audit_record() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO worker_audit_trace(name) VALUES(TG_TABLE_NAME); RETURN OLD; END $$;
CREATE OR REPLACE FUNCTION worker_audit_failure() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'audit fixture % failure',TG_TABLE_NAME; END $$;
${tables.map((table,index)=>`CREATE TABLE ${table}(id integer PRIMARY KEY,"deletedAt" timestamptz NOT NULL);
INSERT INTO ${table} VALUES(1,now()-interval '31 days'-interval '1 microsecond'),(2,now()-interval '31 days'),(3,now()-interval '31 days'+interval '1 microsecond'),(4,now()+interval '1 day'),(5,now()-interval '30 days'),(6,now()-interval '90 days'),(7,'infinity'),(8,'-infinity');
CREATE TRIGGER worker_audit_record AFTER DELETE ON ${table} FOR EACH ROW EXECUTE FUNCTION worker_audit_record();
${index===failed?`CREATE TRIGGER worker_audit_failure BEFORE DELETE ON ${table} FOR EACH ROW EXECUTE FUNCTION worker_audit_failure();`:''}`).join('\n')}`;
   await pool.query(setup);const steps=[];
   for(let iteration=0;iteration<2;iteration++){
    let outcome='',error='';try{outcome=(await service.onAuditTableCleanup())??'';}catch(cause){error=cause.message;}
    const state=await snapshot(pool),completed=failed<0?16:failed;
    for(let index=0;index<tables.length;index++)assert.deepEqual(state.tables[tables[index]],index<completed?[2,3,4,5,7]:[1,2,3,4,5,6,7,8]);
    assert.deepEqual(state.trace,tables.slice(0,completed).flatMap(table=>[table,table,table]));
    steps.push({outcome,error,state});
   }
   cases.push({name:zone+'/'+(failed<0?'success':tables[failed]),zone,now,setup,steps});
  }
 }
 fs.writeFileSync('/tmp/worker-audit-original.json',JSON.stringify({kind:'original_worker_audit_cleanup',tables,cases}));console.log(JSON.stringify({kind:'original_worker_audit_cleanup',tables:tables.length,cases:cases.length,steps:cases.length*2}));
 }finally{await db.destroy();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
