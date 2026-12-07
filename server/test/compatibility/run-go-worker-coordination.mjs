/** 验证原后台启动器与 Go 维护角色的协作；仅操作专用空回滚栈，不读取生产或更改业务数据。 */
import assert from 'node:assert/strict';
import {execFileSync, spawn} from 'node:child_process';
import {createHash, randomBytes} from 'node:crypto';
import {readFileSync, mkdirSync, writeFileSync} from 'node:fs';
import {resolve} from 'node:path';

const state=resolve(process.argv[2]??'');
assert(process.argv[2]?.startsWith('/'));
assert.equal(state.split('/').at(-1),'rollback-go-state');
const identity=JSON.parse(readFileSync(state+'/identity.json'));
assert.equal(identity.project,'immich-contract-'+createHash('sha256').update(state).digest('hex').slice(0,10));
const runID='workercoordination1970-'+Date.now()+'-'+randomBytes(3).toString('hex');
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true,mode:0o700});
const records=[],checks=[];let cookie,holder,failure,cleanup;

/** inspect 只返回已归属本任务的 role 容器；每次重启前重新检查镜像和挂载边界。 */
function inspect(role){const box=JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0];assert.equal(box.Config.Labels['com.docker.compose.project'],identity.project);assert.equal(box.Image,identity[role==='database'?'postgres':role]);assert(box.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));return box;}
const api=inspect('api'),worker=inspect('worker');
assert.deepEqual(api.Config.Entrypoint,['/immich-api']);assert.deepEqual(worker.Config.Entrypoint,['node','--input-type=module','-e']);assert.equal(worker.HostConfig.Init,true);assert.equal(createHash('sha256').update(worker.Config.Cmd[0]).digest('hex'),identity.workerSupervisorSHA256);
assert.equal(JSON.parse(execFileSync('docker',['network','inspect',identity.project+'_default']))[0].Internal,true);
const base='http://'+api.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';

/** sql 在独立 psql 中执行只读状态或精确会话故障注入；SQL 不含真实凭据和业务字段。 */
function sql(statement){return execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}
/** leases 返回真实后台共享租约持有者数；维护期间必须为零。 */
function leases(){return Number(sql("SELECT count(*)FROM pg_locks WHERE locktype='advisory'AND objid=(hashtext('unimich_microservices_active')::bigint & 4294967295)AND mode='ShareLock'AND granted;"));}
/** mode 读取原维护标志，用于进程切换观察，不写入数据库状态。 */
function mode(){return sql("SELECT coalesce((SELECT(value->>'isMaintenanceMode')::boolean FROM system_metadata WHERE key='maintenance-mode'),false);")==='t';}
/** until 等待 read 满足 check；只容忍服务切换断连，业务断言失败立即保留。 */
async function until(read,check,label,timeout=30000){const end=Date.now()+timeout;while(Date.now()<end){try{const value=await read();if(check(value))return value;}catch(error){if(error.name==='AssertionError')throw error;}await new Promise(r=>setTimeout(r,100));}throw Error(label+' timed out');}
/** request 经真实 HTTP 驱动维护操作；token/Cookie 仅在内存，持久证据只保存状态和标签。 */
async function request(label,path,method='GET',body,token,useCookie=false){const headers={};if(body!==undefined)headers['content-type']='application/json';if(token)headers.Authorization='Bearer '+token;if(useCookie)headers.Cookie=cookie;const response=await fetch(base+path,{method,headers,body:body===undefined?undefined:JSON.stringify(body),signal:AbortSignal.timeout(10000)});const text=await response.text();records.push({label,method,path,status:response.status});assert.equal(response.status,method==='POST'?201:200,label);return{body:text?JSON.parse(text):null,headers:response.headers};}
/** normal 等待普通配置和后台租约同时恢复，不把单次 ping 当完成。 */
async function normal(){await until(async()=>!mode()&&(await request('poll-normal','/api/server/config')).body.maintenanceMode===false&&leases()===1,Boolean,'normal API and worker');}
/** holdMaintenance 在独立、命名明确的连接持有原 621 锁，模拟恢复未结束；不会写入业务表。 */
async function holdMaintenance(){inspect('database');holder=spawn('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{stdio:['pipe','pipe','pipe']});holder.stdin.on('error',()=>{});holder.stdout.on('data',()=>{});holder.stderr.on('data',()=>{});holder.stdin.write("SET application_name='"+runID+"';SELECT pg_advisory_lock(621);\n");await until(()=>sql("SELECT count(*)FROM pg_locks l JOIN pg_stat_activity a ON a.pid=l.pid WHERE a.application_name='"+runID+"'AND l.locktype='advisory'AND l.objid=621 AND l.granted;"),v=>v==='1','621 fixture acquired');}
/** releaseMaintenance 结束本轮命名锁会话；即使 Docker exec 失联，也只终止精确 application_name 对应连接。 */
async function releaseMaintenance(){if(!holder)return;holder.stdin.end('SELECT pg_advisory_unlock(621);\n');await until(()=>sql("SELECT count(*)FROM pg_stat_activity WHERE application_name='"+runID+"';"),v=>v==='0','621 fixture released',5000).catch(()=>{sql("SELECT pg_terminate_backend(pid)FROM pg_stat_activity WHERE application_name='"+runID+"';");});holder=undefined;}
try{
 assert.equal(mode(),false);assert.equal(sql('SELECT count(*)FROM asset;'),'0');assert.equal(sql('SELECT count(*)FROM "user"WHERE NOT "isAdmin";'),'0');await normal();
 const token=(await request('login','/api/auth/login','POST',JSON.parse(readFileSync(state+'/admin.json')))).body.accessToken;
 const entered=await request('enter-maintenance','/api/admin/maintenance','POST',{action:'start'},token);cookie=entered.headers.get('set-cookie')?.split(';')[0];assert(cookie?.startsWith('immich_maintenance_token='));
 await until(async()=>mode()&&leases()===0&&(await request('poll-maintenance','/api/server/config')).body.maintenanceMode===true,Boolean,'maintenance worker pause');checks.push('running worker automatically paused');
 // 在已处于维护状态时冷启后台容器；它必须只启动监督进程，不能启动 TS 维护服务。
 inspect('worker');execFileSync('docker',['restart','--time','15',worker.Name.slice(1)],{stdio:'pipe'});const restarted=inspect('worker');assert.equal(restarted.Id,worker.Id);assert.equal(restarted.State.Status,'running');
 await new Promise(r=>setTimeout(r,1500));assert.equal(leases(),0);const owners=JSON.parse(sql("SELECT coalesce(json_agg(a.client_addr::text),'[]'::json)FROM pg_locks l JOIN pg_stat_activity a ON a.pid=l.pid WHERE l.locktype='advisory'AND l.objid=2156367060 AND l.granted;"));assert.deepEqual(owners,[api.NetworkSettings.Networks[identity.project+'_default'].IPAddress+'/32']);checks.push('worker cold restart during maintenance did not start a competing API');
 // 维护中断开监督进程自己的只读连接；只能重连观察，不能误启动后台。
 const workerAddress=worker.NetworkSettings.Networks[identity.project+'_default'].IPAddress;
 sql("SELECT pg_terminate_backend(pid)FROM pg_stat_activity WHERE client_addr='"+workerAddress+"'::inet AND datname=current_database();");await new Promise(r=>setTimeout(r,1000));assert.equal(inspect('worker').State.Status,'running');assert.equal(leases(),0);checks.push('database reconnection kept the worker paused');
 await holdMaintenance();await request('end-maintenance','/api/admin/maintenance','POST',{action:'end'},undefined,true);await until(()=>mode(),v=>v===false,'normal metadata persisted');
 // 标志已被恢复成 false，但锁还在：Go 普通 API 和原后台必须共同等待，不能抢先使用恢复中的库。
 await until(()=>Number(sql('SELECT count(*)FROM pg_locks WHERE locktype=\'advisory\'AND objid=621 AND NOT granted;')),v=>v>=1,'Go normal startup waiting for 621');
 for(let index=0;index<10;index++){assert.equal(leases(),0);let normalServed=false;try{const response=await fetch(base+'/api/server/config',{signal:AbortSignal.timeout(300)});normalServed=response.ok&&(await response.json()).maintenanceMode===false;}catch{}assert.equal(normalServed,false);await new Promise(r=>setTimeout(r,100));}checks.push('false maintenance flag did not bypass an active database recovery lock');
 await releaseMaintenance();await normal();assert.equal(inspect('worker').Id,worker.Id);checks.push('API and original worker resumed after lock release');
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{await releaseMaintenance();if(mode()&&cookie)await request('cleanup-end-maintenance','/api/admin/maintenance','POST',{action:'end'},undefined,true);await normal();cleanup={normalMode:true,backgroundLeaseActive:true,ownedLockRemoved:sql("SELECT count(*)FROM pg_stat_activity WHERE application_name='"+runID+"';")==='0',workerContainerUnchanged:inspect('worker').Id===worker.Id};}catch(error){failure??={message:error.message,stack:error.stack};cleanup={retainedForReconciliation:true};}
 writeFileSync(output+'/http.json',JSON.stringify(records,null,2));writeFileSync(output+'/checks.json',JSON.stringify(checks,null,2));const summary={kind:'native_worker_maintenance_coordination',runID,apiImage:identity.api,workerImage:identity.worker,supervisorSHA256:identity.workerSupervisorSHA256,checks,assertionsPassed:!failure,failure,cleanup,evidence:output};writeFileSync(output+'/summary.json',JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
