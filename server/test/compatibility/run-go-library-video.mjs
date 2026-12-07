/** 通过独立 HTTP 客户端验证外部视频实际扫描、直接播放、HLS、分享权限及原片保留；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';

const state=resolve(process.argv[2]??'');
assert(process.argv[2]?.startsWith('/'),'Absolute private stack state is required');
const repository=resolve(dirname(fileURLToPath(import.meta.url)),'../../..');
assert(state!==repository&&!state.startsWith(repository+'/'),'Private state must be outside the repository');
const identity=JSON.parse(readFileSync(resolve(state,'identity.json'),'utf8'));
assert.equal(identity.project,`immich-contract-${createHash('sha256').update(state).digest('hex').slice(0,10)}`);
const container=JSON.parse(execFileSync('docker',['inspect',`${identity.project}-api-1`],{encoding:'utf8'}))[0];
assert.equal(container.Image,identity.api);
// 同一客户端允许冻结的 TS 参照和 Go 候选，实际镜像身份写入运行证据。
assert.equal(container.Config.Labels['com.docker.compose.project'],identity.project);
assert(container.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
const network=container.NetworkSettings.Networks[`${identity.project}_default`];
assert(network?.IPAddress);
assert.equal(JSON.parse(execFileSync('docker',['network','inspect',network.NetworkID],{encoding:'utf8'}))[0].Internal,true);
const database=JSON.parse(execFileSync('docker',['inspect',`${identity.project}-database-1`],{encoding:'utf8'}))[0];
assert.equal(database.Config.Labels['com.docker.compose.project'],identity.project);
assert.equal(database.Image,identity.postgres);
assert(database.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
const worker=JSON.parse(execFileSync('docker',['inspect',identity.project+'-worker-1'],{encoding:'utf8'}))[0];
assert.equal(worker.Image,identity.worker||identity.api);assert.equal(worker.Config.Labels['com.docker.compose.project'],identity.project);assert(worker.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
assert(container.Mounts.some(m=>m.Name===identity.project+'_external'&&m.Destination==='/external'));assert(worker.Mounts.some(m=>m.Name===identity.project+'_external'&&m.Destination==='/external'));
const base=`http://${network.IPAddress}:2283`;
const runID=`library1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let cleanup;let adminToken;

/** redact 递归隐藏 value 中的会话和密钥字符串，保留正文结构供独立评审；布尔密码状态保留。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

/** 对 method/path 发起实际请求并严格核对 status；body 为协议 DTO，token 为本次内存会话。
 * 返回解析正文和响应头；只保存状态、标签与正文摘要，不把登录或密钥凭据写入证据。
 */
async function request(label,method,path,status,body,token,headers={}){
 const h={...headers};if(token)h.Authorization=`Bearer ${token}`;if(body!==undefined)h['content-type']='application/json';
 const response=await fetch(base+path,{method,headers:h,body:body===undefined?undefined:JSON.stringify(body),redirect:'manual',signal:AbortSignal.timeout(10000)});
 const bytes=Buffer.from(await response.arrayBuffer());const value=bytes.length?(response.headers.get('content-type')?.includes('application/json')?JSON.parse(bytes.toString()):bytes.toString()):null;
 records.push({label,method,path,status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',bytes:bytes.length,response:redact(value)});
 writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));
 assert.equal(response.status,status,`${label}: unexpected status`);
 if(status===204)assert.equal(bytes.length,0);
 return {body:value,headers:response.headers};
}

/** 对专属 database 容器执行 sql，返回纯文本；调用者只拼接已验证的测试 UUID 或摘要十六进制。
 * 此入口只读核验本轮持久化及清理终态，不作为业务写 API 的替代。
 */
function sql(statement){return execFileSync('docker',['exec','-i',`${identity.project}-database-1`,'psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}

/** 验证 value 是本轮可安全用于精确 SQL 清理的 UUID，返回单引号包裹的 SQL UUID 常量。 */
function uuid(value){assert.match(value,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);return `'${value}'`;}


const assets=[];const protocolEvidence=[];const libraries=[];const fixtureRoot="/external/"+runID;let fixtureCreated=false;const fileFixtures=[];let originalConfig;let owner;const leases=[];const decoded=[];
/** upload 发起 label 对应的真实 multipart；token 为本轮身份，bytes/filename 为合成媒体，expected 为状态码。
 * extra 覆盖已知表单字段，headers 为可选预判重头；返回解析正文，不保存凭据或媒体原文。
 */
async function upload(label,token,bytes,filename,expected,extra={},headers={}){
 const form=new FormData();for(const [key,value] of Object.entries({fileCreatedAt:'1970-01-02T12:00:00.000Z',fileModifiedAt:'1970-01-02T12:00:00.000Z',...extra}))form.set(key,value);
 form.set('assetData',new Blob([bytes]),filename);
 const response=await fetch(base+'/api/assets',{method:'POST',headers:{Authorization:`Bearer ${token}`,...headers},body:form,signal:AbortSignal.timeout(20000)});const value=await response.json();
 records.push({label,method:'POST',path:'/api/assets',status:response.status,expectedStatus:expected,result:response.status===expected?'passed':'failed',response:redact(value)});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,expected,`${label}: unexpected status`);return value;
}
/** metadata 等待 id 在原 worker 实际完成，ownerID 限定本轮资产；返回独立只读查询的状态、尺寸与任务次数。 */
async function metadata(id,ownerID){const deadline=Date.now()+60000;while(true){const rows=JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('id',a.id,'width',a.width,'height',a.height,'state',t.status,'attempts',t.attempts,'thumbnail',f.path,'size',e."fileSizeInByte")),'[]'::json) FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='thumbnail' AND NOT f."isEdited" WHERE a.id=${uuid(id)} AND a."ownerId"=${uuid(ownerID)}; COMMIT;`));const row=rows[0];assert(row?.state!=='failed',JSON.stringify(row));if(row?.state==='completed'){assert.equal(sql("SELECT count(*) FROM asset WHERE id="+uuid(id)+" AND \"fileCreatedAt\">='1970-01-01T00:00:00Z' AND \"fileCreatedAt\"<'1971-01-01T00:00:00Z';"),'1','Worker media timestamp must remain in 1970');return row};assert(Date.now()<deadline,'Original worker did not complete actual metadata');await new Promise(resolve=>setTimeout(resolve,300));}}


/** setGroup 通过 actor 的真实批量修改接口将 ids 关联至 group，不以 SQL 伪造分组。 */

/** literal 为本轮已知字符串生成精确 SQL 只读查询参数；业务写入全部经过 HTTP 或原 worker。 */
function literal(value){return "'"+value.replaceAll("'","''")+"'";}
/** workerFiles 在原 worker 的独立样本卷执行固定 program，value 为本轮路径和合成文件；不调用应用内部逻辑。 */
function workerFiles(program,value){assert(fixtureRoot.startsWith('/external/library1970-')&&!fixtureRoot.slice('/external/'.length).includes('/'));return execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',program],{input:JSON.stringify(value),encoding:'utf8'}).trim();}
/** libraryAssets 独立只读检查 id 对应真实资产、原 worker 任务与拍摄年份，不写入或伪造终态。 */
function libraryAssets(id){return JSON.parse(sql('SELECT COALESCE(json_agg(row_to_json(r)),\'[]\'::json) FROM (SELECT a.id,a."originalPath",a."isOffline",a."deletedAt",a.visibility,a.width,a.height,a.status,extract(year from a."fileCreatedAt") AS year,t.status AS task_status,e."fileSizeInByte" AS size FROM asset a LEFT JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"=\'metadata-extraction\' LEFT JOIN asset_exif e ON e."assetId"=a.id WHERE a."libraryId"='+uuid(id)+' ORDER BY a."originalPath") r;'));}
/** waitAssets 等待 id 的真实状态满足 predicate；终态摘要保存到私有目录，失败任务会使验收失败。 */
async function waitAssets(id,predicate){const end=Date.now()+60000;while(true){const rows=libraryAssets(id);writeFileSync(resolve(output,'library-terminal-'+id+'.json'),JSON.stringify(rows,null,2));assert(!rows.some(x=>x.task_status==='failed'),'Original metadata worker failed');if(predicate(rows))return rows;assert(Date.now()<end,'Library terminal assertion timed out');await new Promise(ok=>setTimeout(ok,200));}}
/** binary 请求本轮媒体的 path，并与 expected 精确字节比较；可选 status/headers 用于 Range。 */
async function binary(label,path,token,expected,status=200,headers={}){const response=await fetch(base+path,{headers:{Authorization:'Bearer '+token,...headers},signal:AbortSignal.timeout(15000)});const value=Buffer.from(await response.arrayBuffer());records.push({label,method:'GET',path,status:response.status,expectedStatus:status,result:response.status===status&&value.equals(expected)?'passed':'failed'});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,status,label);assert(value.equals(expected),label+' bytes differ');}/** mediaTool 在无网络/无挂载的冻结 worker 镜像运行独立 FFmpeg/ffprobe，以 input 为媒体，不访问图库。 */
function mediaTool(command,args,input){return execFileSync('docker',['run','--rm','--interactive','--network','none','--memory','512m','--cap-drop','ALL','--security-opt','no-new-privileges:true','--entrypoint',command,identity.worker||identity.api,...args],{input,maxBuffer:16*1024*1024,timeout:30000});}
/** mediaPath 从 main 的真实相对链接解析子列表，仅使用原文 URL，不拼造会话成功。 */
function mediaPath(main,mainPath,index=0){const lines=main.split('\n').filter(x=>x&&!x.startsWith('#'));assert(lines.length>index);return new URL(lines[index],base+mainPath).pathname;}
/** sessionFrom 从 path 的原主列表链接提取真实租约 UUID，所有文件路径仍交 HTTP 处理。 */
function sessionFrom(path){const match=path.match(/\/([a-f0-9-]{36})\/\d+\/playlist\.m3u8$/);assert(match);uuid(match[1]);return match[1];}
/** decode 将 init 与 fragment 交独立解码器；expected 为实际档位尺寸，audio 可选校验音轨存在性。 */
function decode(label,init,fragment,expected,audio){const playable=Buffer.concat([init,fragment]);const probe=JSON.parse(mediaTool('/usr/bin/ffprobe',['-v','error','-show_entries','stream=codec_name,codec_type,width,height','-of','json','pipe:0'],playable));const video=probe.streams.find(x=>x.codec_type==='video');assert.deepEqual([video.width,video.height],expected);if(audio!==undefined)assert.equal(probe.streams.some(x=>x.codec_type==='audio'),audio);mediaTool('/usr/bin/ffmpeg',['-v','error','-threads','2','-i','pipe:0','-map','0:v:0','-f','null','-'],playable);decoded.push({label,decoded:true,probe});writeFileSync(resolve(output,'decode.json'),JSON.stringify(decoded,null,2));}

/** fetchMedia 通过 HTTP 读取 path，记录实际状态；返回真实媒体供独立解码，不伪造 worker 文件。 */
async function fetchMedia(label,path,token,headers={},expected=200){const response=await fetch(base+path,{headers:{...(token?{Authorization:'Bearer '+token}:{}),...headers},signal:AbortSignal.timeout(25000)});const bytes=Buffer.from(await response.arrayBuffer());records.push({label,method:'GET',path,status:response.status,expectedStatus:expected,result:response.status===expected?'passed':'failed',bytes:bytes.length});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,expected,label);return bytes;}
/** closeLeases 仅结束本轮视频的租约并等待原 worker 删除会话行和缓存目录。 */
async function closeLeases(){for(const lease of leases.splice(0)){await request('end-external-hls-session','DELETE','/api/assets/'+lease.assetID+'/video/stream/'+lease.id,204,undefined,owner.accessToken);const end=Date.now()+30000;while(sql('SELECT count(*) FROM video_stream_session WHERE id='+uuid(lease.id)+';')!=='0'){assert(Date.now()<end,'External HLS lease not released');await new Promise(ok=>setTimeout(ok,100));}const folder='/data/encoded-video/'+owner.id+'/'+lease.id.slice(0,2)+'/'+lease.id.slice(2,4)+'/'+lease.id;assert.equal(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','process.stdout.write(String(require("fs").existsSync(process.argv[1])))',folder],{encoding:'utf8'}),'false');}}
/** exerciseHLS 请求主表、变体和真实分片，headers 指定分享身份；返回已独立解码的播放租约。 */
async function exerciseHLS(label,assetID,token,headers={}){const mainPath='/api/assets/'+assetID+'/video/stream/main.m3u8';const main=(await request(label+'-main','GET',mainPath,200,undefined,token,headers)).body;assert(main.startsWith('#EXTM3U'));const path=mediaPath(main,mainPath),id=sessionFrom(path);leases.push({id,assetID});const playlist=(await request(label+'-playlist','GET',path,200,undefined,token,headers)).body;assert(playlist.includes('#EXT-X-MAP'));const root=path.slice(0,path.lastIndexOf('/')+1);const init=await fetchMedia(label+'-init',root+'init.mp4',token,headers),fragment=await fetchMedia(label+'-segment',root+'seg_0.m4s',token,headers);decode(label,init,fragment,[720,480],true);return {id,path,root};}
try{
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;const actors=[];for(const name of ['a','b']){const credentials={email:runID+'-'+name+'@example.invalid',password:randomBytes(20).toString('hex'),name,avatarColor:'blue',shouldChangePassword:false};const u=(await request('create-'+name,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:u.id});actors.push({...((await request('login-'+name,'POST','/api/auth/login',201,credentials)).body),id:u.id});}const[a,b]=actors;owner=a;
 const bytes=mediaTool('/usr/bin/ffmpeg',['-hide_banner','-loglevel','error','-f','lavfi','-i','testsrc2=size=960x640:rate=24','-f','lavfi','-i','sine=frequency=440:sample_rate=48000','-t','4','-c:v','libx264','-preset','ultrafast','-threads','2','-pix_fmt','yuv420p','-c:a','aac','-metadata','creation_time=1970-01-02T12:00:00Z','-movflags','frag_keyframe+empty_moov','-f','mp4','pipe:1']);const root=fixtureRoot+'/video',path=root+'/external.mp4';fileFixtures.push({path,base64:bytes.toString('base64'),sha256:createHash('sha256').update(bytes).digest('hex')});fixtureCreated=true;
 workerFiles('const fs=require("fs"),p=require("path");let s="";process.stdin.on("data",x=>s+=x).on("end",()=>{const v=JSON.parse(s);for(const f of v.files){if(!f.path.startsWith(v.root+"/"))throw Error("fixture path escaped");fs.mkdirSync(p.dirname(f.path),{recursive:true});fs.writeFileSync(f.path,Buffer.from(f.base64,"base64"),{flag:"wx"});fs.utimesSync(f.path,new Date("1970-01-02T12:00:00Z"),new Date("1970-01-02T12:00:00Z"));}});',{root:fixtureRoot,files:fileFixtures});
 const library=(await request('external-video-library-create','POST','/api/libraries',201,{ownerId:a.id,name:'External video',importPaths:[root]},adminToken)).body;libraries.push(library.id);await request('external-video-scan','POST','/api/libraries/'+library.id+'/scan',204,{},adminToken);const rows=await waitAssets(library.id,rows=>rows.length===1&&rows[0].task_status==='completed'&&rows[0].year===1970&&rows[0].width===960&&rows[0].height===640);const video=rows[0];assets.push(video.id);assert.equal(video.originalPath,path);const ready=Date.now()+30000;while(sql('SELECT count(*) FROM asset_video v JOIN asset_keyframe k ON k."assetId"=v."assetId" WHERE v."assetId"='+uuid(video.id)+';')!=='1'){assert(Date.now()<ready,'External video probe/keyframes not ready');await new Promise(ok=>setTimeout(ok,100));}
 assert.deepEqual((await request('external-video-stats','GET','/api/libraries/'+library.id+'/statistics',200,undefined,adminToken)).body,{photos:0,videos:1,total:1,usage:bytes.length});await binary('external-video-original','/api/assets/'+video.id+'/original',a.accessToken,bytes);await binary('external-video-original-range','/api/assets/'+video.id+'/original',a.accessToken,bytes.subarray(0,16),206,{Range:'bytes=0-15'});await request('external-video-other-original','GET','/api/assets/'+video.id+'/original',404,undefined,b.accessToken);
 const playback=await fetchMedia('external-video-direct-playback','/api/assets/'+video.id+'/video/playback',a.accessToken);const probe=JSON.parse(mediaTool('/usr/bin/ffprobe',['-v','error','-show_entries','stream=codec_type,width,height','-of','json','pipe:0'],playback));assert(probe.streams.some(x=>x.codec_type==='video'));mediaTool('/usr/bin/ffmpeg',['-v','error','-threads','2','-i','pipe:0','-map','0:v:0','-f','null','-'],playback);const range=await fetchMedia('external-video-playback-range','/api/assets/'+video.id+'/video/playback',a.accessToken,{Range:'bytes=0-15'},206);assert(range.equals(playback.subarray(0,16)));
 originalConfig=(await request('external-video-original-config','GET','/api/admin/config',200,undefined,adminToken)).body;const enabled=structuredClone(originalConfig);enabled.ffmpeg.realtime={enabled:true,videoCodecs:['h264'],resolutions:[480]};await request('external-video-enable-hls','PUT','/api/admin/config',200,enabled,adminToken);
 const normal=await exerciseHLS('external-video-owner',video.id,a.accessToken);await request('external-video-other-hls','GET',normal.path,400,undefined,b.accessToken);
 const link=(await request('external-video-share-create','POST','/api/shared-links',201,{type:'INDIVIDUAL',assetIds:[video.id],showMetadata:false,allowDownload:false},a.accessToken)).body;const shareHeaders={'x-immich-share-key':link.key};await request('external-video-share-download-denied','GET','/api/assets/'+video.id+'/original',404,undefined,undefined,shareHeaders);const shared=await exerciseHLS('external-video-shared',video.id,undefined,shareHeaders);await request('external-video-share-revoke','DELETE','/api/shared-links/'+link.id,204,undefined,a.accessToken);await request('external-video-share-revoked-hls','GET',shared.path,401,undefined,undefined,shareHeaders);
 await closeLeases();assert.equal(sql('SELECT count(*) FROM video_stream_session WHERE "assetId"='+uuid(video.id)+';'),'0');await binary('external-video-original-after-hls','/api/assets/'+video.id+'/original',a.accessToken,bytes);
 await request('external-video-library-delete','DELETE','/api/libraries/'+library.id,204,undefined,adminToken);await waitAssets(library.id,rows=>rows.length===0);const hash=workerFiles('const fs=require("fs"),c=require("crypto");let s="";process.stdin.on("data",x=>s+=x).on("end",()=>{const v=JSON.parse(s);if(!v.path.startsWith(v.root+"/"))throw Error("fixture escaped");process.stdout.write(c.createHash("sha256").update(fs.readFileSync(v.path)).digest("hex"));});',{root:fixtureRoot,path});assert.equal(hash,fileFixtures[0].sha256);protocolEvidence.push({kind:'Actual external H264/AAC video scan -> original worker probe -> native file/Range -> original worker HLS -> independent decode',externalVideos:1,actualFileCreatedYear1970:true,videoStatisticsChecked:true,directPlaybackDecoded:true,hlsDecoded:decoded.map(x=>x.label),sharedViewWithoutDownload:true,revocationChecked:true,leasesAndDirectoriesRemoved:true,originalPreservedAfterLibraryDelete:true,pending:'Other external codecs/rotation/odd dimensions, watcher/fault/concurrency cases and full client contracts remain open'});
}catch(error){failure={message:error.message};}
finally{
 try{await closeLeases();if(originalConfig){await request('restore-external-video-config','PUT','/api/admin/config',200,originalConfig,adminToken);originalConfig=undefined;}}
 catch(error){failure??={message:error.message};}

 try{if(users.length){for(const user of users){await request('cleanup-user-worker','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);const end=Date.now()+60000;while(sql('SELECT count(*) FROM "user" WHERE id='+uuid(user.id)+';')!=='0'){assert(Date.now()<end,'User cleanup did not finish');await new Promise(ok=>setTimeout(ok,250));}}const ids=users.map(x=>uuid(x.id)).join(',');assert.equal(sql('SELECT count(*) FROM asset WHERE "ownerId" IN ('+ids+');'),'0');assert.equal(sql('SELECT count(*) FROM library WHERE "ownerId" IN ('+ids+');'),'0');cleanup={method:'HTTP user deletion -> original worker; read-only asset/library terminal check; exact owned external fixture removal',remainingUsers:0,remainingAssets:0,remainingLibraries:0};}if(fixtureCreated){workerFiles('const fs=require("fs");let s="";process.stdin.on("data",x=>s+=x).on("end",()=>{const {root}=JSON.parse(s);if(!root.startsWith("/external/")||!/^library1970-[0-9]+-[a-f0-9]+$/.test(root.slice(10)))throw Error("fixture root escaped");fs.rmSync(root,{recursive:true,force:true});});',{root:fixtureRoot});cleanup.externalFixtureRemoved=true;}}
 catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'partial_library_video_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'External H264/AAC original/Range, direct playback and owner/shared HLS subset only; other codecs, watcher/fault/concurrency and clients remain open',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
