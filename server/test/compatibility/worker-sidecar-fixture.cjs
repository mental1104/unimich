/** 在隔离 PG/Valkey 与合成目录内运行原候选生成/检查；original 生成参照，prepare/check 核验每个 Go 场景。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),crypto=require('node:crypto'),{createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {execFileSync}=require('node:child_process');
const {Pool}=r('pg'),{Kysely}=r('kysely'),{getKyselyConfig}=r('./dist/utils/database.js'),{Queue}=r('bullmq'),{getQueueToken}=r('@nestjs/bullmq');
const {MetadataService}=r('./dist/services/metadata.service.js'),{AssetJobRepository}=r('./dist/repositories/asset-job.repository.js'),{AssetRepository}=r('./dist/repositories/asset.repository.js'),{StorageRepository}=r('./dist/repositories/storage.repository.js'),{JobRepository}=r('./dist/repositories/job.repository.js');
const root='/tmp/unimich-worker-sidecar-fixture',id='00000000-0000-4000-8000-000000000001',other='00000000-0000-4000-8000-000000000002';
/** quote 仅将本轮合成 SQL 字面量转义，不接受用户 SQL 或插值执行 shell。 */
function quote(value){return "'"+String(value).replaceAll("'","''")+"'";}
/** snapshot 读取 sidecar 等实际引用和全部队列任务；排序仅用于跨客户端比较，不声称业务指定排序。 */
async function snapshot(pool,queue){const files=(await pool.query('SELECT "assetId",type,path,"isEdited","isProgressive" FROM asset_file ORDER BY "assetId",type,"isEdited"')).rows;const jobs=await queue.getJobs(['waiting'],0,-1,true);return {files,jobs:jobs.map(job=>({name:job.name,data:job.data,attempts:job.opts.attempts,removeOnComplete:job.opts.removeOnComplete,removeOnFail:job.opts.removeOnFail??false}))};}
/** mediaHash 只摘要本轮合成目录普通文件/链接；检查业务不得改原片或 sidecar 内容。 */
function mediaHash(){const rows=[];for(const name of fs.readdirSync(root).sort()){const file=path.join(root,name),stat=fs.lstatSync(file);rows.push([name,stat.isSymbolicLink()?fs.readlinkSync(file):stat.isDirectory()?'directory':crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex')]);}return rows;}
/** prepare 仅在固定隔离根重建合成文件并执行参照 schema，清空的是本轮专属 sidecar 队列。 */
async function prepare(f,pool,queue){assert.equal(root,'/tmp/unimich-worker-sidecar-fixture');fs.rmSync(root,{recursive:true,force:true});fs.mkdirSync(root);for(const item of f.media){const file=path.join(root,item.name);assert.equal(path.dirname(file),root);if(item.directory)fs.mkdirSync(file);else if(item.link)fs.symlinkSync(path.join(root,item.link),file);else fs.writeFileSync(file,item.value||'synthetic-1970');}await queue.obliterate({force:true});await pool.query(f.setup);}
/** main 先验证显式标记和专属 loopback 库，再运行原方法；每个原用例执行两次验证重入结果。 */
async function main(){
 assert.equal(process.env.UNIMICH_WORKER_SIDECAR_TEST,'isolated');const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const pool=new Pool({connectionString:url.toString()}),db=new Kysely(getKyselyConfig({connectionType:'url',url:url.toString()})),queue=new Queue('sidecar',{prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379},defaultJobOptions:{attempts:1,removeOnComplete:true,removeOnFail:false}});
 try{const action=process.argv[2]||'original';if(action==='validate-go'){
  const reference=JSON.parse(fs.readFileSync('/tmp/worker-sidecar-original.json'));assert.equal(reference.cases.length,28);
  // 单个 Node 进程逐场景准备/独立回读，Go 测试仍每场景新进程；避免重复加载整套原服务依赖。
  for(let index=0;index<reference.cases.length;index++){const f=reference.cases[index];await prepare(f,pool,queue);
   process.stdout.write(execFileSync('/tmp/worker-sidecar.test',['-test.run','^TestWorkerSidecarProtocolCase$','-test.v'],{encoding:'utf8',timeout:30000,env:{...process.env,UNIMICH_WORKER_SIDECAR_CASE:String(index)}}));
   assert.deepEqual(await snapshot(pool,queue),f.steps.at(-1).state);assert.deepEqual(mediaHash(),f.mediaHash);console.log(JSON.stringify({phase:'independent-sidecar-check',name:f.name,tasks:f.steps.at(-1).state.jobs.length}));
  }return;
 }if(action!=='original'){
  const reference=JSON.parse(fs.readFileSync('/tmp/worker-sidecar-original.json')),index=Number(process.argv[3]);assert(Number.isInteger(index)&&index>=0&&index<reference.cases.length);const f=reference.cases[index];
  if(action==='prepare'){await prepare(f,pool,queue);return;}assert.equal(action,'check');assert.deepEqual(await snapshot(pool,queue),f.steps.at(-1).state);assert.deepEqual(mediaHash(),f.mediaHash);console.log(JSON.stringify({phase:'independent-sidecar-check',name:f.name,tasks:f.steps.at(-1).state.jobs.length}));return;
 }
 const definitions=[
  {name:'missing',missing:true},{name:'no-sidecar'},{name:'same-existing',old:'custom.xmp',media:[{name:'custom.xmp'}]},
  {name:'discover-double-extension',media:[{name:'photo.jpg.xmp'}]},{name:'discover-replaced-extension',media:[{name:'photo.xmp'}]},
  {name:'existing-precedence',old:'custom.xmp',media:[{name:'custom.xmp'},{name:'photo.jpg.xmp'},{name:'photo.xmp'}]},
  {name:'double-extension-precedence',media:[{name:'photo.jpg.xmp'},{name:'photo.xmp'}]},
  {name:'old-gone-fallback',old:'gone.xmp',media:[{name:'photo.xmp'}]},
  {name:'old-gone-delete-all',old:'gone.xmp',edited:true},{name:'edited-only-ignored',edited:true},
  {name:'empty-old-reference',old:''},{name:'readable-directory',media:[{name:'photo.jpg.xmp',directory:true}]},
  {name:'readable-symlink',media:[{name:'target.xmp'},{name:'photo.jpg.xmp',link:'target.xmp'}]},
  {name:'broken-symlink-fallback',media:[{name:'photo.jpg.xmp',link:'missing'},{name:'photo.xmp'}]},
  {name:'dotfile',original:'.photo',media:[{name:'.photo.xmp'}]},
  {name:'multi-dot-file',original:'photo.raw.jpg',media:[{name:'photo.raw.xmp'}]},
  {name:'hidden-and-deleted',hidden:true,deleted:true,media:[{name:'photo.xmp'}]},
  {name:'save-failure',media:[{name:'photo.xmp'}],fail:'save'},{name:'delete-failure',old:'gone.xmp',fail:'delete'},
  {name:'queue-default',job:'SidecarQueueAll'},{name:'queue-force',job:'SidecarQueueAll',force:true},
  {name:'queue-false',job:'SidecarQueueAll',force:false},{name:'queue-null',job:'SidecarQueueAll',force:null},
  {name:'queue-truthy-object',job:'SidecarQueueAll',force:{}},{name:'queue-1000',job:'SidecarQueueAll',count:1000},
  {name:'queue-1001',job:'SidecarQueueAll',count:1001},{name:'queue-2001',job:'SidecarQueueAll',count:2001},
  {name:'queue-second-batch-fails',job:'SidecarQueueAll',count:1001,failBatch:2},
 ];
 const cases=[];
 for(const f of definitions){
  f.job||='SidecarCheck';f.media=[{name:'original-sentinel',value:'unchanged-original'},...(f.media||[])];f.data=f.job==='SidecarCheck'?{id}:{force:f.force};
  f.setup='DROP SCHEMA public CASCADE;CREATE SCHEMA public;CREATE TABLE asset(id uuid PRIMARY KEY,"originalPath" text NOT NULL,"deletedAt" timestamptz,visibility text);CREATE TABLE asset_file(id uuid DEFAULT gen_random_uuid(),"assetId" uuid NOT NULL,type text,path text,"isEdited" bool DEFAULT false,"isProgressive" bool DEFAULT false,UNIQUE("assetId",type,"isEdited"));';
  if(f.job==='SidecarQueueAll'){
   const count=f.count??3;f.setup+=`INSERT INTO asset SELECT ('00000000-0000-4000-8000-'||lpad(i::text,12,'0'))::uuid,${quote(root+'/photo.jpg')},CASE WHEN i%2=0 THEN now() END,CASE WHEN i%2=0 THEN 'hidden' ELSE 'timeline' END FROM generate_series(1,${count})i;`;
   if(!f.count)f.setup+=`INSERT INTO asset_file("assetId",type,path,"isEdited")VALUES(${quote(id)},'sidecar',${quote(root+'/edited.xmp')},true);`;
  }else if(!f.missing){f.setup+=`INSERT INTO asset VALUES(${quote(id)},${quote(root+'/'+(f.original||'photo.jpg'))},${f.deleted?'now()':'NULL'},${quote(f.hidden?'hidden':'timeline')});`;}
  if(f.job==='SidecarCheck')f.setup+=`INSERT INTO asset VALUES(${quote(other.slice(0,-1)+'f')},${quote(root+'/unrelated.jpg')},NULL,'timeline');INSERT INTO asset_file("assetId",type,path)VALUES(${quote(other.slice(0,-1)+'f')},'preview',${quote(root+'/keep-preview.jpg')});`;
  if(f.old!==undefined)f.setup+=`INSERT INTO asset_file("assetId",type,path,"isProgressive")VALUES(${quote(id)},'sidecar',${quote(f.old===''?'':root+'/'+f.old)},true);`;
  if(f.edited)f.setup+=`INSERT INTO asset_file("assetId",type,path,"isEdited")VALUES(${quote(id)},'sidecar',${quote(root+'/edited.xmp')},true);`;
  if(f.fail)f.setup+=`CREATE FUNCTION fixture_fail() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'sidecar fixture ${f.fail} failure';END$$;CREATE TRIGGER fixture_fail BEFORE ${f.fail==='save'?'INSERT OR UPDATE':'DELETE'} ON asset_file FOR EACH ROW EXECUTE FUNCTION fixture_fail();`;
  await prepare(f,pool,queue);const baseline=mediaHash(),checks=[],batches=[];
  const source=new AssetJobRepository(db),assets=new AssetRepository(db),storage=new StorageRepository({setContext(){}}),originalJobs=Object.create(JobRepository.prototype);
  Object.defineProperty(originalJobs,'handlers',{value:{SidecarCheck:{queueName:'sidecar'}}});Object.defineProperty(originalJobs,'moduleRef',{value:{get(token){assert.equal(token,getQueueToken('sidecar'));return queue;}}});
  const service=Object.create(MetadataService.prototype),logger={debug(){},verbose(){},warn(){},log(){}};
  for(const [key,value]of Object.entries({logger,assetJobRepository:source,assetRepository:assets,storageRepository:{async checkFileExists(file,mode){checks.push(file);return storage.checkFileExists(file,mode);}},jobRepository:{async queueAll(jobs){batches.push(jobs.length);if(f.failBatch===batches.length)throw Error('sidecar fixture enqueue failure');return originalJobs.queueAll(jobs);}}}))Object.defineProperty(service,key,{value});
  f.steps=[];for(let step=0;step<2;step++){checks.length=0;batches.length=0;let outcome='',error='';try{outcome=(await service[f.job==='SidecarCheck'?'handleSidecarCheck':'handleQueueSidecar'](f.data))??'';}catch(e){error=e.message;}f.steps.push({outcome,error,checks:[...checks],batches:[...batches],state:await snapshot(pool,queue)});}
  f.mediaHash=mediaHash();assert.deepEqual(f.mediaHash,baseline);cases.push(f);
 }
 fs.writeFileSync('/tmp/worker-sidecar-original.json',JSON.stringify({kind:'original_worker_sidecar_selection',cases}));console.log(JSON.stringify({kind:'original_worker_sidecar_selection',cases:cases.length,steps:cases.length*2}));
 }finally{await queue.close();await db.destroy();await pool.end();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
