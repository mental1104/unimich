/** 在专属库对照冻结 AssetDelete 及两个真实 AssetDelete 监听器；后续任务/房间通知在协议边界记录。 */
const assert=require('node:assert/strict'),fs=require('node:fs');
const {createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json');
const {Kysely}=r('kysely'),{Pool}=r('pg'),{getKyselyConfig}=r('./dist/utils/database.js');
const {AssetService}=r('./dist/services/asset.service.js'),{NotificationService}=r('./dist/services/notification.service.js'),{StorageTemplateService}=r('./dist/services/storage-template.service.js');
const {AssetJobRepository}=r('./dist/repositories/asset-job.repository.js'),{AssetRepository}=r('./dist/repositories/asset.repository.js'),{StackRepository}=r('./dist/repositories/stack.repository.js'),{UserRepository}=r('./dist/repositories/user.repository.js'),{MoveRepository}=r('./dist/repositories/move.repository.js'),{EventRepository}=r('./dist/repositories/event.repository.js'),{JobRepository}=r('./dist/repositories/job.repository.js'),{LoggingRepository}=r('./dist/repositories/logging.repository.js');
const {columns}=r('./dist/database.js'),NativeDate=Date;const fixed=Date.parse('2026-12-08T12:00:00Z');
/** FixtureDate 固定原 new Date()/Date.now()，带参构造仍用于驱动解析实际时间。 */
class FixtureDate extends NativeDate{constructor(...args){if(args.length)super(...args);else super(fixed);}static now(){return fixed;}}
/** id 从小整数生成固定合成 UUID，不读取真实资产或用户。 */
function id(n){return '10000000-0000-4000-8000-'+String(n).padStart(12,'0');}
const owner=id(90),stack=id(80),target=id(1),motion=id(20);
const stateSQL=`SELECT jsonb_build_object('assets',COALESCE((SELECT jsonb_agg(to_jsonb(a) ORDER BY id) FROM asset a),'[]'::jsonb),'stacks',COALESCE((SELECT jsonb_agg(to_jsonb(s) ORDER BY id) FROM stack s),'[]'::jsonb),'users',COALESCE((SELECT jsonb_agg(jsonb_build_object('id',id,'usage',"quotaUsageInBytes"::text,'updatedAt',to_char("updatedAt" AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'),'deletedAt',"deletedAt") ORDER BY id) FROM "user"),'[]'::jsonb),'files',COALESCE((SELECT jsonb_agg(to_jsonb(f) ORDER BY id) FROM asset_file f),'[]'::jsonb),'exif',COALESCE((SELECT jsonb_agg(jsonb_build_object('id',"assetId",'size',"fileSizeInByte"::text) ORDER BY "assetId") FROM asset_exif),'[]'::jsonb),'moves',COALESCE((SELECT jsonb_agg(to_jsonb(m) ORDER BY id) FROM move_history m),'[]'::jsonb)) AS state`;
/** main 用原仓库/服务处理两轮，逐步独立回读所有相关数据库终态；事件遍历使用真实 EventRepository。 */
async function main(){
 const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));
 const pool=new Pool({connectionString:url.toString()}),db=new Kysely(getKyselyConfig({connectionType:'url',url:url.toString()}));global.Date=FixtureDate;
 const definitions=['normal','missing','keep-files','omitted','offline','backup','empty-backup','library','deleted-owner','large-size','no-exif','empty-files','motion','shared-motion','omitted-motion','offline-motion','pair-primary','pair-member','promote','keep-stack','filtered-stack','fail-stack-delete','fail-promote','fail-asset','fail-quota','fail-moves','fail-motion','fail-files','fail-notification','skip-promote'];const cases=[];
 try{for(const name of definitions){
  const hasStack=['pair-primary','pair-member','promote','keep-stack','filtered-stack','fail-stack-delete','fail-promote','fail-asset','skip-promote'].includes(name),promote=['promote','fail-promote','skip-promote'].includes(name),member=['pair-member','keep-stack'].includes(name),members=promote||name==='keep-stack'||name==='filtered-stack'?3:1;
  const hasMotion=['motion','shared-motion','omitted-motion','offline-motion','fail-motion','fail-files'].includes(name),offline=name==='offline'||name==='offline-motion',backup=name==='backup'?"'\\x1234'::bytea":name==='empty-backup'?"'\\x'::bytea":'NULL';
  // exif 的只读列从原 columns 白名单生成；仅为返回投影提供字段，不代替完整生产 schema。
  const exif=columns.exif.map(column=>column.split('.')[1]).map(column=>'"'+column+'" '+(column==='assetId'?'uuid PRIMARY KEY REFERENCES asset(id) ON DELETE CASCADE':column==='fileSizeInByte'?'bigint':'text')).join(',');
  const setup=`DROP TABLE IF EXISTS asset_file,asset_exif,tag_asset,tag,move_history,asset,stack,"user" CASCADE;
CREATE TABLE "user"(id uuid PRIMARY KEY,"quotaUsageInBytes" bigint NOT NULL,"updatedAt" timestamptz NOT NULL,"deletedAt" timestamptz);
CREATE TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid NOT NULL,"originalPath" text NOT NULL,"libraryId" uuid,"livePhotoVideoId" uuid REFERENCES asset(id) ON DELETE SET NULL,"isOffline" boolean NOT NULL DEFAULT false,"backupChecksum" bytea,"stackId" uuid,visibility text NOT NULL DEFAULT 'timeline',status text NOT NULL DEFAULT 'active',"deletedAt" timestamptz,"fileCreatedAt" timestamptz NOT NULL DEFAULT '1970-01-01');
CREATE TABLE stack(id uuid PRIMARY KEY,"ownerId" uuid NOT NULL,"primaryAssetId" uuid NOT NULL REFERENCES asset(id) ON DELETE CASCADE);ALTER TABLE asset ADD FOREIGN KEY("stackId") REFERENCES stack(id) ON DELETE SET NULL;
CREATE TABLE asset_exif(${exif});CREATE TABLE asset_file(id uuid PRIMARY KEY,"assetId" uuid REFERENCES asset(id) ON DELETE CASCADE,type text,path text,"isEdited" boolean NOT NULL);
CREATE TABLE tag(id uuid,value text,"createdAt" timestamptz,"updatedAt" timestamptz,color text,"parentId" uuid);CREATE TABLE tag_asset("assetId" uuid REFERENCES asset(id) ON DELETE CASCADE,"tagId" uuid);
CREATE TABLE move_history(id uuid PRIMARY KEY,"entityId" uuid,"pathType" text,"oldPath" text,"newPath" text);
INSERT INTO "user" VALUES('${owner}',9007199254741999,'2000-01-01',${name==='deleted-owner'?"'2000-01-01'":'NULL'});
${hasMotion?`INSERT INTO asset(id,"ownerId","originalPath") VALUES('${motion}','${owner}','/Synthetic/1970/motion.mov');`:''}
INSERT INTO asset(id,"ownerId","originalPath","libraryId","livePhotoVideoId","isOffline","backupChecksum") VALUES('${target}','${owner}','/Synthetic/1970/original.jpg',${name==='library'?"'"+id(99)+"'":'NULL'},${hasMotion?"'"+motion+"'":'NULL'},${offline},${backup});
${name==='shared-motion'?`INSERT INTO asset(id,"ownerId","originalPath","livePhotoVideoId",status) VALUES('${id(21)}','${id(91)}','/Synthetic/1970/other.jpg','${motion}','deleted');`:''}
${hasStack?`INSERT INTO asset(id,"ownerId","originalPath") SELECT ('10000000-0000-4000-8000-'||lpad((n+1)::text,12,'0'))::uuid,'${owner}','/Synthetic/1970/member.jpg' FROM generate_series(1,${members}) n;INSERT INTO stack VALUES('${stack}','${owner}','${member?id(2):target}');UPDATE asset SET "stackId"='${stack}' WHERE id IN('${target}',${Array.from({length:members},(_,index)=>"'"+id(index+2)+"'").join(',')});${name==='filtered-stack'?`UPDATE asset SET visibility='archive' WHERE id='${id(2)}';UPDATE asset SET status='deleted' WHERE id='${id(3)}';`:''}`:''}
${name==='no-exif'?'':`INSERT INTO asset_exif("assetId","fileSizeInByte") VALUES('${target}',${name==='large-size'?'9007199254740993':'123'});`}
${hasStack?`INSERT INTO asset_exif("assetId","fileSizeInByte") SELECT id,1 FROM asset WHERE id!='${target}';`:''}
${name==='empty-files'?'':`INSERT INTO asset_file VALUES ${[['thumbnail',false],['preview',false],['fullsize',false],['fullsize',true],['preview',true],['thumbnail',true],['encoded_video',false],['sidecar',false],['preview',false],['sidecar',true],['encoded_video',true]].map(([type,edited],index)=>`('${id(200+index)}','${target}','${type}','/Synthetic/1970/${index}-${type}',${edited})`).join(',')};`}
INSERT INTO move_history VALUES('${id(300)}','${target}','original','old','new'),('${id(301)}','${target}','encoded_video','old-video','new-video');
DROP FUNCTION IF EXISTS worker_deletion_failure() CASCADE;
${['fail-stack-delete','fail-promote','fail-asset','fail-quota','fail-moves'].includes(name)?`CREATE FUNCTION worker_deletion_failure() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'deletion fixture ${name} failure'; END $$;CREATE TRIGGER worker_deletion_failure BEFORE ${{'fail-stack-delete':'DELETE ON stack','fail-promote':'UPDATE ON stack','fail-asset':'DELETE ON asset','fail-quota':'UPDATE ON "user"','fail-moves':'DELETE ON move_history'}[name]} FOR EACH ROW EXECUTE FUNCTION worker_deletion_failure();`:''}
${name==='skip-promote'?`CREATE FUNCTION worker_deletion_failure() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$;CREATE TRIGGER worker_deletion_failure BEFORE UPDATE ON stack FOR EACH ROW EXECUTE FUNCTION worker_deletion_failure();`:''}
${name==='missing'?`DELETE FROM asset WHERE id='${target}';`:''}`;
  await pool.query(setup);
  const service=Object.create(AssetService.prototype),notifications=Object.create(NotificationService.prototype),moves=Object.create(StorageTemplateService.prototype),events=Object.create(EventRepository.prototype),jobs=Object.create(JobRepository.prototype);let emitted=[],sent=[];
  Object.defineProperty(jobs,'handlers',{value:{AssetDelete:{queueName:'backgroundTask'},FileDelete:{queueName:'backgroundTask'}}});Object.defineProperty(jobs,'moduleRef',{value:{get(){return{async addBulk(items){for(const item of items){if(name==='fail-motion'&&item.name==='AssetDelete'||name==='fail-files'&&item.name==='FileDelete')throw new Error('deletion fixture '+name+' failure');emitted.push(JSON.parse(JSON.stringify({name:item.name,data:item.data})));}}};}}});
  Object.defineProperty(notifications,'websocketRepository',{value:{clientSend(event,room,...data){if(name==='fail-notification')throw new Error('deletion fixture fail-notification failure');sent.push({event,room,data});}}});Object.defineProperty(moves,'moveRepository',{value:new MoveRepository(db)});Object.defineProperty(moves,'logger',{value:new LoggingRepository(undefined,undefined)});
  Object.defineProperty(events,'emitHandlers',{value:{AssetDelete:[{handler:notifications.onAssetDelete.bind(notifications),server:false},{handler:moves.handleMoveHistoryCleanup.bind(moves),server:false}]}});
  for(const [key,value]of Object.entries({assetJobRepository:new AssetJobRepository(db),assetRepository:new AssetRepository(db),stackRepository:new StackRepository(db),userRepository:new UserRepository(db),eventRepository:events,jobRepository:jobs}))Object.defineProperty(service,key,{value});
  const data={id:target};if(!['omitted','omitted-motion'].includes(name))data.deleteOnDisk=name!=='keep-files';const steps=[];
  for(let iteration=0;iteration<2;iteration++){
   emitted=[];sent=[];let outcome='',error='';try{outcome=await service.handleAssetDeletion(data);}catch(cause){error=cause.message;}
   steps.push({outcome,error,jobs:emitted,notifications:sent,state:(await pool.query(stateSQL)).rows[0].state});
  }
  if(name==='normal'){assert.equal(steps[0].outcome,'success');assert.equal(steps[0].jobs[0].data.files.length,9);assert.equal(steps[1].outcome,'failed');}
  cases.push({name,setup,data,steps});
 }
 fs.writeFileSync('/tmp/worker-asset-delete-original.json',JSON.stringify({kind:'original_worker_asset_delete',now:new NativeDate(fixed).toISOString(),cases}));console.log(JSON.stringify({kind:'original_worker_asset_delete',cases:cases.length,steps:cases.length*2}));
 }finally{global.Date=NativeDate;await db.destroy();await pool.end();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
