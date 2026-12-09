/** 在专用PG中运行真实监督器和依赖，仅用合成空闲线程验证信号退出、锁释放与连接回收。 */
const fs = require('node:fs');
const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {createRequire} = require('node:module');
const {setTimeout: delay} = require('node:timers/promises');
const r = createRequire('/usr/src/app/server/package.json');
const {Pool} = r('pg');
const root = '/tmp/shutdown-runtime';
const database = process.env.DB_DATABASE_NAME;
assert(database.startsWith('unimich_shutdown_test_'));
assert.equal(process.env.DB_HOSTNAME, '127.0.0.1');
const pool = new Pool({host:'127.0.0.1',user:'postgres',database,max:2,application_name:'shutdown-test-observer'});

/** exercise 对signal运行子进程；slow延迟读取，stale注入未归还的空闲池连接，返回退出耗时和状态。 */
async function exercise(signal, slow, stale=false) {
  let output = '';
  const child = spawn(process.execPath, ['/tmp/supervisor.mjs'], {env:{...process.env,UNIMICH_WORKER_SERVER_ROOT:root,FIXTURE_SLOW:slow?'true':'false',FIXTURE_STALE:stale?'true':'false'},stdio:['ignore','pipe','pipe']});
  const exited = new Promise(resolve => {child.once('exit',(code,signal)=>resolve({code,signal}));});
  child.stdout.on('data', data => {output+=data;});child.stderr.on('data', data => {output+=data;});
  try {
    for(let n=0;!output.includes('Microservices worker started')&&n<200;n++)await delay(25);
    assert(output.includes('Microservices worker started'), 'Supervisor failed to start: '+output);
    // 留给后续维护查询进入真实PG的窗口，覆盖退出时仍有异步读取的路径。
    await delay(100);
    const start=Date.now();child.kill(signal);
    let timer;
    let result;
    try{result=await Promise.race([exited,new Promise(resolve=>{timer=setTimeout(()=>resolve({timeout:true}),10000);})]);}finally{clearTimeout(timer);}
    assert.deepEqual(result,{code:0,signal:null},'Supervisor did not exit cleanly: '+output);
    assert(output.includes('Microservices supervisor stopped'),'Database cleanup did not complete');
    const rows=(await pool.query("SELECT count(*)::int AS n FROM pg_stat_activity WHERE datname=current_database() AND application_name<>'shutdown-test-observer'")).rows;
    assert.equal(rows[0].n,0,'Supervisor leaked database connections');
    const c=await pool.connect();try{const q=await c.query("SELECT pg_try_advisory_lock(hashtext('unimich_microservices_active')) AS acquired");assert(q.rows[0].acquired,'Supervisor leaked lease');await c.query("SELECT pg_advisory_unlock(hashtext('unimich_microservices_active'))");}finally{c.release();}
    return {signal,slow,stale,elapsedMs:Date.now()-start,exit:result};
  } finally {
    if(child.exitCode===null&&child.signalCode===null){child.kill('SIGKILL');await exited;}
    fs.appendFileSync('/tmp/supervisor-shutdown.log',output);
  }
}

/** main 仅在专用临时库创建维护标志；依赖原Config/SQL工厂，替身只隔离业务线程及查询延迟。 */
async function main() {
  await pool.query('CREATE TABLE system_metadata(key varchar PRIMARY KEY,value jsonb NOT NULL); INSERT INTO system_metadata VALUES(\'maintenance-mode\',\'{"isMaintenanceMode":false}\')');
  fs.mkdirSync(root+'/dist/repositories',{recursive:true});fs.mkdirSync(root+'/dist/utils',{recursive:true});fs.mkdirSync(root+'/dist/workers',{recursive:true});
  fs.writeFileSync(root+'/package.json','{"type":"module"}');fs.symlinkSync('/usr/src/app/server/node_modules',root+'/node_modules');
  fs.writeFileSync(root+'/dist/repositories/config.repository.js',`export {ConfigRepository} from '/usr/src/app/server/dist/repositories/config.repository.js';`);
  fs.writeFileSync(root+'/dist/utils/database.js',`import {getKyselyConfig as original} from '/usr/src/app/server/dist/utils/database.js';
import {createPostgres} from '@immich/sql-tools';import {PostgresJSDialect} from 'kysely-postgres-js';
/** 旧版本只有故障场景暴露同一SQL工厂的客户端；普通场景仍调用原工厂。 */
export function getKyselyConfig(connection){if(process.env.FIXTURE_STALE!=='true')return original(connection);globalThis.fixturePostgres=createPostgres({connection});return {dialect:new PostgresJSDialect({postgres:globalThis.fixturePostgres})};}`);
  fs.writeFileSync(root+'/dist/enum.js',`export * from '/usr/src/app/server/dist/enum.js';`);
  fs.writeFileSync(root+'/dist/repositories/system-metadata.repository.js',`import {sql} from 'kysely';
/** 用真实PG读取维护状态；slow模式只添加有界延迟，不写业务数据。 */
export class SystemMetadataRepository{constructor(connection){this.connection=connection;}async get(){if(process.env.FIXTURE_SLOW==='true')await sql\`SELECT pg_sleep(0.3)\`.execute(this.connection);const result=await sql\`SELECT value FROM system_metadata WHERE key='maintenance-mode'\`.execute(this.connection);return result.rows[0].value;}}`);
  fs.writeFileSync(root+'/dist/workers/microservices.js',`// 合成线程保持存活，不创建队列、读媒体或启动应用。\nsetInterval(()=>{},1000);`);
  const results=[];for(const slow of [false,true])for(const signal of ['SIGTERM','SIGINT'])results.push(await exercise(signal,slow));
  results.push(await exercise('SIGTERM',false,true));
  console.log(JSON.stringify({kind:'supervisor_shutdown',results,databaseConnectionsReleased:true,leaseReleased:true}));
}
main().catch(error=>{console.error(error);process.exitCode=1;}).finally(()=>pool.end());
