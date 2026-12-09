/** 在完整迁移测试库比较原applyTaggedFaces与Go；只创建合成人物/脸，不读取照片或真实账号。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),{promisify}=require('node:util'),execFile=promisify(require('node:child_process').execFile),{createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {Pool}=r('pg'),{Kysely}=r('kysely'),{getKyselyConfig}=r('./dist/utils/database.js'),{Queue}=r('bullmq'),{getQueueToken}=r('@nestjs/bullmq'),{MetadataService}=r('./dist/services/metadata.service.js'),{PersonRepository}=r('./dist/repositories/person.repository.js'),{JobRepository}=r('./dist/repositories/job.repository.js');
const owner='20000000-0000-4000-8000-000000000001',group='30000000-0000-4000-8000-000000000001';
/** id 将合成序号映射为可重复UUID，调用数量也必须与原服务一致。 */
function id(n){return '40000000-0000-4000-8000-'+String(n).padStart(12,'0');}
/** tags 根据修改构造实际MWG区域；没有从Go边框计算反推参考值。 */
function tags(change={}){return {Orientation:1,RegionInfo:{AppliedToDimensions:{W:400,H:300,Unit:'pixel'},RegionList:[{Name:'Alice',Type:'Face',Area:{X:0.35,Y:0.6,W:0.2,H:0.3,Unit:'normalized'}}]},...change};}
/** snapshot 独立回读人物身份、边框、原审计触发器和完整队列选项，忽略自动生成的时钟/updateId。 */
async function snapshot(pool,queue){return {
 groups:(await pool.query('SELECT id,"clusterGroupId" FROM person_group ORDER BY id')).rows,
 people:(await pool.query('SELECT "ownerId","personGroupId",name,"isHidden","faceAssetId","thumbnailPath" FROM person ORDER BY "ownerId","personGroupId"')).rows,
 faces:(await pool.query('SELECT id,"assetId","personGroupId","imageWidth","imageHeight","boundingBoxX1","boundingBoxY1","boundingBoxX2","boundingBoxY2","sourceType","isVisible","ownerId","assetVisibility" FROM asset_face ORDER BY id')).rows,
 audit:(await pool.query('SELECT "assetFaceId","assetId" FROM asset_face_audit ORDER BY "assetFaceId"')).rows,
 jobs:(await queue.getJobs(['waiting','prioritized'],0,-1,true)).map(job=>({name:job.name,data:job.data,priority:job.opts.priority,attempts:job.opts.attempts,removeOnComplete:job.opts.removeOnComplete,removeOnFail:job.opts.removeOnFail??false})),
 assets:(await pool.query('SELECT id,"ownerId","originalPath",encode(checksum,\'hex\') checksum,"fileCreatedAt","fileModifiedAt","localDateTime" FROM asset ORDER BY id')).rows
};}
/** prepare 重置本轮合成资源而保留130条迁移及扩展OID；故障只在初始化完成后添加真实SQL触发器。 */
async function prepare(pool,queue,f){
 for(const table of ['person_group','person','asset_face'])await pool.query(`DROP TRIGGER IF EXISTS fixture_metadata_faces_failure ON ${table}`);
 await pool.query('TRUNCATE cluster_group,"user",asset,asset_face_audit RESTART IDENTITY CASCADE');await queue.obliterate({force:true});
 await pool.query('INSERT INTO cluster_group(id) VALUES($1)',[owner]);
 await pool.query('INSERT INTO "user"(id,email,name,"clusterGroupId") VALUES($1,\'faces@example.invalid\',\'synthetic-faces\',$1)',[owner]);
 await pool.query('INSERT INTO asset(id,"ownerId",type,"originalPath","originalFileName","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm") VALUES($1,$2,\'IMAGE\',\'/synthetic-1970/original.jpg\',\'original.jpg\',\'1970-01-01\',\'1970-01-01\',\'1970-01-01\',$3,\'sha1\')',[id(1),owner,Buffer.from('synthetic-faces-checksum')]);
 await pool.query('INSERT INTO person_group(id,"clusterGroupId") VALUES($1,$2)',[group,owner]);
 await pool.query('INSERT INTO person("ownerId","personGroupId",name,"isHidden","thumbnailPath") VALUES($1,$2,$3,$4,\'unchanged-thumbnail\')',[owner,group,f.existingName||'Existing',!!f.hidden]);
 await pool.query('INSERT INTO asset_face(id,"assetId","personGroupId","sourceType") VALUES($1,$3,$4,\'exif\'),($2,$3,$4,\'machine-learning\')',[id(10),id(11),id(1),group]);
 if(f.failTable)await pool.query(`CREATE TRIGGER fixture_metadata_faces_failure BEFORE ${f.failAction||'INSERT'} ON ${f.failTable} FOR EACH ROW EXECUTE FUNCTION fixture_metadata_faces_failure()`);
}
/** main 逐场景各执行一次原服务和Go，独立比较真实持久化状态与错误、UUID消耗，并检查迁移账本不变。 */
async function main(){
 assert.equal(process.env.UNIMICH_WORKER_METADATA_FACES_TEST,'isolated');const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const pool=new Pool({connectionString:url.toString()}),db=new Kysely(getKyselyConfig({connectionType:'url',url:url.toString()})),queue=new Queue('thumbnailGeneration',{prefix:'immich_bull',connection:{host:'127.0.0.1',port:6379},defaultJobOptions:{attempts:1,removeOnComplete:true,removeOnFail:false}}),logger={debug(){},debugFn(){},setContext(){},warn(){},error(){},log(){},verbose(){}};
 const cases=Array.from({length:8},(_,n)=>({name:'orientation-'+(n+1),tags:tags({Orientation:n+1})}));
 cases.push({name:'orientation-absent',tags:tags()},{name:'existing-hidden',existingName:'ALICE',hidden:true,tags:tags()},{name:'unicode-sigma',existingName:'ΟΣ',tags:tags()},{name:'unicode-dotted-i',existingName:'İ',tags:tags()},{name:'duplicate-new-name',tags:tags()},{name:'empty-regions',tags:tags()},{name:'nameless-removes-exif',tags:tags()},{name:'no-region-info',tags:{}},{name:'numeric-strings',tags:tags()},{name:'unclamped-negative',tags:tags()},{name:'arrays-as-coordinates',tags:tags()},{name:'null-coordinate',tags:tags()},{name:'space-name',tags:tags()},{name:'non-face-region',tags:tags()},{name:'non-normalized-unit',tags:tags()},{name:'nan-coordinate',tags:tags()},{name:'infinite-coordinate',tags:tags()},{name:'noninteger-dimension',tags:tags()},{name:'group-sql-fault',failTable:'person_group',tags:tags()},{name:'person-sql-fault',failTable:'person',tags:tags()},{name:'face-sql-fault',failTable:'asset_face',tags:tags()},{name:'reference-sql-fault',failTable:'person',failAction:'UPDATE',tags:tags()});
 delete cases.find(f=>f.name==='orientation-absent').tags.Orientation;
 for(const f of cases){const info=f.tags.RegionInfo,region=info?.RegionList[0];switch(f.name){case'unicode-sigma':region.Name='ος';break;case'unicode-dotted-i':region.Name='i\u0307';break;case'duplicate-new-name':info.RegionList.push(structuredClone(region));break;case'empty-regions':info.RegionList=[];break;case'nameless-removes-exif':delete region.Name;break;case'numeric-strings':region.Area={X:'0.3500000000000000001',Y:' 0.6 ',W:'0x0',H:'0.3'};break;case'unclamped-negative':region.Area={X:-0.1,Y:1.2,W:0.8,H:1.2};break;case'arrays-as-coordinates':region.Area={X:[0.35],Y:[['0.6']],W:[],H:['0.3']};break;case'null-coordinate':region.Area.X=null;break;case'space-name':region.Name=' ';break;case'non-face-region':region.Type='Pet';break;case'non-normalized-unit':region.Area.Unit='pixel';break;case'nan-coordinate':region.Area.X='not-a-number';break;case'infinite-coordinate':region.Area.X='Infinity';break;case'noninteger-dimension':info.AppliedToDimensions.W='400.0';break;}}
 const receipts=[];
 try{
 const ledger=(await pool.query('SELECT * FROM kysely_migrations ORDER BY name')).rows;assert.equal(ledger.length,130);
 await pool.query(`CREATE OR REPLACE FUNCTION fixture_metadata_faces_failure() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'synthetic metadata faces failure';END$$`);
 const jobs=Object.create(JobRepository.prototype);Object.defineProperties(jobs,{logger:{value:logger},handlers:{value:{PersonGenerateThumbnail:{queueName:'thumbnailGeneration'}}},moduleRef:{value:{get(token){assert.equal(token,getQueueToken('thumbnailGeneration'));return queue;}}}});
 for(const f of cases){
  await prepare(pool,queue,f);const before=await snapshot(pool,queue),asset={id:id(1),ownerId:owner,clusterGroupId:owner,originalPath:'/synthetic-1970/original.jpg',faces:[{id:id(10),sourceType:'exif'},{id:id(11),sourceType:'machine-learning'}]},service=Object.create(MetadataService.prototype);let sequence=1000,error='';
  Object.defineProperties(service,{personRepository:{value:new PersonRepository(db)},jobRepository:{value:jobs},cryptoRepository:{value:{randomUUID(){sequence++;return id(sequence);}}},logger:{value:logger}});
  try{await service.applyTaggedFaces(asset,f.tags);}catch(e){error=e.message;}
  const expected={Error:error,UUIDs:sequence-1000,state:await snapshot(pool,queue)};assert.deepEqual(expected.state.assets,before.assets);
  await prepare(pool,queue,f);
  fs.writeFileSync('/tmp/worker-metadata-faces-input.json',JSON.stringify({Asset:{ID:asset.id,OwnerID:owner,ClusterGroupID:owner,Faces:asset.faces.map(face=>({ID:face.id,SourceType:face.sourceType}))},Tags:f.tags}));
  const{stdout}=await execFile('/tmp/worker-metadata-faces.test',['-test.run','^TestWorkerMetadataFacesDifferential$','-test.v'],{timeout:40000,env:process.env});
  const actual={...JSON.parse(fs.readFileSync('/tmp/worker-metadata-faces-result.json')),state:await snapshot(pool,queue)};
  try{assert.deepEqual(actual,expected);}catch(e){console.error(JSON.stringify({case:f.name,expected,actual},null,2));throw e;}
  assert.deepEqual(actual.state.assets,before.assets);receipts.push({name:f.name,error:expected.Error,uuids:expected.UUIDs,faces:expected.state.faces.length,jobs:expected.state.jobs.length});console.log(JSON.stringify({case:f.name,passed:true}));
 }
 assert.deepEqual((await pool.query('SELECT * FROM kysely_migrations ORDER BY name')).rows,ledger);fs.writeFileSync('/tmp/worker-metadata-faces-receipt.json',JSON.stringify({cases:receipts,migrations:130,sourceCalls:cases.length,goCalls:cases.length,originalAuditTriggers:true,migrationLedgerUnchanged:true,assetIdentityUnchanged:true,realPostgreSQL:true,realBullMQ:true,fullMetadataHandler:false},null,2));
 console.log(JSON.stringify({kind:'worker_metadata_tagged_faces',cases:cases.length,calls:cases.length*2,passed:true}));
 }finally{await queue.close();await db.destroy();await pool.end();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
