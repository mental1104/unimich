/** 在本轮专属空数据库执行冻结版本的原始迁移，检验真实 schema 能否作为后续 worker 验证基线。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),{createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {Kysely}=r('kysely'),{getKyselyConfig}=r('./dist/utils/database.js'),{DatabaseRepository}=r('./dist/repositories/database.repository.js');
/** main 只允许空的 loopback 测试库；实际运行原 Migrator，二次运行验证迁移账本不被重写。 */
async function main(){
 assert.equal(process.env.UNIMICH_WORKER_SCHEMA_COMPOSITION_TEST,'isolated');const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const db=new Kysely(getKyselyConfig({connectionType:'url',url:url.toString()})),logger={setContext(){},log(message){console.log(message);},error(message){console.error(message);},warn(){},debug(){},verbose(){}};
 try{
 const existing=await db.introspection.getTables();assert.equal(existing.length,0,'Schema bootstrap requires empty dedicated database');
 const repo=new DatabaseRepository(db,logger,{});const count=await repo.runMigrations();
 const manifest=JSON.parse(fs.readFileSync('/tmp/worker-current-migrations.json')),expected=manifest.map(item=>item.name).sort();
 assert.deepEqual(fs.readdirSync('/usr/src/app/server/dist/schema/migrations').filter(name=>name.endsWith('.js')).map(name=>name.slice(0,-3)).sort(),expected,'Migration folder must match current source exactly');
 const migrations=await db.selectFrom('kysely_migrations').selectAll().orderBy('name').execute();assert.deepEqual(migrations.map(row=>row.name),expected);assert.equal(count,expected.length);
 const again=await repo.runMigrations();assert.equal(again,0);assert.deepEqual(await db.selectFrom('kysely_migrations').selectAll().orderBy('name').execute(),migrations);
 const tables=(await db.introspection.getTables()).map(table=>table.name);for(const name of ['asset','asset_file','asset_exif','asset_job_status','asset_face','face_search','smart_search','asset_ocr','ocr_search','fork_asset_task_status','workflow','user','notification'])assert(tables.includes(name),'Missing original table '+name);
 console.log(JSON.stringify({kind:'worker_original_schema_bootstrap',migrations:count,secondRunMigrations:again,migrationLedgerUnchanged:true,originalTables:tables.length,currentSourceManifest:manifest,mediaTouched:false,fullWorkerAcceptance:false}));
 }finally{await db.destroy();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
