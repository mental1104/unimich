/** 完整迁移测试库中的六路元数据完成事件；真实原监听者/SQL/BullMQ，对照Go且不访问媒体。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),{promisify}=require('node:util'),execFile=promisify(require('node:child_process').execFile),{createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {Pool}=r('pg'),{Kysely}=r('kysely'),{getKyselyConfig}=r('./dist/utils/database.js'),{Queue,Worker}=r('bullmq'),{getQueueToken}=r('@nestjs/bullmq'),{Reflector}=r('@nestjs/core'),Redis=r('ioredis'),{EventRepository}=r('./dist/repositories/event.repository.js'),{JobRepository}=r('./dist/repositories/job.repository.js'),{AssetJobRepository}=r('./dist/repositories/asset-job.repository.js'),{WorkflowRepository}=r('./dist/repositories/workflow.repository.js'),{TimelineDateService}=r('./dist/services/timeline-date.service.js'),{IphoneBackupReconciliationService}=r('./dist/services/iphone-backup-reconciliation.service.js'),{StackService}=r('./dist/services/stack.service.js'),{StorageTemplateService}=r('./dist/services/storage-template.service.js'),{WorkflowExecutionService}=r('./dist/services/workflow-execution.service.js'),{DISABLED_JOB_QUEUES}=r('./dist/constants.js');
const owner='20000000-0000-4000-8000-000000000001',library='30000000-0000-4000-8000-000000000001',root='/synthetic-1970/uploads',historical='/synthetic-1970/historical',queueNames=['nikonPairing','storageTemplateMigration','thumbnailGeneration','workflow','fork-timeline-date-freeze','fork-iphone-references'];
const{NotificationService}=r('./dist/services/notification.service.js'),{AssetRepository}=r('./dist/repositories/asset.repository.js'),{WebsocketRepository}=r('./dist/repositories/websocket.repository.js'),{Server}=r('socket.io'),{createAdapter}=r('@socket.io/redis-adapter'),parser=createRequire(r.resolve('@socket.io/redis-adapter'))('notepack.io');
let packets=[],packetFailure;
/** settlePackets 等待预期正向消息经真实Redis到达；无消息场景仍在完整事件/SQL结束后进行回读。 */
async function settlePackets(expected){for(let n=0;n<200&&packets.length<expected;n++)await new Promise(resolve=>setTimeout(resolve,5));if(packetFailure)throw packetFailure;assert.equal(packets.length,expected,'Unexpected metadata notification count');}
/** id 为本轮合成序号生成稳定UUID，避免随机updateId影响time/clip版本比较。 */
function id(n){return '40000000-0000-4000-8000-'+String(n).padStart(12,'0');}
/** snapshot 独立回读所有相关队列与阶段，比较实际payload/选项和代次，不依赖返回值判断派发成功。 */
async function snapshot(pool,queues,redis){const jobs={};for(const[name,q]of Object.entries(queues))jobs[name]=await Promise.all((await q.getJobs(['waiting','prioritized','completed','failed','delayed'],0,-1,true)).map(async j=>({id:j.id,state:await j.getState(),name:j.name,data:j.data,attempts:j.opts.attempts,priority:j.opts.priority??0,removeOnComplete:j.opts.removeOnComplete,removeOnFail:j.opts.removeOnFail??false,backoff:j.opts.backoff??null})));return {jobs,tasks:(await pool.query('SELECT "assetId","taskName",status,attempts,generation,"queuedAt" IS NOT NULL AS queued,"failedAt" IS NOT NULL AS failed,"errorMessage" FROM fork_asset_task_status ORDER BY "assetId","taskName"')).rows,admission:await redis.exists('immich_bull:fork-iphone-references:producer-admission'),assets:(await pool.query('SELECT id,"ownerId","updateId","originalPath",encode(checksum,\'hex\') checksum,"fileCreatedAt","fileModifiedAt","localDateTime" FROM asset ORDER BY id')).rows};}

/** oldReference 由真实Worker完成或失败旧版本，关闭消费者后才触发新事件，避免用手改Redis伪造终态。 */
async function oldReference(queue,f){
 const worker=new Worker('fork-iphone-references',async()=>{if(f.oldFailed)throw Error('synthetic previous reference failure');return {status:f.oldStatus};},{prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379}});
 try{await worker.waitUntilReady();const job=await queue.add('match',{action:'match',id:id(1),updateId:id(99),hasEmbedding:false,generation:4,formatCapability:f.oldFormat??3},{jobId:'match-'+id(1)+'-'+id(99)+'-time',priority:1});let terminal=false;for(let n=0;n<200;n++){if(['completed','failed'].includes(await job.getState())){terminal=true;break;}await new Promise(resolve=>setTimeout(resolve,5));}assert(terminal,'Previous reference did not finish');}finally{await worker.close();}
}

/** oldRaw 用真实Worker准备RAW旧失败/完成状态，旧owner故意不同以验证只有失败任务允许更新payload。 */
async function oldRaw(queue,f){
 const worker=new Worker('nikonPairing',async()=>{if(f.rawFailed)throw Error('synthetic previous RAW failure');return 'success';},{prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379}});
 try{await worker.waitUntilReady();const job=await queue.add('AssetStackNikonPair',{assetId:id(1),ownerId:id(123)},{jobId:id(1),removeOnComplete:false,removeOnFail:false});let terminal=false;for(let n=0;n<200;n++){if(['completed','failed'].includes(await job.getState())){terminal=true;break;}await new Promise(resolve=>setTimeout(resolve,5));}assert(terminal,'Previous RAW did not finish');}finally{await worker.close();}
}
/** prepare 仅清理专属合成关系/队列；保留原迁移和触发器，固定日期控制值避免启动时钟差异。 */
async function prepare(pool,queues,redis,f){
 await pool.query('DROP TRIGGER IF EXISTS fixture_metadata_events_failure ON fork_asset_task_status');
 await pool.query('TRUNCATE cluster_group,"user",asset RESTART IDENTITY CASCADE');
 for(const q of Object.values(queues))await q.obliterate({force:true});
 await redis.del('immich_bull:fork-timeline-date-freeze:control','immich_bull:fork-iphone-references:image-generation','immich_bull:fork-iphone-references:producer-admission');
 await redis.hset('immich_bull:fork-timeline-date-freeze:control',{backfill:'true',activatedAt:'1970-01-01T00:00:00.000Z'});
 if(f.paused)await queues['fork-timeline-date-freeze'].pause();else await queues['fork-timeline-date-freeze'].resume();
 await pool.query('INSERT INTO cluster_group(id) VALUES($1)',[owner]);await pool.query('INSERT INTO "user"(id,email,name,"clusterGroupId") VALUES($1,\'events@example.invalid\',\'synthetic-events\',$1)',[owner]);
 await pool.query('INSERT INTO library(id,"ownerId",name,"importPaths","exclusionPatterns") VALUES($1,$2,\'synthetic-library\',ARRAY[]::text[],ARRAY[]::text[])',[library,owner]);
 const file=f.upload?root+'/a.jpg':historical+'/a.jpg';
 await pool.query('INSERT INTO asset(id,"ownerId","libraryId",type,"originalPath","originalFileName","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm","contentChecksum",thumbhash,"isExternal","isOffline","deletedAt","updateId","createdAt","updatedAt","clientChecksum") VALUES($1,$2,$3,$4,$5,$6,\'1970-01-01\',\'1970-01-01\',\'1970-01-01\',$7,\'sha1\',$8,$9,$10,$11,$12,$13,\'1970-01-01\',\'1970-01-01\',$14)',[id(1),owner,library,f.video?'VIDEO':'IMAGE',file,f.png?'a.png':'a.jpg',Buffer.from('checksum'),f.noContent?null:Buffer.from('content-hash'),f.noThumb?null:f.emptyThumb?Buffer.alloc(0):Buffer.from('thumbhash'),!f.internal,!!f.offline,f.deleted?'1970-01-01':null,id(99),f.emptyClient?Buffer.alloc(0):f.clientChecksum?Buffer.from('client-checksum'):null]);
 if(!f.noMetadata)await pool.query('INSERT INTO asset_job_status("assetId","metadataExtractedAt") VALUES($1,\'1970-01-01\')',[id(1)]);
 if(!f.noPreview)await pool.query('INSERT INTO asset_file("assetId",type,path,"isEdited") VALUES($1,\'preview\',\'/synthetic-1970/preview.jpg\',false)',[id(1)]);
 if(f.trusted)await pool.query('INSERT INTO fork_iphone_upload_origin("assetId","originalPath",checksum,snapshot) VALUES($1,$2,$3,\'{}\'::jsonb)',[id(1),file,Buffer.from('content-hash')]);
 await pool.query('INSERT INTO workflow(id,"ownerId",trigger,enabled,"createdAt") VALUES($1,$3,\'AssetMetadataExtraction\',true,\'1970-01-02\'),($2,$3,\'AssetMetadataExtraction\',false,\'1970-01-01\')',[id(9001),id(9002),owner]);
 if(f.busy)await redis.set('immich_bull:fork-iphone-references:producer-admission','foreign-test-token','PX',60000);
 if(f.generation)await redis.set('immich_bull:fork-iphone-references:image-generation',String(f.generation));
 if(f.oldStatus||f.oldFailed)await oldReference(queues['fork-iphone-references'],f);
 if(f.rawFailed||f.rawCompleted)await oldRaw(queues.nikonPairing,f);
 if(f.embedding)await pool.query('INSERT INTO smart_search("assetId",embedding) VALUES($1,array_fill(0::real,ARRAY[512])::vector)',[id(1)]);
 if(f.referenceBudget)await queues['fork-iphone-references'].addBulk(Array.from({length:400},(_,n)=>({name:'match',data:{id:id(10000+n)},opts:{jobId:'budget-'+n,priority:1}})));
 if(f.budget){const q=queues['fork-timeline-date-freeze'];await q.addBulk(Array.from({length:100},(_,n)=>({name:'freeze-date',data:{id:id(100+n)},opts:{jobId:id(100+n)}})));}
 if(f.failStage)await pool.query(`CREATE TRIGGER fixture_metadata_events_failure BEFORE INSERT ON fork_asset_task_status FOR EACH ROW WHEN(NEW."taskName"='${f.failStage}') EXECUTE FUNCTION fixture_metadata_events_failure()`);
 if(f.richNotification){
  await pool.query('INSERT INTO asset_exif("assetId","fileSizeInByte","dateTimeOriginal",make,description) VALUES($1,0,\'1970-02-03\',\'Synthetic Camera\',\'synthetic description\')',[id(1)]);
  await pool.query('INSERT INTO tag(id,"userId",value,"createdAt","updatedAt") VALUES($1,$3,\'parent/child\',\'1970-01-01\',\'1970-01-01\'),($2,$3,\'parent\',\'1970-01-01\',\'1970-01-01\')',[id(300),id(301),owner]);
  await pool.query('INSERT INTO tag_asset("assetId","tagId") VALUES($1,$2),($1,$3)',[id(1),id(300),id(301)]);
  await pool.query('INSERT INTO person_group(id,"clusterGroupId") VALUES($1,$3),($2,$3)',[id(400),id(401),owner]);
  await pool.query('INSERT INTO person("ownerId","personGroupId",name,"isHidden","isFavorite",color,"birthDate","updatedAt") VALUES($1,$2,\'Hidden but visible face\',true,true,\'#abcdef\',\'1969-01-02\',\'1970-01-01\'),($1,$3,\'Invisible face\',false,false,NULL,NULL,\'1970-01-01\')',[owner,id(400),id(401)]);
  await pool.query('INSERT INTO asset_face(id,"assetId","personGroupId","isVisible") VALUES($1,$4,$5,true),($2,$4,$5,true),($3,$4,$6,false)',[id(500),id(501),id(502),id(1),id(400),id(401)]);
 }
}
/** main 由原EventRepository按服务注册顺序发现真实六监听者；每个场景在同一初始持久状态各跑原/Go一次。 */
async function main(){
 assert.equal(process.env.UNIMICH_WORKER_METADATA_EVENTS_TEST,'isolated');const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 Object.assign(process.env,{IMMICH_FORK_IPHONE_BACKUP_LIBRARY_ID:library,IMMICH_FORK_IPHONE_BACKUP_ROOT:root,IMMICH_FORK_IPHONE_BACKUP_HISTORICAL_ROOT:historical});
 const pool=new Pool({connectionString:url.toString()}),db=new Kysely(getKyselyConfig({connectionType:'url',url:url.toString()})),redis=new Redis({host:'127.0.0.1',port:6379}),queues={};
 const publisher=new Redis({host:'127.0.0.1',port:6379}),adapterSubscriber=new Redis({host:'127.0.0.1',port:6379}),observer=new Redis({host:'127.0.0.1',port:6379}),io=new Server(require('node:http').createServer());io.adapter(createAdapter(publisher,adapterSubscriber));
 observer.on('pmessageBuffer',(_pattern,channel,raw)=>{try{const packet=parser.decode(raw);assert.equal(channel.toString(),'socket.io#/#'+owner+'#');assert.deepEqual(packet[2],{rooms:[owner],except:[],flags:{}});packets.push(JSON.parse(JSON.stringify(packet[1].data)));}catch(error){packetFailure=error;}});await observer.psubscribe('socket.io#/#*');
 for(const name of queueNames){const options=name==='fork-iphone-references'?{attempts:1,removeOnComplete:false,removeOnFail:false,stackTraceLimit:0}:name==='fork-timeline-date-freeze'?{attempts:3,backoff:{type:'exponential',delay:5000},removeOnComplete:{age:86400,count:1000},removeOnFail:false,stackTraceLimit:0}:{attempts:1,removeOnComplete:true,removeOnFail:false};queues[name]=new Queue(name,{prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379},defaultJobOptions:options});}
 const referenceClient=await queues['fork-iphone-references'].getBackend().client;
 referenceClient.defineCommand('forkIphoneAdmitReferences',{numberOfKeys:1,lua:"if redis.call('SET', KEYS[1], ARGV[1], 'NX', 'PX', 60000) then return 1 else return 0 end"});referenceClient.defineCommand('forkIphoneReleaseReferences',{numberOfKeys:1,lua:"if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) else return 0 end"});
 const logger={setContext(){},log(){},error(){},warn(){},debug(){},verbose(){}},cases=[{name:'normal'},{name:'source-null',source:null},{name:'sidecar-write',source:'sidecar-write'},{name:'png',png:true},{name:'raw-video',video:true,raw:true},{name:'template-enabled',template:true},{name:'timeline-disabled',timeline:false},{name:'timeline-paused',paused:true},{name:'timeline-budget',budget:true},{name:'reference-historical',references:true},{name:'reference-no-thumb',references:true,noThumb:true},{name:'reference-no-preview',references:true,noPreview:true},{name:'reference-no-metadata',references:true,noMetadata:true},{name:'reference-no-content',references:true,noContent:true},{name:'reference-offline',references:true,offline:true},{name:'reference-deleted',references:true,deleted:true},{name:'reference-internal',references:true,internal:true},{name:'reference-upload-untrusted',references:true,upload:true},{name:'reference-upload-trusted',references:true,upload:true,trusted:true},{name:'reference-busy',references:true,busy:true},{name:'reference-generation',references:true,generation:7},{name:'raw-stage-failure',failStage:'raw-pairing'},{name:'thumbnail-stage-failure',failStage:'thumbnail-generation'}],receipts=[];
 cases.push({name:'reference-index-generation-advanced',references:true,generation:5,oldStatus:'unmatched'},{name:'reference-index-generation-same',references:true,generation:4,oldStatus:'unmatched'},{name:'reference-conflict-generation-advanced',references:true,generation:5,oldStatus:'conflict'},{name:'reference-format-upgrade',references:true,oldStatus:'unsupported',oldFormat:1},{name:'reference-current-format-retained',references:true,oldStatus:'unsupported',oldFormat:3},{name:'reference-failed-retained',references:true,generation:5,oldFailed:true},{name:'reference-clip-key',references:true,embedding:true},{name:'reference-400-budget',references:true,referenceBudget:true});
 cases.push({name:'raw-failed-stable-recovery',rawFailed:true},{name:'raw-completed-retained',rawCompleted:true});
 cases.push({name:'sidecar-empty-buffers',source:'sidecar-write',emptyThumb:true,emptyClient:true},{name:'sidecar-client-checksum',source:'sidecar-write',clientChecksum:true},{name:'sidecar-offline-original-checksum',source:'sidecar-write',clientChecksum:true,offline:true});
 cases.push({name:'sidecar-rich-notification',source:'sidecar-write',richNotification:true},{name:'normal-rich-no-notification',richNotification:true},{name:'sidecar-video-notification',source:'sidecar-write',video:true},{name:'sidecar-notification-before-stage-fault',source:'sidecar-write',failStage:'thumbnail-generation'});
 try{
 const ledger=(await pool.query('SELECT * FROM kysely_migrations ORDER BY name')).rows;assert.equal(ledger.length,130);
 await pool.query(`CREATE OR REPLACE FUNCTION fixture_metadata_events_failure() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'synthetic metadata event stage failure';END$$`);
 for(const f of cases){
  packets=[];await prepare(pool,queues,redis,f);const assetsBefore=(await snapshot(pool,queues,redis)).assets;
  if(f.template)DISABLED_JOB_QUEUES.delete('storageTemplateMigration');else DISABLED_JOB_QUEUES.add('storageTemplateMigration');
  const tasks=new AssetJobRepository(db),jobs=Object.create(JobRepository.prototype),handlerMap={AssetStackNikonPair:{queueName:'nikonPairing'},StorageTemplateMigrationSingle:{queueName:'storageTemplateMigration'},AssetGenerateThumbnails:{queueName:'thumbnailGeneration'},WorkflowAssetTrigger:{queueName:'workflow'}};
  Object.defineProperties(jobs,{logger:{value:logger},handlers:{value:handlerMap},moduleRef:{value:{get(token){if(token===AssetJobRepository)return tasks;for(const[name,q]of Object.entries(queues))if(token===getQueueToken(name))return q;throw Error('Unknown fixture dependency');}}}});
  const{events,timeline}=require('/tmp/worker-metadata-event-fixture-helpers.cjs').createMetadataEventListeners(db,queues,logger,jobs,tasks,io,{timeline:f.timeline!==false,references:!!f.references});
  let error='';try{await events.emit('AssetMetadataExtracted',{assetId:id(1),userId:owner,isRaw:!!f.raw,...('source'in f?{source:f.source}:{})});}catch(e){error=e.message;}if(timeline.reconciliation)await timeline.reconciliation;
  await settlePackets(f.source==='sidecar-write'?1:0);const expected={Error:error,state:await snapshot(pool,queues,redis),packets:structuredClone(packets)};assert.deepEqual(expected.state.assets,assetsBefore);
  packets=[];await prepare(pool,queues,redis,f);fs.writeFileSync('/tmp/worker-metadata-events-input.json',JSON.stringify({Asset:{ID:id(1),OwnerID:owner,IsRaw:!!f.raw},...('source'in f?{Source:f.source}:{}),TimelineEnabled:f.timeline!==false,ReferencesEnabled:!!f.references,TemplateEnabled:!!f.template,Library:library,Root:root,Historical:historical}));
  await execFile('/tmp/worker-metadata-events.test',['-test.run','^TestWorkerMetadataEventsDifferential$','-test.v'],{timeout:40000,env:process.env});
  await settlePackets(f.source==='sidecar-write'?1:0);const actual={...JSON.parse(fs.readFileSync('/tmp/worker-metadata-events-result.json')),state:await snapshot(pool,queues,redis),packets:structuredClone(packets)};
  try{assert.deepEqual(actual,expected);}catch(e){console.error(JSON.stringify({case:f.name,expected,actual},null,2));throw e;}
  receipts.push({name:f.name,error:expected.Error});console.log(JSON.stringify({case:f.name,passed:true}));
 }
 assert.deepEqual((await pool.query('SELECT * FROM kysely_migrations ORDER BY name')).rows,ledger);fs.writeFileSync('/tmp/worker-metadata-events-receipt.json',JSON.stringify({cases:receipts,sourceCalls:cases.length,goCalls:cases.length,migrations:130,realPostgreSQL:true,realBullMQ:true,originalEventDiscovery:true,listenerCount:6,registrationCoverageChecked:true,realSocketIORedis:true,assetIdentityUnchanged:true,migrationLedgerUnchanged:true,fullWorkerAcceptance:false},null,2));
 }finally{DISABLED_JOB_QUEUES.add('storageTemplateMigration');for(const q of Object.values(queues))await q.close();await io.close();await publisher.quit();await adapterSubscriber.quit();await observer.quit();await redis.quit();await db.destroy();await pool.end();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
