/** 通过独立 HTTP 客户端验证原 worker 生成的真实 HLS、复用/预览/分享范围和租约清理；只接受归属明确的隔离栈。 */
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
const base=`http://${network.IPAddress}:2283`;
const runID=`hls1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 const bytes=Buffer.from(await response.arrayBuffer());const value=bytes.length?(response.headers.get("content-type")?.includes("json")?JSON.parse(bytes.toString()):bytes.toString()):null;
 records.push({label,method,path:path.replace(/([?&](?:key|sessionKey|apiKey)=)[^&]*/g,'$1<redacted>'),status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',bytes:bytes.length,response:redact(value)});
 writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));
 assert.equal(response.status,status,`${label}: unexpected status`);
 if(status===204)assert.equal(bytes.length,0);
 return {body:value,headers:response.headers};
}

/** 对专属 database 容器执行 sql，返回纯文本；调用者只拼接已验证的测试 UUID 或摘要十六进制。
 * 此入口用于独立持久化核验和精确夹具 teardown，不作为业务 API 成功证据。
 */
function sql(statement){return execFileSync('docker',['exec','-i',`${identity.project}-database-1`,'psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}

/** 验证 value 是本轮可安全用于精确 SQL 清理的 UUID，返回单引号包裹的 SQL UUID 常量。 */
function uuid(value){assert.match(value,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);return `'${value}'`;}


const assets=[];const protocolEvidence=[];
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
async function metadata(id,ownerID){const deadline=Date.now()+60000;while(true){const rows=JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('id',a.id,'width',a.width,'height',a.height,'state',t.status,'attempts',t.attempts,'thumbnail',f.path,'size',e."fileSizeInByte")),'[]'::json) FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='thumbnail' AND NOT f."isEdited" WHERE a.id=${uuid(id)} AND a."ownerId"=${uuid(ownerID)}; COMMIT;`));const row=rows[0];assert(row?.state!=='failed',JSON.stringify(row));if(row?.state==='completed'){return row};assert(Date.now()<deadline,'Original worker did not complete actual metadata');await new Promise(resolve=>setTimeout(resolve,300));}}

let original,owner;const decoded=[];
/** mediaTool 在无网络/无挂载的冻结 worker 镜像运行独立 FFmpeg/ffprobe，以 input 为媒体，不访问图库。 */
function mediaTool(command,args,input){return execFileSync('docker',['run','--rm','--interactive','--network','none','--memory','512m','--cap-drop','ALL','--security-opt','no-new-privileges:true','--entrypoint',command,identity.worker||identity.api,...args],{input,maxBuffer:16*1024*1024,timeout:30000});}
/** binary 获取 path 的真实缓存文件/条件响应，token 和 headers 只用于本轮身份；返回字节及头并保存摘要。 */
async function binary(label,path,status,token,headers={},method='GET'){const response=await fetch(base+path,{method,headers:{...(token?{Authorization:'Bearer '+token}:{}),...headers},signal:AbortSignal.timeout(20000)});const bytes=Buffer.from(await response.arrayBuffer());records.push({label,method,path,status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',bytes:bytes.length,sha1:createHash('sha1').update(bytes).digest('hex'),headers:{type:response.headers.get('content-type'),cache:response.headers.get('cache-control'),range:response.headers.get('content-range'),length:response.headers.get('content-length')}});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,status,label);return {bytes,headers:response.headers};}
/** mediaPath 从 main 的真实相对链接解析子列表，仅使用原文 URL，不拼造会话成功。 */
function mediaPath(main,mainPath,index=0){const lines=main.split('\n').filter(x=>x&&!x.startsWith('#'));assert(lines.length>index);return new URL(lines[index],base+mainPath).pathname;}
/** sessionFrom 从 path 的原主列表链接提取真实租约 UUID，所有文件路径仍交 HTTP 处理。 */
function sessionFrom(path){const match=path.match(/\/([a-f0-9-]{36})\/\d+\/playlist\.m3u8$/);assert(match);uuid(match[1]);return match[1];}
/** decode 将 init 与 fragment 交独立解码器；expected 为实际档位尺寸，audio 可选校验音轨存在性。 */
function decode(label,init,fragment,expected,audio){const playable=Buffer.concat([init,fragment]);const probe=JSON.parse(mediaTool('/usr/bin/ffprobe',['-v','error','-show_entries','stream=codec_name,codec_type,width,height','-of','json','pipe:0'],playable));const video=probe.streams.find(x=>x.codec_type==='video');assert.deepEqual([video.width,video.height],expected);if(audio!==undefined)assert.equal(probe.streams.some(x=>x.codec_type==='audio'),audio);mediaTool('/usr/bin/ffmpeg',['-v','error','-threads','2','-i','pipe:0','-map','0:v:0','-f','null','-'],playable);decoded.push({label,decoded:true,probe});writeFileSync(resolve(output,'decode.json'),JSON.stringify(decoded,null,2));}
/** closeAllSessions 仅结束本轮 HTTP 上传资产的租约并独立等待数据库/目录归零，不删除任意目录。 */
async function closeAllSessions(){if(!assets.length||!owner)return;const ids=assets.map(uuid).join(',');const rows=JSON.parse(sql(`SELECT COALESCE(json_agg(json_build_object('id',s.id,'assetId',s."assetId")),'[]'::json) FROM video_stream_session s JOIN asset a ON a.id=s."assetId" WHERE a.id IN (${ids}) AND a."ownerId"=${uuid(owner.id)};`));for(const row of rows)await request('cleanup-hls-session','DELETE','/api/assets/'+row.assetId+'/video/stream/'+row.id,204,undefined,owner.accessToken);const deadline=Date.now()+30000;while(Number(sql(`SELECT count(*) FROM video_stream_session WHERE "assetId" IN (${ids});`))!==0){assert(Date.now()<deadline,'Worker HLS rows remain');await new Promise(resolve=>setTimeout(resolve,100));}for(const row of rows){const folder='/data/encoded-video/'+owner.id+'/'+row.id.slice(0,2)+'/'+row.id.slice(2,4)+'/'+row.id;assert.equal(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','process.stdout.write(String(require("fs").existsSync(process.argv[1])))',folder],{encoding:'utf8'}),'false');}}
/** restoreConfig 通过真实管理 PUT 恢复原配置，确保原 worker 同样收到恢复通知。 */
async function restoreConfig(){if(original){await request('restore-config','PUT','/api/admin/config',200,original,adminToken);original=undefined;}}
try{
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;const actors=[];for(const suffix of ['a','b']){const credentials={email:runID+'-'+suffix+'@example.invalid',password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actors.push({...((await request('login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id});}const[a,b]=actors;owner=a;original=(await request('config-original','GET','/api/admin/config',200,undefined,adminToken)).body;
 const bytes=mediaTool('/usr/bin/ffmpeg',['-hide_banner','-loglevel','error','-f','lavfi','-i','testsrc2=size=960x640:rate=24','-f','lavfi','-i','sine=frequency=440:sample_rate=48000','-t','4','-c:v','libx264','-preset','ultrafast','-threads','2','-pix_fmt','yuv420p','-c:a','aac','-metadata','creation_time=1970-01-02T12:00:00Z','-metadata','comment='+runID,'-movflags','frag_keyframe+empty_moov','-f','mp4','pipe:1']);const video=await upload('hls-upload',a.accessToken,bytes,'hls.mp4',201);assets.push(video.id);await metadata(video.id,a.id);const ready=Date.now()+30000;while(Number(sql(`SELECT count(*) FROM asset_video v JOIN asset_keyframe k ON k."assetId"=v."assetId" WHERE v."assetId"=${uuid(video.id)};`))!==1){assert(Date.now()<ready);await new Promise(resolve=>setTimeout(resolve,100));}assert.equal(sql(`SELECT extract(year FROM "fileCreatedAt")::int FROM asset WHERE id=${uuid(video.id)};`),'1970');
 const mainPath='/api/assets/'+video.id+'/video/stream/main.m3u8';const disabled=await request('main-disabled','GET',mainPath,400,undefined,a.accessToken);assert.equal(disabled.body.message,'Real-time transcoding is not enabled');assert.equal(disabled.headers.get('cache-control'),'no-cache');assert.deepEqual((await request('capabilities-disabled','GET','/api/fork/video-playback/capabilities',200,undefined,a.accessToken)).body,{version:1,realtimeTranscoding:false});await request('main-other-disabled','GET',mainPath,400,undefined,b.accessToken);await request('main-anonymous','GET',mainPath,401);
 const enabled=structuredClone(original);enabled.ffmpeg.realtime={enabled:true,videoCodecs:['h264'],resolutions:[480]};await request('enable-hls','PUT','/api/admin/config',200,enabled,adminToken);assert.equal((await request('capabilities-enabled','GET','/api/fork/video-playback/capabilities',200,undefined,a.accessToken)).body.realtimeTranscoding,true);
 // iOS 兼容入口必须返回真实列表，并能按原文 stream/ 相对路径取得可解码分片。
 if(process.argv.includes('--ios-playback')){
  assert(container.Config.Env.includes('IMMICH_EXPERIMENTAL_IOS_HLS=true'),'Actual iOS HLS flag required');
  const iosPath='/api/assets/'+video.id+'/video/playback';
  const ios=await request('ios-playback-main','GET',iosPath,200,undefined,a.accessToken);
  assert.equal(ios.headers.get('cache-control'),'private, no-store');
  assert.equal(ios.headers.get('content-type'),'application/vnd.apple.mpegurl; charset=utf-8');
  const iosMedia=mediaPath(ios.body,iosPath);assert(iosMedia.startsWith('/api/assets/'+video.id+'/video/stream/'));
  await request('ios-playback-media','GET',iosMedia,200,undefined,a.accessToken);
  const iosRoot=iosMedia.slice(0,iosMedia.lastIndexOf('/')+1);
  const iosInit=await binary('ios-playback-init',iosRoot+'init.mp4',200,a.accessToken);
  const iosSegment=await binary('ios-playback-segment',iosRoot+'seg_0.m4s',200,a.accessToken);
  decode('ios-playback',iosInit.bytes,iosSegment.bytes,[720,480],true);
 }
 const scoped=(await request('restricted-key','POST','/api/api-keys',201,{name:'HLS read-only',permissions:['asset.read']},a.accessToken)).body.secret;await request('missing-view-scope','GET',mainPath,403,undefined,undefined,{'x-api-key':scoped});const allMain=(await request('main-normal','GET',mainPath,200,undefined,a.accessToken)).body;assert(allMain.includes('RESOLUTION=720x480'));assert(allMain.includes('avc1.64001e,mp4a.40.2'));const path=mediaPath(allMain,mainPath);const sessionID=sessionFrom(path);const fake=randomUUID();await request('invalid-asset','GET','/api/assets/not-a-uuid/video/stream/main.m3u8',400,undefined,a.accessToken);await request('missing-session','GET',path.replace(sessionID,fake),404,undefined,a.accessToken);await request('wrong-user-media','GET',path,400,undefined,b.accessToken);await request('invalid-variant','GET',path.replace('/2/','/-1/'),400,undefined,a.accessToken);await request('invalid-position','GET',path,400,undefined,a.accessToken,{'x-immich-hls-pos':'-1'});
 const playlist=await request('media-normal','GET',path,200,undefined,a.accessToken,{'x-immich-hls-pos':'0'});assert.equal(playlist.headers.get('cache-control'),'no-cache');assert(playlist.body.includes('#EXT-X-ENDLIST'));const rootPath=path.slice(0,path.lastIndexOf('/')+1);await request('invalid-file','GET',rootPath+'other.mp4',400,undefined,a.accessToken);await request('invalid-init-header','GET',rootPath+'init.mp4',400,undefined,a.accessToken,{'x-immich-hls-msn':'-1'});const [init,initAgain]=await Promise.all([binary('init',''+rootPath+'init.mp4',200,a.accessToken),binary('init-concurrent',rootPath+'init.mp4',200,a.accessToken)]);assert(init.bytes.equals(initAgain.bytes));const first=await binary('segment-zero',rootPath+'seg_0.m4s',200,a.accessToken);decode('normal',init.bytes,first.bytes,[720,480],true);const range=await binary('range',rootPath+'seg_0.m4s',206,a.accessToken,{Range:'bytes=0-15'});assert(range.bytes.equals(first.bytes.subarray(0,16)));const head=await binary('head',rootPath+'seg_0.m4s',200,a.accessToken,{},'HEAD');assert.equal(head.bytes.length,0);assert.equal(Number(head.headers.get('content-length')),first.bytes.length);const cached=await binary('etag',rootPath+'seg_0.m4s',304,a.accessToken,{'If-None-Match':first.headers.get('etag'),'Cache-Control':'max-age=0'});assert.equal(cached.bytes.length,0);await request('wrong-user-file','GET',rootPath+'seg_0.m4s',400,undefined,b.accessToken);
 const playbackID=randomUUID(),forkPath='/api/fork/video-playback/'+video.id+'/'+playbackID+'/main.m3u8';const reused=await Promise.all([request('fork-one','GET',forkPath,200,undefined,a.accessToken),request('fork-concurrent','GET',forkPath,200,undefined,a.accessToken)]);assert.equal(reused[0].body,reused[1].body);assert.equal(reused[0].headers.get('cache-control'),'private, no-store');const derived=mediaPath(reused[0].body,forkPath);const hash=createHash('sha256').update(JSON.stringify(['fork-playback-v1',a.id,video.id,playbackID])).digest('hex');const expectedID=hash.slice(0,8)+'-'+hash.slice(8,12)+'-4'+hash.slice(13,16)+'-8'+hash.slice(17,20)+'-'+hash.slice(20,32);assert.equal(sessionFrom(derived),expectedID);assert.equal(sql(`SELECT count(*) FROM video_stream_session WHERE id=${uuid(expectedID)};`),'1');
 const link=(await request('share-link','POST','/api/shared-links',201,{type:'INDIVIDUAL',assetIds:[video.id],showMetadata:false,allowDownload:false},a.accessToken)).body;const shareHeader={'x-immich-share-key':link.key};await request('fork-share-denied','GET',forkPath,403,undefined,undefined,shareHeader);const shared=(await request('main-share','GET',mainPath,200,undefined,undefined,shareHeader)).body;const sharedPath=mediaPath(shared,mainPath);await request('media-share','GET',sharedPath,200,undefined,undefined,shareHeader);const sharedRoot=sharedPath.slice(0,sharedPath.lastIndexOf('/')+1);const sharedInit=await binary('init-share',sharedRoot+'init.mp4',200,undefined,shareHeader);const sharedSegment=await binary('segment-share',sharedRoot+'seg_0.m4s',200,undefined,shareHeader);decode('share-without-download',sharedInit.bytes,sharedSegment.bytes,[720,480],true);await request('share-revoke','DELETE','/api/shared-links/'+link.id,204,undefined,a.accessToken);await request('revoked-share','GET',sharedPath,401,undefined,undefined,shareHeader);
 const previewMain=(await request('main-preview','GET',mainPath+'?preview=true',200,undefined,a.accessToken)).body;assert(!previewMain.includes('mp4a.40.2'));const previewPath=mediaPath(previewMain,mainPath);assert(previewPath.includes('/17/'));const previewRoot=previewPath.slice(0,previewPath.lastIndexOf('/')+1);await request('media-preview','GET',previewPath,200,undefined,a.accessToken);const previewInit=await binary('preview-init',previewRoot+'init.mp4',200,a.accessToken);const previewSegment=await binary('preview-segment',previewRoot+'seg_0.m4s',200,a.accessToken);decode('preview',previewInit.bytes,previewSegment.bytes,[360,240],false);
 const changed=structuredClone(enabled);changed.ffmpeg.realtime.videoCodecs=[];await request('no-codecs-config','PUT','/api/admin/config',200,changed,adminToken);await request('no-supported-variants','GET',mainPath,404,undefined,a.accessToken);await request('restore-enabled','PUT','/api/admin/config',200,enabled,adminToken);
 await request('fork-end','DELETE','/api/fork/video-playback/'+video.id+'/'+playbackID,204,undefined,a.accessToken);await request('normal-end','DELETE','/api/assets/'+video.id+'/video/stream/'+sessionID,204,undefined,a.accessToken);const end=Date.now()+30000;while(Number(sql(`SELECT count(*) FROM video_stream_session WHERE id IN (${uuid(expectedID)},${uuid(sessionID)});`))!==0){assert(Date.now()<end);await new Promise(resolve=>setTimeout(resolve,100));}await request('after-end-media','GET',path,404,undefined,a.accessToken);await request('after-end-file','GET',rootPath+'seg_0.m4s',404,undefined,a.accessToken);
 const originalResponse=await binary('original-unchanged','/api/assets/'+video.id+'/original',200,a.accessToken);assert(originalResponse.bytes.equals(bytes));protocolEvidence.push({kind:'HTTP HLS -> real worker session/FFmpeg -> actual MPEG4 init/fragments -> independent decode and final session cleanup',realHTTPMedia:1,decoded:decoded.map(x=>x.label),concurrentInitSameBytes:true,reusableLeaseDerivedAndDeduplicated:true,shareWithoutDownloadViewAllowed:true,rangeHeadETag:true,fixtures:'Only HTTP business setup; SQL read-only metadata/session/1970/cleanup checks, no fake media/leases/completed states',pending:'Other codec/rotation/odd-size combinations, cancellation/timeouts, custom temp root, transport/worker restart, expired reuse and exhaustive switching remain unverified'});
}catch(error){failure={message:error.message};}
finally{
 try{await closeAllSessions();}catch(error){failure??={message:error.message};}
 try{await restoreConfig();}catch(error){failure??={message:error.message};}
 try{

  if(users.length){
   const ids=users.map(u=>uuid(u.id)).join(',');
   // 只操作本客户端通过 HTTP 新建的账号与媒体，通过公开删除请求交由原 worker 清理。
   // 账号与全部媒体均为本轮 HTTP 创建，原 worker 负责实际文件和资产清理。
   for(const user of users){const result=(await request('cleanup-user-worker','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken)).body;assert.equal(result.status,'removing');}
   const deadline=Date.now()+30000;let remaining;
   while(true){remaining=Number(sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id IN (${ids}); COMMIT;`));if(remaining===0)break;assert(Date.now()<deadline,'Original worker did not finish user deletion');await new Promise(resolve=>setTimeout(resolve,250));}
   cleanup={method:'HTTP deletion -> BullMQ -> original TypeScript worker; read-only database terminal check',remainingUsers:remaining};
   assert.equal(cleanup.remainingUsers,0);assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');for(const user of users){const result=execFileSync('docker',['exec',`${identity.project}-worker-1`,'sh','-c','test ! -d "$1" || find "$1" -type f','fixture-check','/data/upload/'+user.id],{encoding:'utf8'}).trim();assert.equal(result,'');}cleanup.remainingAssets=0;cleanup.remainingOriginalFiles=[];
  }
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'partial_hls_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'HLS subset; alternate codecs/rotation, remote worker faults, TTL maintenance, custom temp roots and exhaustive concurrent switching remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
