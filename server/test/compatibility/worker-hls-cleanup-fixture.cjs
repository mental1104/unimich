/** 冻结原 HLS 清理、PG 850 锁与真实合成目录；只连接本轮专属 loopback 数据库。 */
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),crypto=require('node:crypto');
const {createRequire}=require('node:module'),r=createRequire('/usr/src/app/server/package.json'),{Pool}=r('pg'),{Kysely}=r('kysely'),AsyncLock=r('async-lock'),{getKyselyConfig}=r('./dist/utils/database.js');
const {TranscodingService}=r('./dist/services/transcoding.service.js'),{VideoStreamRepository}=r('./dist/repositories/video-stream.repository.js'),{DatabaseRepository}=r('./dist/repositories/database.repository.js'),{StorageRepository}=r('./dist/repositories/storage.repository.js'),{LoggingRepository}=r('./dist/repositories/logging.repository.js'),{StorageCore}=r('./dist/cores/storage.core.js');
const root='/tmp/unimich-hls-cleanup',media=root+'/media',now='2026-12-08T12:00:00.123Z',nativeDate=Date,fixed=Date.parse(now),owner='20000000-0000-4000-8000-000000000001',other='20000000-0000-4000-8000-000000000002';
/** FixtureDate 固定原 new Date()，带参构造保留驱动解析，确保毫秒和微秒边界可复现。 */
class FixtureDate extends nativeDate{constructor(...args){if(args.length)super(...args);else super(fixed);}static now(){return fixed;}}
/** sessionID 只生成明确 1..8 合成 UUID，不接受数据库/宿主输入。 */
function sessionID(n){return '40000000-0000-4000-8000-'+String(n).padStart(12,'0');}
const stateSQL=`SELECT jsonb_build_object('sessions',COALESCE((SELECT jsonb_agg(jsonb_build_object('id',id,'assetId',"assetId",'expiresAt',"expiresAt"::text)ORDER BY id)FROM video_stream_session),'[]'::jsonb),'variants',COALESCE((SELECT jsonb_agg(to_jsonb(v)ORDER BY id)FROM video_stream_variant v),'[]'::jsonb),'segments',COALESCE((SELECT jsonb_agg(to_jsonb(s)ORDER BY id)FROM video_stream_segment s),'[]'::jsonb),'deleted',COALESCE((SELECT jsonb_agg(id ORDER BY id)FROM trace),'[]'::jsonb))AS state`;
/** snapshot 只遍历本轮固定合成根，链接只记录目标，文件比较摘要。 */
function snapshot(){const result=[];function walk(relative){for(const name of fs.readdirSync(path.join(root,relative)).sort()){const rel=path.posix.join(relative,name),full=path.join(root,rel),stat=fs.lstatSync(full);if(stat.isSymbolicLink())result.push({path:rel,link:fs.readlinkSync(full)});else if(stat.isDirectory()){result.push({path:rel,directory:true});walk(rel);}else result.push({path:rel,sha256:crypto.createHash('sha256').update(fs.readFileSync(full)).digest('hex')});}}walk('');return result;}
/** seedFiles 在媒体根/显式临时根创建八个缓存及原片/长期视频哨兵，不扫描其他目录。 */
function seedFiles(fixture){fs.rmSync(root,{recursive:true,force:true});for(let n=1;n<=8;n++){const id=sessionID(n),ownerId=[4,5,6,8].includes(n)?other:owner,dir=path.join(fixture.temp?root+'/temp':media+'/encoded-video',ownerId,id.slice(0,2),id.slice(2,4),id);if(!fixture.missingDirs){fs.mkdirSync(dir,{recursive:true});fs.writeFileSync(dir+'/segment.m4s','segment-'+n);}if(fixture.link&&n===1){fs.rmSync(dir,{recursive:true,force:true});fs.mkdirSync(path.dirname(dir),{recursive:true});fs.symlinkSync(root+'/external',dir);}}
 for(const[p,content]of[[root+'/external/keep.txt','external'],[media+'/upload/original.jpg','original'],[media+'/encoded-video/'+owner+'/normal-video.mp4','long-term']]){fs.mkdirSync(path.dirname(p),{recursive:true});fs.writeFileSync(p,content);}}
/** setupSQL 只建本路径最小关系、级联和故障触发器，不是生产 DDL。 */
function setupSQL(fixture){return `DROP TABLE IF EXISTS asset,video_stream_session,video_stream_variant,video_stream_segment,trace CASCADE;
CREATE TABLE asset(id uuid PRIMARY KEY,"ownerId" uuid,status text);INSERT INTO asset VALUES('10000000-0000-4000-8000-000000000001','${owner}','active'),('10000000-0000-4000-8000-000000000002','${other}','deleted');
CREATE TABLE video_stream_session(id uuid PRIMARY KEY,"assetId" uuid,"expiresAt" timestamptz);CREATE TABLE video_stream_variant(id int PRIMARY KEY,"sessionId" uuid REFERENCES video_stream_session ON DELETE CASCADE);CREATE TABLE video_stream_segment(id int PRIMARY KEY,"variantId" int REFERENCES video_stream_variant ON DELETE CASCADE);CREATE TABLE trace(id uuid);
INSERT INTO video_stream_session SELECT ('40000000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid,('10000000-0000-4000-8000-'||lpad(a::text,12,'0'))::uuid,d FROM(VALUES(1,1,'${now}'::timestamptz-interval '1 microsecond'),(2,1,'${now}'::timestamptz),(3,1,'${now}'::timestamptz+interval '1 microsecond'),(4,2,'${now}'::timestamptz+interval '1 day'),(5,2,'-infinity'::timestamptz),(6,2,'infinity'::timestamptz),(7,99,'${now}'::timestamptz-interval '1 day'),(8,2,NULL::timestamptz))v(n,a,d);
INSERT INTO video_stream_variant SELECT row_number()OVER(ORDER BY id),id FROM video_stream_session;INSERT INTO video_stream_segment SELECT id,id FROM video_stream_variant;
${fixture.empty?'DELETE FROM video_stream_session;':''}
CREATE OR REPLACE FUNCTION fixture_hls_delete()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN IF ${fixture.zeroDelete?'true':'false'} AND OLD.id='${sessionID(1)}'::uuid THEN RETURN NULL;END IF;IF ${fixture.deleteError?'true':'false'} AND OLD.id='${sessionID(1)}'::uuid THEN RAISE EXCEPTION 'hls fixture delete failure';END IF;INSERT INTO trace VALUES(OLD.id);RETURN OLD;END$$;CREATE TRIGGER fixture_delete BEFORE DELETE ON video_stream_session FOR EACH ROW EXECUTE FUNCTION fixture_hls_delete();`;}
const queryFailSetup=`CREATE OR REPLACE FUNCTION fixture_hls_query_fail()RETURNS uuid LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'hls fixture query failure';END$$;ALTER TABLE video_stream_session RENAME TO hls_hidden;CREATE VIEW video_stream_session AS SELECT fixture_hls_query_fail()AS id,'10000000-0000-4000-8000-000000000001'::uuid AS "assetId",'1970-01-01'::timestamptz AS "expiresAt";`;
const queryFailRestore='DROP VIEW video_stream_session;ALTER TABLE hls_hidden RENAME TO video_stream_session;';
/** main 执行真实原服务/锁/仓库；首错返回后显式等待已启动会话收束，再比较独立终态。 */
async function main(){
 const url=new URL(process.env.UNIMICH_WORKER_TEST_DATABASE_URL);assert.equal(url.hostname,'127.0.0.1');assert(url.pathname.startsWith('/unimich_worker_test_'));assert.equal(process.env.UNIMICH_WORKER_HLS_CLEANUP_TEST,'isolated');
 const pool=new Pool({connectionString:url.toString(),max:1}),db=new Kysely(getKyselyConfig({connectionType:'url',url:url.toString()}));global.Date=FixtureDate;StorageCore.setMediaLocation(media);
 try{
  const definitions=[{name:'normal'},{name:'empty',empty:true},{name:'explicit-temp',temp:true},{name:'missing-directories',missingDirs:true},{name:'leaf-link',link:true},{name:'invalid-temp',invalid:true},{name:'empty-invalid-temp',empty:true,invalid:true},{name:'query-error',queryError:true},{name:'directory-error',dirError:true},{name:'delete-error',deleteError:true},{name:'directory-enoent',dirENOENT:true},{name:'heartbeat-after-selection',renew:true},{name:'zero-delete',zeroDelete:true}],cases=[];
  for(const fixture of definitions){const setup=setupSQL(fixture);await pool.query(setup);seedFiles(fixture);const tempDir=fixture.temp?root+'/temp':fixture.invalid?'relative-temp':'';if(tempDir)process.env.IMMICH_HLS_TEMP_DIR=tempDir;else delete process.env.IMMICH_HLS_TEMP_DIR;
   const originalDB=Object.create(DatabaseRepository.prototype);Object.defineProperty(originalDB,'db',{value:db});Object.defineProperty(originalDB,'asyncLock',{value:new AsyncLock()});
   const originalVideo=new VideoStreamRepository(db),originalStorage=new StorageRepository(new LoggingRepository(undefined,undefined)),steps=[];let pending=new Set(),waiters=[],calls=[];
   /** finish 标记单个会话的完整文件/数据库链结束，所有在途结束后唤醒收束等待者。 */
   function finish(id){pending.delete(id);if(pending.size===0){for(const done of waiters)done();waiters=[];}}
   const video={async getExpiredSessions(){const rows=await originalVideo.getExpiredSessions();if(fixture.renew)await pool.query(`UPDATE video_stream_session SET "expiresAt"='${now}'::timestamptz+interval '1 day' WHERE id='${sessionID(1)}'`);return rows;},async deleteSession(id){try{return await originalVideo.deleteSession(id);}finally{finish(id);}}};
   const files={async unlinkDir(dir,options){assert.deepEqual(options,{recursive:true,force:true});const id=path.basename(dir);calls.push(path.relative(root,dir));if(fixture.dirError&&id===sessionID(1))throw new Error('hls fixture directory failure');if(fixture.dirENOENT&&id===sessionID(1))throw Object.assign(new Error('hls fixture missing directory'),{code:'ENOENT'});return originalStorage.unlinkDir(dir,options);}};
   const service=Object.create(TranscodingService.prototype);for(const[key,value]of Object.entries({databaseRepository:originalDB,videoStreamRepository:video,storageRepository:files,logger:new LoggingRepository(undefined,undefined)}))Object.defineProperty(service,key,{value});const remove=service.removeSessionDir.bind(service);Object.defineProperty(service,'removeSessionDir',{value:async session=>{pending.add(session.id);try{return await remove(session);}catch(error){finish(session.id);throw error;}}});
   for(let repeat=0;repeat<2;repeat++){
    calls=[];if(fixture.queryError)await pool.query(queryFailSetup);let error='';try{const value=await service.onHlsSessionCleanup();assert.equal(value,undefined);}catch(cause){error=cause.message;}
    while(pending.size)await new Promise(resolve=>waiters.push(resolve));if(fixture.queryError)await pool.query(queryFailRestore);
    const expected=fixture.invalid&&!fixture.empty?'IMMICH_HLS_TEMP_DIR must be an absolute path':fixture.queryError?'hls fixture query failure':fixture.dirError?'hls fixture directory failure':fixture.deleteError?'hls fixture delete failure':'';assert.equal(error,expected);
    const probe=(await pool.query('SELECT pg_try_advisory_lock(850)AS available')).rows[0].available;assert.equal(probe,true);await pool.query('SELECT pg_advisory_unlock(850)');
    steps.push({error,outcome:'',calls:calls.sort(),state:(await pool.query(stateSQL)).rows[0].state,files:snapshot(),lockReleased:true});
   }
   if(fixture.name==='normal')assert.deepEqual(steps[0].state.deleted,[1,2,5].map(sessionID));
   cases.push({...fixture,setup,tempDir,steps});
  }
  fs.writeFileSync('/tmp/worker-hls-cleanup-original.json',JSON.stringify({kind:'original_worker_hls_cleanup',root,media,now,stateSQL,queryFailSetup,queryFailRestore,cases}));console.log(JSON.stringify({kind:'original_worker_hls_cleanup',cases:cases.length,steps:cases.length*2}));
 }finally{global.Date=nativeDate;delete process.env.IMMICH_HLS_TEMP_DIR;fs.rmSync(root,{recursive:true,force:true});await db.destroy();await pool.end();}
}
main().catch(error=>{console.error(error);process.exitCode=1;});
