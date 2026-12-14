/** 使用冻结原 SidecarWrite、真实 ExifTool/PG 与合成 XMP；单个独立 Node 客户端逐场景核验 Go 结果。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),{execFileSync}=require('node:child_process'),{createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {Pool}=r('pg'),{Kysely}=r('kysely'),{getKyselyConfig}=r('./dist/utils/database.js'),{columns}=r('./dist/database.js'),{MetadataService}=r('./dist/services/metadata.service.js'),{AssetJobRepository}=r('./dist/repositories/asset-job.repository.js'),{AssetRepository}=r('./dist/repositories/asset.repository.js'),{MetadataRepository}=r('./dist/repositories/metadata.repository.js');
const root='/tmp/unimich-worker-sidecar-write-fixture',id='00000000-0000-4000-8000-000000000001';
/** quote 转义本轮合成 SQL 字面量；不接收生产连接或任意 SQL 输入。 */
function quote(value){return "'"+String(value).replaceAll("'","''")+"'";}
/** setupFiles 只重建固定隔离根；原片哨兵必须始终保留，已有 XMP 由同版本 ExifTool 创建。 */
function setupFiles(f,binary){assert.equal(root,'/tmp/unimich-worker-sidecar-write-fixture');fs.rmSync(root,{recursive:true,force:true});fs.mkdirSync(root);fs.writeFileSync(root+'/original-sentinel','unchanged-1970-original');if(f.existing){execFileSync(binary,['-XMP:Description=old-description','-XMP:Rating=4',root+'/'+f.existing],{stdio:'pipe'});}if(f.blocked)fs.mkdirSync(root+'/blocked');}
/** snapshot 独立读取锁/文件引用及真实 XMP 标签；排除系统时间字段，NULL 锁和空数组仍保持区别。 */
async function snapshot(pool,binary){const locks=(await pool.query('SELECT "assetId",CASE WHEN "lockedProperties" IS NULL THEN NULL ELSE ARRAY(SELECT p FROM unnest("lockedProperties")p ORDER BY p) END AS locks,description,rating,tags FROM asset_exif ORDER BY "assetId"')).rows;const files=(await pool.query('SELECT "assetId",path,"isEdited" FROM asset_file ORDER BY "assetId","isEdited"')).rows;const xmp=[];for(const name of fs.readdirSync(root).sort()){if(!name.endsWith('.xmp')||!fs.statSync(root+'/'+name).isFile())continue;const result=JSON.parse(execFileSync(binary,['-j','-G1','-XMP:all',root+'/'+name],{encoding:'utf8'}))[0];delete result.SourceFile;xmp.push({name,tags:result});}assert.equal(fs.readFileSync(root+'/original-sentinel','utf8'),'unchanged-1970-original');return {locks,files,xmp};}
/** 保留冻结的 Node 原始结果。Fork 在同一份快照读取锁，写入日期后核对最新值，重复运行仍保留时间锁。 */
function expectPersistentDates(f) {
 const dateKeys = ['dateTimeOriginal', 'timeZone'];
 for (const step of f.steps) {
  step.trace = step.trace.filter(([name]) => name !== 'locks');
 }
 if (!f.locks?.includes('dateTimeOriginal') || f.date === null) return;
 const [first, second] = f.steps;
 const locked = f.locks.filter(key => dateKeys.includes(key)).sort();
 if (f.name === 'date-invalid-zone') {
  for (const step of f.steps) {
   step.trace = [['asset']];
   step.outcome = 'skipped';
   step.state.locks[0].locks = locked;
   step.state.files = [];
   step.state.xmp = [];
  }
  return;
 }
 const [, path, tags] = first.trace.find(([name]) => name === 'write');
 first.trace = first.trace.flatMap(entry => {
  if (entry[0] === 'source') return [['asset']];
  if (entry[0] !== 'unlock') return [entry];
  const release = entry[1].filter(key => !dateKeys.includes(key));
  return release.length ? [['unlock', release]] : [];
 });
 first.state.locks[0].locks = locked;
 second.trace = [['asset'], ['write', path, {DateTimeOriginal: tags.DateTimeOriginal}], ['asset']];
 second.outcome = 'success';
 second.state = first.state;
}
/** main 严格校验隔离环境后执行两次原业务或两次 Go 业务，观察真实文件与数据库终态。 */
async function main(){
 assert.equal(process.env.UNIMICH_WORKER_SIDECAR_WRITE_TEST,'isolated');const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const pool=new Pool({connectionString:url.toString()}),db=new Kysely(getKyselyConfig({connectionType:'url',url:url.toString()})),logger={setContext(){},warn(){},log(){},debug(){}},metadata=new MetadataRepository(logger),binary=await metadata.exiftool.options.exiftoolPath();
 try{const action=process.argv[2]||'original';if(action==='validate-go'){
  const reference=JSON.parse(fs.readFileSync('/tmp/worker-sidecar-write-original.json'));assert.equal(reference.cases.length,38);
  reference.cases.forEach(expectPersistentDates);
  fs.writeFileSync('/tmp/worker-sidecar-write-expected.json',JSON.stringify(reference));
  for(let index=0;index<reference.cases.length;index++){const f=reference.cases[index];process.env.TZ=f.zone||'UTC';setupFiles(f,binary);await pool.query(f.setup);
   process.stdout.write(execFileSync('/tmp/worker-sidecar-write.test',['-test.run','^TestWorkerSidecarWriteProtocolCase$','-test.v'],{encoding:'utf8',timeout:45000,env:{...process.env,UNIMICH_WORKER_SIDECAR_WRITE_CASE:String(index),UNIMICH_WORKER_TEST_EXIFTOOL:binary}}));
   assert.deepEqual(await snapshot(pool,binary),f.steps.at(-1).state);console.log(JSON.stringify({phase:'independent-sidecar-write-check',name:f.name}));
  }return;
 }
 assert.equal(action,'original');const definitions=[
  {name:'missing-asset',missing:true},{name:'missing-exif',noExif:true},{name:'no-locks',locks:[]},{name:'null-locks',locks:null},{name:'timezone-only',locks:['timeZone']},{name:'null-date-only',locks:['dateTimeOriginal'],date:null},
  {name:'description'},{name:'empty-description',description:''},{name:'unicode-description',description:'雪\r\n &amp; 😀\t<plain>'},
  {name:'rating-null',locks:['rating'],rating:null},{name:'rating-zero',locks:['rating'],rating:0},{name:'null-gps',locks:['latitude','longitude'],latitude:null,longitude:null},
  {name:'nan-gps',locks:['latitude'],latitude:'NaN'},{name:'infinity-gps',locks:['longitude'],longitude:'Infinity'},
  {name:'all-fields',locks:['description','rating','tags','latitude','longitude','dateTimeOriginal','timeZone']},
  {name:'empty-tags',locks:['tags'],tags:[]},{name:'null-tags',locks:['tags'],tags:null},
  {name:'null-list-element',locks:['tags'],tags:[null,'tag-a']},
  {name:'existing-path',existing:'custom.xmp'},{name:'edited-only',existing:'edited.xmp',edited:true},{name:'empty-path',emptyPath:true},
  {name:'write-returns-false',writeFalse:true},{name:'actual-write-failure',blocked:true},{name:'upsert-failure',fail:'upsert'},{name:'unlock-failure',fail:'unlock'},
  {name:'date-local',locks:['dateTimeOriginal']},{name:'date-shanghai',locks:['dateTimeOriginal','timeZone'],timeZone:'Asia/Shanghai'},
  {name:'date-system-shanghai',locks:['dateTimeOriginal'],zone:'Asia/Shanghai'},{name:'date-offset',locks:['dateTimeOriginal','timeZone'],timeZone:'UTC+5:45'},
  {name:'date-invalid-zone',locks:['dateTimeOriginal','timeZone'],timeZone:'Not/AZone'},
  {name:'steam-lock',filename:'20200102030405_1.jpg',locks:['dateTimeOriginal','timeZone','description']},
  {name:'switch-lock',filename:'2020010203040599-0123456789abcdef0123456789abcdef.jpg',locks:['dateTimeOriginal','timeZone','description']},
  {name:'gamebar-lock',filename:'Game 2020_1_2 3_4_5.png',locks:['dateTimeOriginal','timeZone','description']},
  {name:'desktop-lock',filename:'Screenshot 2020-01-02 03-04-05.123.png',locks:['dateTimeOriginal','timeZone','description']},
  {name:'day-first-lock',filename:'photomode_02012020_030405.jpg',locks:['dateTimeOriginal','timeZone','description']},
  {name:'camera-reject',filename:'20200102030405_1.jpg',make:'Camera Maker',locks:['dateTimeOriginal','timeZone','description']},
  {name:'nintendo-accept',filename:'20200102030405_1.jpg',make:'Nintendo co., ltd',locks:['dateTimeOriginal','timeZone','description']},
  {name:'invalid-calendar',filename:'20200230030405_1.jpg',locks:['dateTimeOriginal','timeZone','description']},
 ];
 const cases=[];for(const f of definitions){process.env.TZ=f.zone||'UTC';const exif={description:f.description??'new-description',dateTimeOriginal:Object.hasOwn(f,'date')?f.date:'2020-01-02T03:04:05.123456Z',timeZone:f.timeZone??'UTC',latitude:Object.hasOwn(f,'latitude')?f.latitude:-3.25,longitude:Object.hasOwn(f,'longitude')?f.longitude:105.5,rating:Object.hasOwn(f,'rating')?f.rating:2,tags:Object.hasOwn(f,'tags')?f.tags:['雪','tag-a'],make:f.make??null,model:null};f.locks=Object.hasOwn(f,'locks')?f.locks:['description'];f.data={id};
  const types={assetId:'uuid',dateTimeOriginal:'timestamptz',latitude:'double precision',longitude:'double precision',rating:'integer',tags:'varchar[]'};
  const exifColumns=columns.exif.map(column=>column.split('.').at(-1));
  f.setup='DROP SCHEMA public CASCADE;CREATE SCHEMA public;CREATE TABLE asset(id uuid PRIMARY KEY,"originalPath" text NOT NULL,"originalFileName" text NOT NULL);CREATE TABLE asset_file(id uuid DEFAULT gen_random_uuid(),"assetId" uuid,type text,path text,"isEdited" bool DEFAULT false,UNIQUE("assetId",type,"isEdited"));CREATE TABLE asset_exif('+exifColumns.map(name=>'"'+name+'" '+(types[name]||'text')).join(',')+',"lockedProperties" varchar[]);';
  const original=f.blocked?root+'/blocked/child/photo.jpg':root+'/photo.jpg';if(!f.missing)f.setup+=`INSERT INTO asset VALUES(${quote(id)},${quote(original)},${quote(f.filename||'photo.jpg')});`;
  if(!f.noExif&&!f.missing){const row={assetId:id,...exif,lockedProperties:f.locks};f.setup+='INSERT INTO asset_exif('+Object.keys(row).map(key=>'"'+key+'"').join(',')+')SELECT '+Object.keys(row).map(key=>'"'+key+'"').join(',')+' FROM jsonb_populate_record(NULL::asset_exif,'+quote(JSON.stringify(row))+'::jsonb);';}
  if(f.existing||f.emptyPath)f.setup+=`INSERT INTO asset_file("assetId",type,path,"isEdited")VALUES(${quote(id)},'sidecar',${quote(f.emptyPath?'':root+'/'+f.existing)},${!!f.edited});`;
  if(f.fail)f.setup+=`CREATE FUNCTION fixture_fail()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'sidecar write fixture ${f.fail} failure';END$$;CREATE TRIGGER fixture_fail BEFORE ${f.fail==='upsert'?'INSERT ON asset_file':'UPDATE ON asset_exif'} FOR EACH ROW EXECUTE FUNCTION fixture_fail();`;
  setupFiles(f,binary);await pool.query(f.setup);const trace=[];const source=new AssetJobRepository(db),assets=new AssetRepository(db),service=Object.create(MetadataService.prototype);
  const observedSource={async getForSidecarWriteJob(value){trace.push(['asset']);return source.getForSidecarWriteJob(value);},async getLockedPropertiesForMetadataExtraction(value){trace.push(['locks']);return source.getLockedPropertiesForMetadataExtraction(value);}};
  const observedAssets={async upsertFile(value){trace.push(['save']);return assets.upsertFile(value);},async getById(value){trace.push(['source']);return assets.getById(value);},async unlockProperties(value,properties){trace.push(['unlock',properties]);return assets.unlockProperties(value,properties);}};
  const observedWriter={async writeTags(file,tags){trace.push(['write',file,tags]);return f.writeFalse?false:metadata.writeTags(file,tags);}};
  for(const[key,value]of Object.entries({logger,assetJobRepository:observedSource,assetRepository:observedAssets,metadataRepository:observedWriter}))Object.defineProperty(service,key,{value});
  f.steps=[];for(let i=0;i<2;i++){trace.length=0;let outcome='',error='';try{outcome=(await service.handleSidecarWrite(f.data))??'';}catch(e){error=e.message;}f.steps.push({outcome,error,trace:JSON.parse(JSON.stringify(trace)),state:await snapshot(pool,binary)});}cases.push(f);
 }
 assert.equal(cases.length,38);fs.writeFileSync('/tmp/worker-sidecar-write-original.json',JSON.stringify({kind:'original_worker_sidecar_write',cases}));console.log(JSON.stringify({kind:'original_worker_sidecar_write',cases:cases.length,steps:cases.length*2}));
 }finally{await metadata.teardown();await db.destroy();await pool.end();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
