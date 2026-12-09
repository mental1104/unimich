/** 在专属 PG/Valkey 对照原 onDone 和真实元数据生产/失败恢复；不运行照片元数据消费者。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),{execFileSync}=require('node:child_process'),{createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {Pool}=r('pg'),{Kysely}=r('kysely'),{getKyselyConfig}=r('./dist/utils/database.js'),{Queue,Worker}=r('bullmq'),{getQueueToken}=r('@nestjs/bullmq'),{JobService}=r('./dist/services/job.service.js'),{JobRepository}=r('./dist/repositories/job.repository.js'),{AssetJobRepository}=r('./dist/repositories/asset-job.repository.js');
const NativeDate=Date,now='2026-12-08T00:00:00.123Z',fixed=NativeDate.parse(now),id='00000000-0000-4000-8000-000000000001';
/** FixtureDate 只固定无参当前时刻，保留带参数据库日期解析；等待期限使用 NativeDate。 */
class FixtureDate extends NativeDate{constructor(...args){if(args.length)super(...args);else super(fixed);}static now(){return fixed;}}
global.Date=FixtureDate;
/** quote 只转义本轮已构造的合成 SQL 字面量，不加载生产配置或凭据。 */
function quote(value){return "'"+String(value).replaceAll("'","''")+"'";}
/** ledger 独立读取派发状态、代次和时间存在性；queuedAt 精确到原毫秒，其他时间仅验证保留/清除。 */
async function ledger(pool){return(await pool.query(`SELECT "assetId","taskName",status,attempts,generation,to_char("queuedAt" AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')AS "queuedAt","startedAt" IS NOT NULL AS "hasStarted","completedAt" IS NOT NULL AS "hasCompleted","failedAt" IS NOT NULL AS "hasFailed","updatedAt" IS NOT NULL AS "hasUpdated","errorMessage" FROM fork_asset_task_status ORDER BY "taskName"`)).rows;}
/** jobs 用原 Node BullMQ 逐任务读取真实状态和持久化选项，不以生产方法返回值代替入队证据。 */
async function jobs(queue){const rows=await queue.getJobs(['waiting','prioritized','failed','completed','delayed'],0,-1,true);const result=[];for(const job of rows)result.push({id:job.id,name:job.name,data:job.data,state:await job.getState(),attemptsMade:job.attemptsMade,priority:job.opts.priority||0,attempts:job.opts.attempts,removeOnComplete:job.opts.removeOnComplete,removeOnFail:job.opts.removeOnFail??false});return result;}
/** prepare 清空本轮专属队列并重建独立 schema，再用真实 Node worker 制造保留的 failed/completed。 */
async function prepare(f,pool,queue){await queue.obliterate({force:true});await pool.query(f.setup);if(!f.existing)return;
 await queue.add('AssetExtractMetadata',{id,source:'old',force:false,assetType:'IMAGE'},{jobId:id,attempts:1,priority:f.existing==='waiting'?0:7,removeOnComplete:false,removeOnFail:false,delay:f.existing==='delayed'?3600000:0});
 if(!['failed','completed'].includes(f.existing))return;
 const worker=new Worker('metadataExtraction',async()=>{if(f.existing==='failed')throw Error('synthetic old metadata failure');},{prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379}});worker.on('error',error=>{throw error;});
 try{const end=NativeDate.now()+5000;while(await queue.getJobState(id)!==f.existing){assert(NativeDate.now()<end,'Original seed worker timed out');await new Promise(resolve=>setTimeout(resolve,5));}}finally{await worker.close();}
}
/** main 只在显式 loopback 隔离库执行；Node 与 Go 都使用真实 PG 和 BullMQ，入队故障为明确端口注入。 */
async function main(){assert.equal(process.env.UNIMICH_WORKER_SIDECAR_FOLLOWUP_TEST,'isolated');const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const pool=new Pool({connectionString:url.toString()}),db=new Kysely(getKyselyConfig({connectionType:'url',url:url.toString()})),queue=new Queue('metadataExtraction',{prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379},defaultJobOptions:{attempts:1,removeOnComplete:true,removeOnFail:false}});
 try{const action=process.argv[2]||'original';if(action==='validate-go'){const reference=JSON.parse(fs.readFileSync('/tmp/worker-sidecar-followup-original.json'));assert.equal(reference.cases.length,26);for(let index=0;index<reference.cases.length;index++){const f=reference.cases[index];await prepare(f,pool,queue);process.stdout.write(execFileSync('/tmp/worker-sidecar-followup.test',['-test.run','^TestWorkerSidecarFollowUpProtocolCase$','-test.v'],{encoding:'utf8',timeout:30000,env:{...process.env,UNIMICH_WORKER_SIDECAR_FOLLOWUP_CASE:String(index)}}));assert.deepEqual({ledger:await ledger(pool),jobs:await jobs(queue)},f.steps.at(-1).state);console.log(JSON.stringify({phase:'independent-sidecar-followup-check',name:f.name}));}return;}
 assert.equal(action,'original');const definitions=[
 {name:'check-image'},{name:'check-video',type:'VIDEO'},{name:'check-skipped',outcome:'skipped'},{name:'write-image',job:'SidecarWrite'},{name:'write-video',job:'SidecarWrite',type:'VIDEO'},
 {name:'check-extensions',extras:true},{name:'write-extensions',job:'SidecarWrite',extras:true},{name:'override-type-force',extras:true,type:'VIDEO'},
 {name:'queue-all-success',job:'SidecarQueueAll'},{name:'queue-all-skipped',job:'SidecarQueueAll',outcome:'skipped'},{name:'failed-no-followup',outcome:'failed'},{name:'void-no-followup',outcome:''},
 {name:'asset-deleted-before-followup',missing:true},{name:'ledger-failure',failLedger:true},{name:'enqueue-failure',enqueueFail:true},{name:'failure-mark-also-fails',enqueueFail:true,failFailure:true},
 ...['queued','running','completed','failed','skipped'].map(status=>({name:'force-status-'+status,status})),
 ...['waiting','failed','completed','delayed'].map(existing=>({name:'existing-job-'+existing,existing,type:'VIDEO',job:'SidecarWrite'})),
 {name:'typed-api-recovery-regression',typed:true,existing:'failed'},
 ];const cases=[];
 for(const f of definitions){f.job||='SidecarCheck';f.outcome=Object.hasOwn(f,'outcome')?f.outcome:'success';f.now=now;f.data={id,...(f.extras?{source:'input-source',assetType:'WRONG',force:false,notify:true,nested:{value:'synthetic-1970'},extra:null}:{})};
 f.setup='DROP SCHEMA public CASCADE;CREATE SCHEMA public;CREATE TABLE asset(id uuid PRIMARY KEY,type text NOT NULL);CREATE TABLE fork_asset_task_status("assetId" uuid REFERENCES asset(id),"taskName" varchar,status varchar,attempts integer DEFAULT 0,generation integer DEFAULT 1,"queuedAt" timestamptz,"startedAt" timestamptz,"completedAt" timestamptz,"failedAt" timestamptz,"updatedAt" timestamptz DEFAULT now(),"errorMessage" text,PRIMARY KEY("assetId","taskName"));';
 if(!f.missing)f.setup+=`INSERT INTO asset VALUES(${quote(id)},${quote(f.type||'IMAGE')});INSERT INTO fork_asset_task_status VALUES(${quote(id)},'untouched','completed',9,12,'2020-01-01','2020-01-01','2020-01-01',NULL,'2020-01-01',NULL);`;
 if(f.status)f.setup+=`INSERT INTO fork_asset_task_status VALUES(${quote(id)},'metadata-extraction',${quote(f.status)},2,4,'2020-01-01','2020-01-01','2020-01-01','2020-01-01','2020-01-01','old-error');`;
 if(f.failLedger||f.failFailure)f.setup+=`CREATE FUNCTION fixture_fail()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN IF ${f.failLedger?'TRUE':"NEW.status='failed'"} THEN RAISE EXCEPTION 'sidecar follow-up fixture ledger failure';END IF;RETURN NEW;END$$;CREATE TRIGGER fixture_fail BEFORE INSERT OR UPDATE ON fork_asset_task_status FOR EACH ROW EXECUTE FUNCTION fixture_fail();`;
 await prepare(f,pool,queue);const source=new AssetJobRepository(db),repo=Object.create(JobRepository.prototype),proxy=f.enqueueFail?new Proxy(queue,{get(target,key){if(key==='add')return()=>{throw Error('sidecar follow-up fixture enqueue failure');};const value=Reflect.get(target,key);return typeof value==='function'?value.bind(target):value;}}):queue;
 Object.defineProperty(repo,'handlers',{value:{AssetExtractMetadata:{queueName:'metadataExtraction'}}});Object.defineProperty(repo,'moduleRef',{value:{get(token){if(token===AssetJobRepository)return source;assert.equal(token,getQueueToken('metadataExtraction'));return proxy;}}});
 const trace=[],service=Object.create(JobService.prototype);Object.defineProperty(service,'assetJobRepository',{value:{async getAssetType(value){trace.push('type');return source.getAssetType(value);}}});Object.defineProperty(service,'jobRepository',{value:{async queue(item){trace.push('dispatch');return repo.queue(item);}}});
 f.steps=[];for(let step=0;step<2;step++){trace.length=0;let error='';try{if(['success','skipped'].includes(f.outcome))await service.onDone({name:f.job,data:f.data},f.outcome);}catch(e){error=e.message;}f.steps.push({error,trace:[...trace],state:{ledger:await ledger(pool),jobs:await jobs(queue)}});}cases.push(f);
 }
 assert.equal(cases.length,26);fs.writeFileSync('/tmp/worker-sidecar-followup-original.json',JSON.stringify({kind:'original_worker_sidecar_followup',cases}));console.log(JSON.stringify({kind:'original_worker_sidecar_followup',cases:cases.length,steps:cases.length*2}));
 }finally{await queue.close();await db.destroy();await pool.end();global.Date=NativeDate;}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
