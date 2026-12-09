/** 冻结 PersonService/PersonRepository/StorageRepository 的真实关系及派生图终态；仅访问专属合成夹具。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),crypto=require('node:crypto');
const {createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {Pool}=r('pg'),{Kysely,PostgresDialect}=r('kysely');
const {PersonService}=r('./dist/services/person.service.js'),{PersonRepository}=r('./dist/repositories/person.repository.js'),{StorageRepository}=r('./dist/repositories/storage.repository.js'),{LoggingRepository}=r('./dist/repositories/logging.repository.js');
const root='/tmp/unimich-person-cleanup-files';
/** id 为整数 n 生成固定合成 UUID；family 区分人物、所有者和聚类，不引用任何真实数据。 */
function id(n,family='10000000'){return family+'-0000-4000-8000-'+String(n).padStart(12,'0');}
/** fileList 只读取本轮 files 清单，记录仍存在文件的内容摘要，不递归任何图库。 */
function fileList(files){return files.filter(name=>fs.existsSync(path.join(root,name))).map(name=>fs.lstatSync(path.join(root,name)).isDirectory()?{path:name,sha256:'',kind:'directory'}:{path:name,sha256:crypto.createHash('sha256').update(fs.readFileSync(path.join(root,name))).digest('hex')}).sort((a,b)=>a.path.localeCompare(b.path));}
/** snapshot 独立回读人物版本、共享、组/聚类/面孔及文件，避免仅凭返回 success 推断清理正确。 */
async function snapshot(pool,files){return {
 people:(await pool.query('SELECT "ownerId","personGroupId","thumbnailPath" FROM person ORDER BY "ownerId","personGroupId"')).rows,
 groups:(await pool.query('SELECT id FROM person_group ORDER BY id')).rows.map(row=>row.id),
 clusters:(await pool.query('SELECT id FROM cluster_group ORDER BY id')).rows.map(row=>row.id),
 shares:(await pool.query('SELECT "sharedById","sharedWithId","personGroupId" FROM person_user ORDER BY "sharedById","sharedWithId","personGroupId"')).rows,
 faces:(await pool.query('SELECT id,"personGroupId" FROM asset_face ORDER BY id')).rows,
 files:fileList(files)};}
/** main 在独立库执行真实原方法两次，失败后等待本轮已开始的 unlink 静止以比较最终副作用。 */
async function main(){
 const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const pool=new Pool({connectionString:url.toString()}),db=new Kysely({dialect:new PostgresDialect({pool})});const cases=[];
 process.chdir('/tmp'); // 与独立 Go 客户端固定相同工作目录，实际检查 fs.unlink 相对路径语义。
 try{for(const failure of ['none','missing-file','missing-parent','not-directory','long-name','moved-filename','legacy-name','flat-name','relative-path','directory-error','empty-path','symlink-file','person-delete','file-error','empty-groups','cluster-groups']){
  const fileFor=(owner,group)=>'thumbs/'+id(owner,'20000000')+'/'+(group===1&&failure==='missing-parent'?'missing/child.jpeg':group===1&&failure==='not-directory'?'not-a-directory/child.jpeg':(failure==='flat-name'&&group===1?'':'ab/cd/')+(failure==='legacy-name'&&group===1?'legacy-person-preview.webp':failure==='long-name'&&group===1?'x'.repeat(256):id(failure==='moved-filename'&&group===1?99:group)+'.jpeg'));
  const files=[...[1,2,3,4,5,7,8,9].filter(group=>group!==1||!['missing-parent','not-directory','long-name'].includes(failure)).map(group=>fileFor(1,group)),fileFor(2,7),'upload/keep-original.jpg'];
  if(failure==='not-directory')files.push('thumbs/'+id(1,'20000000')+'/not-a-directory');
  // 只重建本轮固定 tmp 目录；根绝不来自用户、环境或数据库。
  fs.rmSync(root,{recursive:true,force:true});for(const name of files){fs.mkdirSync(path.dirname(path.join(root,name)),{recursive:true});fs.writeFileSync(path.join(root,name),'synthetic:'+name);}
  if(failure==='missing-file')fs.unlinkSync(path.join(root,fileFor(1,1)));
  if(failure==='directory-error'){fs.unlinkSync(path.join(root,fileFor(1,1)));fs.mkdirSync(path.join(root,fileFor(1,1)));}
  if(failure==='symlink-file'){fs.unlinkSync(path.join(root,fileFor(1,1)));fs.symlinkSync(path.join(root,'upload/keep-original.jpg'),path.join(root,fileFor(1,1)));}
  const people=[1,2,3,4,5,7,8,9].map(group=>`('${id(1,'20000000')}','${id(group)}','${failure==='empty-path'&&group===1?'':failure==='relative-path'&&group===1?path.relative(process.cwd(),path.join(root,fileFor(1,group))):path.join(root,fileFor(1,group))}')`);people.push(`('${id(2,'20000000')}','${id(7)}','${path.join(root,fileFor(2,7))}')`);
  const setup=`DROP TABLE IF EXISTS person_user,asset_face,person,person_group,"user",cluster_group CASCADE;
CREATE TABLE cluster_group(id uuid PRIMARY KEY);
CREATE TABLE "user"(id uuid PRIMARY KEY,"clusterGroupId" uuid REFERENCES cluster_group(id),"deletedAt" timestamptz);
CREATE TABLE person_group(id uuid PRIMARY KEY,"clusterGroupId" uuid NOT NULL REFERENCES cluster_group(id) ON DELETE CASCADE);
CREATE TABLE person("ownerId" uuid REFERENCES "user"(id) ON DELETE CASCADE,"personGroupId" uuid REFERENCES person_group(id) ON DELETE CASCADE,"thumbnailPath" text NOT NULL,PRIMARY KEY("ownerId","personGroupId"));
CREATE TABLE person_user("sharedById" uuid,"sharedWithId" uuid,"personGroupId" uuid,FOREIGN KEY("sharedById","personGroupId") REFERENCES person("ownerId","personGroupId") ON DELETE CASCADE);
CREATE TABLE asset_face(id integer PRIMARY KEY,"assetId" uuid NOT NULL,"personGroupId" uuid REFERENCES person_group(id) ON DELETE SET NULL,"deletedAt" timestamptz,"isVisible" boolean NOT NULL);
INSERT INTO cluster_group VALUES('${id(1,'30000000')}'),('${id(2,'30000000')}'),('${id(3,'30000000')}'),('${id(4,'30000000')}');
INSERT INTO "user" VALUES('${id(1,'20000000')}','${id(1,'30000000')}',NULL),('${id(2,'20000000')}','${id(2,'30000000')}','2000-01-01');
INSERT INTO person_group SELECT ('10000000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid,CASE WHEN n=9 THEN '${id(4,'30000000')}'::uuid ELSE '${id(1,'30000000')}'::uuid END FROM generate_series(1,9) AS n;
INSERT INTO person VALUES${people.join(',')};
INSERT INTO person_user VALUES('${id(1,'20000000')}','${id(2,'20000000')}','${id(7)}');
INSERT INTO asset_face VALUES(2,'${id(2,'40000000')}','${id(2)}',NULL,true),(3,'${id(3,'40000000')}','${id(3)}',NULL,false),(4,'${id(4,'40000000')}','${id(4)}','2000-01-01',true),(5,'${id(5,'40000000')}','${id(5)}',NULL,false),(6,'${id(6,'40000000')}','${id(5)}','2000-01-01',true),(8,'${id(8,'40000000')}','${id(8)}',NULL,true),(9,'${id(9,'40000000')}','${id(9)}',NULL,true);
DROP FUNCTION IF EXISTS worker_person_failure() CASCADE;
${['person-delete','empty-groups','cluster-groups'].includes(failure)?`CREATE FUNCTION worker_person_failure() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'person fixture ${failure} failure'; END $$; CREATE TRIGGER worker_person_failure BEFORE DELETE ON ${{'person-delete':'person','empty-groups':'person_group','cluster-groups':'cluster_group'}[failure]} FOR EACH ROW EXECUTE FUNCTION worker_person_failure();`:''}`;
  await pool.query(setup);
  const service=Object.create(PersonService.prototype),storage=new StorageRepository(new LoggingRepository(undefined,undefined)),unlinks=[];
  const originalUnlink=storage.unlink.bind(storage);
  // 仅 file-error 场景注入端口错误；其他路径使用原 StorageRepository 的真实文件操作。
  storage.unlink=file=>{const promise=failure==='file-error'&&file===path.join(root,fileFor(1,1))?Promise.reject(new Error('person fixture file failure')):originalUnlink(file);unlinks.push(promise);return promise;};
  Object.defineProperty(service,'personRepository',{value:new PersonRepository(db)});Object.defineProperty(service,'storageRepository',{value:storage});Object.defineProperty(service,'logger',{value:new LoggingRepository(undefined,undefined)});
  const steps=[];for(let iteration=0;iteration<2;iteration++){
   let outcome='',error='';try{outcome=await service.handlePersonCleanup();}catch(cause){error=cause.message;}
   await Promise.allSettled(unlinks);steps.push({outcome,error,state:await snapshot(pool,files)});
  }
  if(['none','missing-file','missing-parent','moved-filename','legacy-name','flat-name','relative-path','empty-path','symlink-file'].includes(failure)){
   assert.deepEqual(steps[0].state.groups,[2,3,4,5,8].map(n=>id(n)));assert.deepEqual(steps[0].state.clusters,[1,2].map(n=>id(n,'30000000')));assert.equal(steps[0].state.shares.length,0);
   assert.equal(steps[0].state.faces.find(face=>face.id===9).personGroupId,null);assert(steps[0].state.files.some(file=>file.path==='upload/keep-original.jpg'));assert(steps[0].state.files.some(file=>file.path===fileFor(1,9)));
  }
  if(failure==='directory-error'){assert.equal(steps[0].error,"EISDIR: illegal operation on a directory, unlink '"+path.join(root,fileFor(1,1))+"'");assert(steps[0].state.files.some(file=>file.kind==='directory'));}
  if(failure==='not-directory')assert.equal(steps[0].error,"ENOTDIR: not a directory, unlink '"+path.join(root,fileFor(1,1))+"'");
  if(failure==='long-name')assert.equal(steps[0].error,"ENAMETOOLONG: name too long, unlink '"+path.join(root,fileFor(1,1))+"'");
  cases.push({name:failure,setup,files,directory:failure==='directory-error'?fileFor(1,1):'',missing:failure==='missing-file'?[fileFor(1,1)]:[],symlink:failure==='symlink-file'?fileFor(1,1):'',failPath:failure==='file-error'?path.join(root,fileFor(1,1)):'',steps});
 }
 fs.writeFileSync('/tmp/worker-person-cleanup-original.json',JSON.stringify({kind:'original_person_cleanup',cases}));console.log(JSON.stringify({kind:'original_person_cleanup',cases:cases.length,steps:32}));
 }finally{await db.destroy();fs.rmSync(root,{recursive:true,force:true});}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
