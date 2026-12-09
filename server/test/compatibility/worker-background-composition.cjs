/** 17 项真实用例的隔离队列/数据库/合成文件链路；独立 Node 负责准备和最终回读，不加载 Go 内部实现。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),crypto=require('node:crypto'),{setTimeout}=require('node:timers/promises'),{createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const root='/tmp/unimich-background-composition',media=root+'/media',owner=id(1),removed=id(2),queued=id(3),hls=id(80),person=id(70),now='2026-12-08T12:00:00.000Z';
const versionStartup=process.env.UNIMICH_WORKER_BACKGROUND_VERSION_STARTUP_TEST==='isolated';
const audits=['album','album_user','album_asset','asset','asset_face','asset_metadata','asset_edit','memory','memory_asset','partner','person','person_group','stack','user','user_metadata','asset_ocr'].map(n=>n+'_audit');
/** id 从固定整数生成仅本轮使用的合成 UUID，不解析外部资源标识。 */
function id(n){return '20000000-0000-4000-8000-'+String(n).padStart(12,'0');}
/** file 在本轮固定根下写合成内容，返回完整路径；不触及宿主媒体目录。 */
function file(relative){const full=path.join(media,relative);fs.mkdirSync(path.dirname(full),{recursive:true});fs.writeFileSync(full,'fixture:'+relative);return full;}
/** setupSQL 生成最小测试关系/级联；不使用 sqlc 分析 schema 或执行生产迁移。 */
function setupSQL(){
 const {columns}=r('./dist/database.js'),fields=[...new Set(columns.userAdmin)].map(k=>'"'+k+'" '+(k==='id'?'uuid PRIMARY KEY':k==='clusterGroupId'?`uuid DEFAULT '${id(60)}'`:k==='deletedAt'?'timestamptz':k.endsWith('At')?'timestamptz DEFAULT now()':k==='isAdmin'||k==='shouldChangePassword'?'boolean DEFAULT false':k.startsWith('quota')?'bigint DEFAULT 0':"text DEFAULT ''")).join(',');
 let sql=`DROP SCHEMA public CASCADE;CREATE SCHEMA public;
CREATE TABLE "user"(${fields});CREATE TABLE user_metadata("userId" uuid,key text,value jsonb);
CREATE TABLE system_metadata(key text PRIMARY KEY,value jsonb);
CREATE TABLE version_history(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),"createdAt" timestamptz DEFAULT now(),version text NOT NULL);INSERT INTO version_history(version,"createdAt")VALUES('1.128.9','2020-01-01');
CREATE TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid,"originalPath" text,"libraryId" uuid,"livePhotoVideoId" uuid,"isOffline" boolean DEFAULT false,"backupChecksum" bytea,"stackId" uuid,status text DEFAULT 'active',visibility text DEFAULT 'timeline',"deletedAt" timestamptz,"localDateTime" timestamptz,"fileCreatedAt" timestamptz);
CREATE TABLE asset_exif("assetId" uuid PRIMARY KEY REFERENCES asset(id)ON DELETE CASCADE,"fileSizeInByte" bigint,rating int);
CREATE TABLE asset_file("assetId" uuid REFERENCES asset(id)ON DELETE CASCADE,type text,path text,"isEdited" boolean DEFAULT false);
CREATE TABLE asset_job_status("assetId" uuid PRIMARY KEY REFERENCES asset(id)ON DELETE CASCADE);
CREATE TABLE stack(id uuid PRIMARY KEY,"primaryAssetId" uuid);
CREATE TABLE move_history("entityId" uuid,"pathType" text);
CREATE TABLE session(id int PRIMARY KEY,"updatedAt" timestamptz,"expiresAt" timestamptz);
CREATE TABLE notification(id int PRIMARY KEY,"createdAt" timestamptz,"deletedAt" timestamptz,"readAt" timestamptz);
CREATE TABLE auth_challenge(id int PRIMARY KEY,"expiresAt" timestamptz);
CREATE TABLE tag(id uuid PRIMARY KEY);CREATE TABLE tag_closure(id_ancestor uuid REFERENCES tag(id)ON DELETE CASCADE,id_descendant uuid REFERENCES tag(id)ON DELETE CASCADE);CREATE TABLE tag_asset("tagId" uuid REFERENCES tag(id)ON DELETE CASCADE,"assetId" uuid REFERENCES asset(id)ON DELETE CASCADE);
CREATE TABLE person_group(id uuid PRIMARY KEY);CREATE TABLE cluster_group(id uuid PRIMARY KEY);
CREATE TABLE person("personGroupId" uuid,"ownerId" uuid,"thumbnailPath" text,name text DEFAULT '',"birthDate" date,"isHidden" boolean DEFAULT false);
CREATE TABLE asset_face("assetId" uuid REFERENCES asset(id)ON DELETE CASCADE,"personGroupId" uuid,"deletedAt" timestamptz,"isVisible" boolean);
CREATE TABLE memory(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),"ownerId" uuid REFERENCES "user"(id),type text,data jsonb,"memoryAt" timestamptz,"showAt" timestamptz,"hideAt" timestamptz,"createdAt" timestamptz DEFAULT now(),"deletedAt" timestamptz,"isSaved" boolean DEFAULT false);
CREATE TABLE memory_asset("memoriesId" uuid REFERENCES memory(id)ON DELETE CASCADE,"assetId" uuid REFERENCES asset(id)ON DELETE CASCADE,PRIMARY KEY("memoriesId","assetId"));
CREATE TABLE video_stream_session(id uuid PRIMARY KEY,"assetId" uuid REFERENCES asset(id)ON DELETE CASCADE,"expiresAt" timestamptz);
CREATE TABLE album(id uuid PRIMARY KEY);CREATE TABLE album_user("albumId" uuid REFERENCES album(id)ON DELETE CASCADE,"userId" uuid,role text);
INSERT INTO "user"(id,"isAdmin","deletedAt")VALUES('${owner}',true,NULL),('${removed}',false,'2020-01-01'),('${queued}',false,'2020-01-01');
INSERT INTO system_metadata VALUES('system-config','{"newVersionCheck":{"enabled":false},"trash":{"enabled":true,"days":30},"user":{"deleteDelay":7}}');
INSERT INTO session VALUES(1,'2020-01-01',NULL),(2,'2026-12-08','2027-01-01');
INSERT INTO notification VALUES(1,'2020-01-01','2020-01-01',NULL),(2,'2020-01-01',NULL,NULL);
INSERT INTO auth_challenge VALUES(1,'2020-01-01'),(2,'2027-01-01');
INSERT INTO cluster_group VALUES('${id(60)}'),('${id(61)}');INSERT INTO person_group VALUES('${person}');
INSERT INTO person("personGroupId","ownerId","thumbnailPath")VALUES('${person}','${owner}','${media}/thumbs/${owner}/person.jpg');
INSERT INTO memory(id,"ownerId",type,data,"memoryAt","createdAt")VALUES('${id(90)}','${owner}','on_this_day','{"year":2020}','2020-01-01','2020-01-01');
INSERT INTO album VALUES('${id(91)}'),('${id(92)}');INSERT INTO album_user VALUES('${id(91)}','${removed}','owner'),('${id(92)}','${queued}','owner');`;
 for(let n=1;n<=5;n++){const asset=id(10+n),deletedAt=n===1?"'2020-01-01'":'NULL',status=n===2?'deleted':'active',visibility=n===5?'archive':'timeline',date=n===4?'2020-12-06':'2026-01-01';sql+=`INSERT INTO asset(id,"ownerId","originalPath",status,visibility,"deletedAt","localDateTime","fileCreatedAt")VALUES('${asset}','${owner}','${media}/upload/${owner}/asset-${n}.jpg','${status}','${visibility}',${deletedAt},'${date}','${date}');INSERT INTO asset_exif VALUES('${asset}',${n*10},NULL);INSERT INTO asset_file VALUES('${asset}','preview','${media}/thumbs/${owner}/preview-${n}.jpg',false);INSERT INTO asset_job_status VALUES('${asset}');INSERT INTO move_history VALUES('${asset}','original');`;}
 sql+=`INSERT INTO memory_asset VALUES('${id(90)}','${id(15)}');INSERT INTO video_stream_session VALUES('${hls}','${id(14)}','2020-01-01');INSERT INTO tag VALUES('${id(95)}'),('${id(96)}');INSERT INTO tag_closure VALUES('${id(95)}','${id(95)}'),('${id(96)}','${id(96)}');INSERT INTO tag_asset VALUES('${id(96)}','${id(14)}');`;
 for(const table of audits)sql+=`CREATE TABLE ${table}(id int PRIMARY KEY,"deletedAt" timestamptz);INSERT INTO ${table} VALUES(1,now()-interval '40 days'),(2,now());`;
 return sql;
}
/** main 先确认隔离目标，再订阅通知、入队 17 项真实任务，等待 Go 完成后独立回读数据库/文件/任务。 */
async function main(){
 assert.equal(process.env.UNIMICH_WORKER_BACKGROUND_COMPOSITION_TEST,'isolated');const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const {Pool}=r('pg'),{Queue}=r('bullmq'),Redis=r('ioredis'),parser=createRequire(r.resolve('@socket.io/redis-adapter'))('notepack.io'),pool=new Pool({connectionString:url.toString()}),connection={host:'127.0.0.1',port:6379},queue=new Queue('backgroundTask',{connection,prefix:'immich_bull'}),control=new Redis(connection),subscriber=new Redis(connection),notifications=[];let notificationError;
 try{
  fs.mkdirSync(media,{recursive:true});await pool.query(setupSQL());
  const deletedFiles=[];for(let n=1;n<=5;n++){const original=file(`upload/${owner}/asset-${n}.jpg`),preview=file(`thumbs/${owner}/preview-${n}.jpg`);if(n<=3)deletedFiles.push(original,preview);}
  deletedFiles.push(file(`thumbs/${owner}/person.jpg`),file('explicit-delete.txt'));
  for(const user of [removed,queued])for(const folder of ['library','upload','profile','thumbs','encoded-video'])file(`${folder}/${user}/fixture.txt`);
  const hlsDir=path.join(media,'encoded-video',owner,hls.slice(0,2),hls.slice(2,4),hls);file(path.relative(media,hlsDir)+'/segment.m4s');
  const keptFiles=[path.join(media,`upload/${owner}/asset-4.jpg`),path.join(media,`upload/${owner}/asset-5.jpg`),path.join(media,`thumbs/${owner}/preview-4.jpg`),path.join(media,`thumbs/${owner}/preview-5.jpg`)];const keptHashes=keptFiles.map(p=>crypto.createHash('sha256').update(fs.readFileSync(p)).digest('hex'));
  subscriber.on('pmessageBuffer',(_pattern,channel,raw)=>{try{const packet=parser.decode(raw);assert.equal(packet[1].type,2);assert.equal(packet[1].nsp,'/');notifications.push({channel:channel.toString(),data:packet[1].data,rooms:packet[2].rooms,except:packet[2].except});}catch(error){notificationError=error;}});
  await subscriber.psubscribe('socket.io#/#*');
  const tasks=[['SessionCleanup',{}],['NotificationsCleanup',{}],['AuthChallengeCleanup',{}],['TagCleanup',{}],['MemoryCleanup',{}],['AuditTableCleanup',{}],['PersonCleanup',{}],['UserSyncUsage',{}],['AssetDeleteCheck',{}],['AssetEmptyTrash',{}],['UserDeleteCheck',{}],['HlsSessionCleanup',{}],['MemoryGenerate',{}],['VersionCheck',{}],['FileDelete',{files:[path.join(media,'explicit-delete.txt')]}],['AssetDelete',{id:id(13),deleteOnDisk:true}],['UserDelete',{id:removed}]];
  for(const[name,data]of tasks)await queue.add(name,data,{jobId:'composition-'+name,attempts:1,removeOnComplete:false,removeOnFail:false});
  await control.set('unimich-background-composition-ready','1');const deadline=Date.now()+30000;
  while(await control.get('unimich-background-composition-finished')!=='1'){assert(Date.now()<deadline,'Go composition did not finish');await setTimeout(40);}
  if(notificationError)throw notificationError;
  for(const[name]of tasks){const job=await queue.getJob('composition-'+name);assert(job);assert.equal(await job.getState(),'completed');assert.equal(job.attemptsMade,1);assert.equal(job.returnvalue,null);}
  assert.equal(await queue.getWaitingCount(),0);assert.equal(await queue.getActiveCount(),0);assert.equal(await queue.getDelayedCount(),0);assert.equal(await queue.getFailedCount(),0);assert.equal(await queue.getCompletedCount(),17);
  assert.deepEqual((await pool.query('SELECT id FROM session ORDER BY id')).rows,[{id:2}]);assert.deepEqual((await pool.query('SELECT id FROM notification ORDER BY id')).rows,[{id:2}]);assert.deepEqual((await pool.query('SELECT id FROM auth_challenge ORDER BY id')).rows,[{id:2}]);
  assert.deepEqual((await pool.query('SELECT id FROM tag')).rows,[{id:id(96)}]);assert.equal((await pool.query('SELECT count(*)::int AS n FROM person')).rows[0].n,0);assert.equal((await pool.query('SELECT count(*)::int AS n FROM person_group')).rows[0].n,0);assert.deepEqual((await pool.query('SELECT id FROM cluster_group')).rows,[{id:id(60)}]);
  assert.deepEqual((await pool.query('SELECT id,"quotaUsageInBytes"::text AS usage FROM "user"')).rows,[{id:owner,usage:'90'}]);assert.equal((await pool.query('SELECT count(*)::int AS n FROM album')).rows[0].n,0);assert.deepEqual((await pool.query('SELECT id FROM asset ORDER BY id')).rows,[{id:id(14)},{id:id(15)}]);assert.equal((await pool.query('SELECT count(*)::int AS n FROM video_stream_session')).rows[0].n,0);
  for(const table of audits)assert.deepEqual((await pool.query(`SELECT id FROM ${table}`)).rows,[{id:2}]);
  const memories=(await pool.query('SELECT id,type,data,"memoryAt","showAt","hideAt" FROM memory')).rows;assert.equal(memories.length,1);assert.equal(memories[0].type,'on_this_day');assert.deepEqual(memories[0].data,{year:2020});assert.equal(memories[0].memoryAt.toISOString(),'2020-12-06T00:00:00.000Z');assert.equal(memories[0].showAt.toISOString(),'2026-12-06T00:00:00.000Z');assert.equal(memories[0].hideAt.toISOString(),'2026-12-06T23:59:59.999Z');assert.deepEqual((await pool.query('SELECT "assetId" FROM memory_asset')).rows,[{assetId:id(14)}]);
  assert.deepEqual((await pool.query("SELECT value FROM system_metadata WHERE key='memories-state'")).rows,[{value:{lastOnThisDayDate:'2026-12-11T00:00:00.000Z'}}]);assert.equal((await pool.query("SELECT count(*)::int AS n FROM system_metadata WHERE key='version-check-state'")).rows[0].n,0);if(versionStartup)assert.deepEqual((await pool.query('SELECT version FROM version_history ORDER BY "createdAt" DESC')).rows,[{version:'3.4.2'},{version:'1.128.9'}]);
  for(const p of deletedFiles)assert.equal(fs.existsSync(p),false,p);assert.equal(fs.existsSync(hlsDir),false);for(const user of [removed,queued])for(const folder of ['library','upload','profile','thumbs','encoded-video'])assert.equal(fs.existsSync(path.join(media,folder,user)),false);
  for(let i=0;i<keptFiles.length;i++)assert.equal(crypto.createHash('sha256').update(fs.readFileSync(keptFiles[i])).digest('hex'),keptHashes[i]);
  const assetEvents=notifications.filter(n=>n.data[0]==='on_asset_delete'),userEvents=notifications.filter(n=>n.data[0]==='on_user_delete');assert.equal(notifications.length,5);assert.deepEqual(assetEvents.map(n=>n.data[1]).sort(),[id(11),id(12),id(13)]);assert.deepEqual(userEvents.map(n=>n.data[1]).sort(),[removed,queued]);for(const n of assetEvents){assert.equal(n.channel,'socket.io#/#'+owner+'#');assert.deepEqual(n.rooms,[owner]);assert.deepEqual(n.except,[]);}for(const n of userEvents){assert.equal(n.channel,'socket.io#/#');assert.deepEqual(n.rooms,[]);assert.deepEqual(n.except,[]);}
  console.log(JSON.stringify({kind:'worker_background_composition_independent_check',initialTasks:17,totalTasks:versionStartup?25:24,versionStartup,syntheticAssetsDeleted:3,syntheticUsersDeleted:2,notifications:5,keptFiles:4,allRealBusinessHandlers:true,fullQueueAcceptance:false}));
 }finally{await subscriber.quit();await control.quit();await queue.close();await pool.end();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
