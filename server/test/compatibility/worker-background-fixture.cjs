/** 用冻结原 EventRepository/监听器/JobService 对照后台任务生命周期；业务处理器是明确记录的端口边界。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),{createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {Pool}=r('pg'),{Kysely}=r('kysely'),{Reflector}=r('@nestjs/core'),{getKyselyConfig}=r('./dist/utils/database.js'),{columns}=r('./dist/database.js');
const {JobService}=r('./dist/services/job.service.js'),{NotificationService}=r('./dist/services/notification.service.js'),{TelemetryService}=r('./dist/services/telemetry.service.js'),{IphoneBackupReconciliationService}=r('./dist/services/iphone-backup-reconciliation.service.js'),{EventRepository}=r('./dist/repositories/event.repository.js'),{UserRepository}=r('./dist/repositories/user.repository.js');
const groups={Maintenance:['SessionCleanup','NotificationsCleanup','UserSyncUsage','AuthChallengeCleanup','TagCleanup','MemoryCleanup'],PersonCleanup:['PersonCleanup'],AuditCleanup:['AuditTableCleanup'],Trash:['AssetDeleteCheck','AssetEmptyTrash'],AssetDelete:['AssetDelete'],FileDelete:['FileDelete'],UserDeleteCheck:['UserDeleteCheck'],UserDelete:['UserDelete'],HLSCleanup:['HlsSessionCleanup'],MemoryGenerate:['MemoryGenerate'],VersionCheck:['VersionCheck']};
/** setupSQL 只创建合成管理员/metadata；字段默认值用于原全字段读取，不包含真实账号或凭据。 */
function setupSQL(f){const fields=[...new Set(columns.userAdmin)].map(key=>'"'+key+'" '+(key==='id'?'uuid PRIMARY KEY':key==='deletedAt'?'timestamptz':key.endsWith('At')?'timestamptz DEFAULT now()':key==='isAdmin'||key==='shouldChangePassword'?'boolean DEFAULT false':key.startsWith('quota')?'bigint DEFAULT 0':"text DEFAULT ''")).join(',');let sql=`DROP SCHEMA public CASCADE;CREATE SCHEMA public;CREATE TABLE "user"(${fields});CREATE TABLE user_metadata("userId" uuid,key text,value jsonb);`;
 if(f.admin!=='none')sql+=`INSERT INTO "user"(id,"isAdmin","deletedAt")VALUES('20000000-0000-4000-8000-000000000001',true,${f.admin==='deleted'?"'2020-01-01'":'NULL'});`;
 if(f.admin==='two')sql+=`INSERT INTO "user"(id,"isAdmin")VALUES('20000000-0000-4000-8000-000000000002',true);INSERT INTO user_metadata VALUES('20000000-0000-4000-8000-000000000002','fixture','{}');`;
 if(f.admin==='error')sql+='DROP TABLE user_metadata;';return sql;}
/** main 注册原装饰器监听器、真实管理员查询与可观察业务端口，每场景串行执行一次并记录顺序/指标。 */
async function main(){
 const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(process.env.UNIMICH_WORKER_BACKGROUND_TEST,'isolated');assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const pool=new Pool({connectionString:url.toString()}),db=new Kysely(getKyselyConfig({connectionType:'url',url:url.toString()})),definitions=[];
 for(const[group,names]of Object.entries(groups))for(const job of names){for(const outcome of ['', 'success','skipped','failed','unexpected'])definitions.push({name:job+'-'+(outcome||'void'),job,group,outcome});definitions.push({name:job+'-exception',job,group,handlerError:true});}
 for(const admin of ['none','deleted','two','error'])definitions.push({name:'administrator-'+admin,job:'UserSyncUsage',group:'Maintenance',handlerError:true,admin});
 for(const stage of ['start','success','error','complete'])definitions.push({name:'listener-'+stage,job:'TagCleanup',group:'Maintenance',outcome:'success',handlerError:stage==='error',stage});
 definitions.push({name:'finally-overrides-admin-error',job:'TagCleanup',group:'Maintenance',handlerError:true,admin:'error',stage:'complete'},{name:'metrics-disabled',job:'TagCleanup',group:'Maintenance',outcome:'success',disabled:true});
 const cases=[];
 try{for(const f of definitions){const setup=setupSQL(f);await pool.query(setup);const trace=[],metrics={},queued=[];
  /** addMetric 记录原 telemetry 仓储的指标变化；停用组不创建指标。 */
  function addMetric(kind,name,delta){if(f.disabled)return;const key=name.replaceAll('.','_')+(kind==='counter'?'_total':'');metrics[key]=(metrics[key]||0)+delta;}
  const telemetry=Object.create(TelemetryService.prototype);Object.defineProperty(telemetry,'telemetryRepository',{value:{jobs:{addToGauge:(name,delta)=>addMetric('gauge',name,delta),addToCounter:(name,delta)=>addMetric('counter',name,delta)}}});
  for(const[name,stage]of [['onJobStart','start'],['onJobSuccess','success'],['onJobError','error'],['onJobComplete','complete']]){const raw=telemetry[name],original=raw.bind(telemetry);const wrapped=(...args)=>{trace.push([stage]);if(f.stage===stage)throw new Error('background fixture '+stage+' failure');return original(...args);};for(const key of Reflect.getMetadataKeys(raw))Reflect.defineMetadata(key,Reflect.getMetadata(key,raw),wrapped);Object.defineProperty(telemetry,name,{value:wrapped});}
  const userRepo=new UserRepository(db),notifications=Object.create(NotificationService.prototype);Object.defineProperty(notifications,'userRepository',{value:{async getAdmin(){trace.push(['admin']);return userRepo.getAdmin();}}});Object.defineProperty(notifications,'logger',{value:{error(){trace.push(['log']);}}});
  const jobs=Object.create(JobService.prototype),iphone=Object.create(IphoneBackupReconciliationService.prototype);Object.defineProperty(iphone,'enqueueAsset',{value:async()=>{throw new Error('Unexpected iPhone follow-up');}});
  const instances=new Map([[IphoneBackupReconciliationService,iphone],[JobService,jobs],[NotificationService,notifications],[TelemetryService,telemetry]]),reflector=new Reflector(),moduleRef={get(key){return key===Reflector?reflector:instances.get(key);}},logger={setContext(){}};
  const events=new EventRepository(moduleRef,{getWorker:()=> 'microservices'},logger);events.setup({services:[IphoneBackupReconciliationService,JobService,NotificationService,TelemetryService]});
  Object.defineProperty(jobs,'eventRepository',{value:events});Object.defineProperty(jobs,'jobRepository',{value:{async run(job){trace.push(['handler',f.group,job.name]);if(f.handlerError)throw new Error('background fixture handler failure');return f.outcome||undefined;},async queue(item){queued.push(item);},async queueAll(items){queued.push(...items);}}});
  Object.defineProperty(jobs,'assetJobRepository',{value:new Proxy({},{get(){throw new Error('Unexpected background asset ledger');}})});Object.defineProperty(jobs,'logger',{value:{error(){throw new Error('Unexpected background ledger error');}}});
  let error='';try{await events.emit('JobRun','backgroundTask',{name:f.job,data:{fixture:true}},{attempt:1,maxAttempts:2});}catch(cause){error=cause.message;}
  assert.deepEqual(queued,[]);if(f.name==='UserSyncUsage-exception')assert.deepEqual(trace,[['start'],['handler','Maintenance','UserSyncUsage'],['admin'],['log'],['error'],['complete']]);
  cases.push({...f,setup,trace,metrics,error});
 }}finally{await db.destroy();await pool.end();}
 fs.writeFileSync('/tmp/worker-background-original.json',JSON.stringify({kind:'original_worker_background_lifecycle',cases}));console.log(JSON.stringify({kind:'original_worker_background_lifecycle',cases:cases.length,taskNames:17}));
}
main().catch(error=>{console.error(error);process.exitCode=1;});
