/** 通过独立 HTTP 客户端验证资产修改、旁车写入及真实增量闭环；只接受归属明确的隔离栈。 */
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
const runID=`update1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 const bytes=Buffer.from(await response.arrayBuffer());const value=bytes.length?JSON.parse(bytes.toString()):null;
 records.push({label,method,path,status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',bytes:bytes.length,response:redact(value)});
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

/** editState 独立读取 id 的本轮元数据/任务状态，不代替资产更新 HTTP；所有 ID 来自本轮上传。 */
function editState(id){return JSON.parse(sql(`SELECT row_to_json(x) FROM (SELECT a.id,a.visibility,a."isFavorite",a."duplicateId",a."originalPath",a."fileCreatedAt",a."localDateTime",e.description,e.rating,e.latitude,e.longitude,e."dateTimeOriginal",e."timeZone",e."lockedProperties",t.status,t."completedAt",(SELECT f.path FROM asset_file f WHERE f."assetId"=a.id AND f.type='sidecar' AND NOT f."isEdited") AS sidecar FROM asset a LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' WHERE a.id=${uuid(id)}) x;`));}
/** afterSidecar 等待 id 在原 worker 完成新一轮提取且有实际旁车，before 为写入前记录，predicate 检查期望业务值。 */
async function afterSidecar(id,before,predicate){const deadline=Date.now()+60000;while(true){const row=editState(id);writeFileSync(resolve(output,'terminal-'+id+'.json'),JSON.stringify(row,null,2));assert(row.status!=='failed','Original metadata worker failed');if(row.sidecar&&row.status==='completed'&&row.completedAt!==before.completedAt&&predicate(row)){assert(row.sidecar.startsWith('/data/upload/'));return row;}assert(Date.now()<deadline,'Sidecar/metadata terminal assertion did not become true');await new Promise(resolve=>setTimeout(resolve,250));}}
/** sidecarTags 只读取本轮 id 已登记且归属 owner 的旁车，由独立 ExifTool 解码，返回所需字段。 */
function sidecarTags(id,owner){const row=editState(id);assert(row.sidecar.startsWith('/data/upload/'+owner+'/'));return JSON.parse(execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e','const {exiftool}=require("exiftool-vendored");exiftool.read(process.argv[1]).then(t=>process.stdout.write(JSON.stringify({Description:t.Description,Rating:t.Rating,DateTimeOriginal:t.DateTimeOriginal?.toString(),GPSLatitude:t.GPSLatitude,GPSLongitude:t.GPSLongitude}))).finally(()=>exiftool.end());',row.sidecar],{encoding:'utf8'}));}
/** originalUnchanged 按 actor 权限下载本轮 media 原片，逐字节验证编辑没有重写它。 */
async function originalUnchanged(media,actor){const path='/api/assets/'+media.id+'/original';const response=await fetch(base+path,{headers:{Authorization:`Bearer ${actor.accessToken}`},signal:AbortSignal.timeout(10000)});const bytes=Buffer.from(await response.arrayBuffer());const actual=createHash('sha1').update(bytes).digest('hex'),expected=createHash('sha1').update(media.bytes).digest('hex');records.push({label:'update-original-unchanged-'+(media.name??'motion'),method:'GET',path,status:response.status,expectedStatus:200,result:response.status===200&&bytes.equals(media.bytes)?'passed':'failed',bytes:bytes.length,sha1:actual,expectedSHA1:expected});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,200);assert(bytes.equals(media.bytes),'Editing changed original media bytes');}

/** stream 逐块读取 token 会话的 body 请求，严格解析 JSONL/头/终态；不把 Cookie、PIN 或 Token 写入证据。 */
async function stream(label,body,token){
 const response=await fetch(base+'/api/sync/stream',{method:'POST',headers:{Authorization:`Bearer ${token}`,'content-type':'application/json'},body:JSON.stringify(body),signal:AbortSignal.timeout(20000)});const frames=[];let buffered='';const decoder=new TextDecoder();let bytes=0;
 for await(const chunk of response.body){bytes+=chunk.length;buffered+=decoder.decode(chunk,{stream:true});let end;while((end=buffered.indexOf('\n'))>=0){const line=buffered.slice(0,end);buffered=buffered.slice(end+1);if(line)frames.push(JSON.parse(line));}}
 buffered+=decoder.decode();if(buffered)frames.push(JSON.parse(buffered));
 const record={label,method:'POST',path:'/api/sync/stream',status:response.status,expectedStatus:200,result:response.status===200?'passed':'failed',bytes,contentType:response.headers.get('content-type'),cacheControl:response.headers.get('cache-control'),frames:redact(frames)};records.push(record);writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,200,JSON.stringify(frames));assert.match(record.contentType,/^application\/jsonlines\+json/);assert.equal(record.cacheControl,'no-transform');assert(frames.length>0);assert(['SyncCompleteV1','SyncResetV1'].includes(frames.at(-1).type));for(const frame of frames){assert.equal(typeof frame.ack,'string');assert(frame.ack.startsWith(frame.type+'|'));assert.equal(typeof frame.data,'object');}return frames;
}
try{
 const adminCredentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actors.push({...((await request('login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id});}const [a,b]=actors;
 const media=[];for(const [name,actor,visibility]of [['first',a,'timeline'],['second',a,'timeline'],['locked',a,'locked'],['other',b,'timeline']]){const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="#2171b5"/><desc>${runID}-${name}</desc></svg>`);const created=await upload('update-upload-'+name,actor.accessToken,bytes,name+'.svg',201,{visibility});assets.push(created.id);await metadata(created.id,actor.id);media.push({id:created.id,bytes,name});}const [first,second,locked,other]=media;
 const normalReady=Date.now()+30000;while(Number(sql(`SELECT count(*) FROM asset_file WHERE "assetId" IN (${[first.id,second.id,other.id].map(uuid).join(',')}) AND type='thumbnail' AND NOT "isEdited";`))!==3){assert(Date.now()<normalReady,'Initial thumbnails not ready');await new Promise(resolve=>setTimeout(resolve,100));}
 const path='/api/assets/'+first.id;
 const favorite=(await request('update-favorite-put','PUT',path,200,{isFavorite:true},a.accessToken)).body;assert.equal(favorite.isFavorite,true);assert.equal(favorite.owner.id,a.id);assert(Array.isArray(favorite.taskStatuses));const unFavorite=(await request('update-favorite-patch','PATCH',path,200,{isFavorite:false},a.accessToken)).body;assert.equal(unFavorite.isFavorite,false);
 assert.equal((await request('update-unknown-case-ignored','PUT',path,200,{IsFavorite:true,city:'ignored'},a.accessToken)).body.isFavorite,false);
 await request('update-other-denied','PUT',path,400,{isFavorite:true},b.accessToken);await request('update-admin-no-bypass','PUT',path,400,{isFavorite:true},adminToken);await request('update-invalid-uuid','PUT','/api/assets/bad',400,{},a.accessToken);await request('update-missing-id','PUT','/api/assets/00000000-0000-4000-8000-000000000001',400,{},a.accessToken);
 const album=(await request('update-album','POST','/api/albums',201,{albumName:runID,assetIds:[first.id,second.id],albumUsers:[{userId:b.id,role:'editor'}]},a.accessToken)).body;await request('update-shared-editor-denied','PATCH',path,400,{description:'forbidden'},b.accessToken);
 for(const body of [{isFavorite:null},{visibility:'bad'},{description:null},{rating:0},{rating:6},{rating:1.5},{latitude:1},{latitude:91,longitude:0},{latitude:null,longitude:null},{dateTimeOriginal:null},{livePhotoVideoId:'bad'}])await request('update-invalid-'+records.length,'PUT',path,400,body,a.accessToken);
 await request('update-invalid-date-preserves-favorite','PUT',path,500,{isFavorite:true,dateTimeOriginal:'invalid-date'},a.accessToken);assert.equal(editState(first.id).isFavorite,false);
 let before=editState(first.id);const description='Go edit <1970> 成都 & café';await request('update-description','PATCH',path,200,{description},a.accessToken);let terminal=await afterSidecar(first.id,before,r=>r.description===description);assert.equal(sidecarTags(first.id,a.id).Description,description);await originalUnchanged(first,a);
 before=terminal;await request('update-rating-rejected','PUT',path,200,{rating:-1},a.accessToken);terminal=await afterSidecar(first.id,before,r=>r.rating===-1);assert.equal(sidecarTags(first.id,a.id).Rating,-1);
 before=terminal;await request('update-rating-clear','PUT',path,200,{rating:null},a.accessToken);terminal=await afterSidecar(first.id,before,r=>r.rating===null);assert.equal(sidecarTags(first.id,a.id).Rating,0);
 before=terminal;await request('update-date-fixed-zone','PUT',path,200,{dateTimeOriginal:'1970-02-03T12:34:56+08:00'},a.accessToken);terminal=await afterSidecar(first.id,before,r=>r.fileCreatedAt==='1970-02-03T04:34:56+00:00');assert.equal(terminal.timeZone,'UTC+8');assert.equal(terminal.localDateTime,'1970-02-03T12:34:56+00:00');assert(sidecarTags(first.id,a.id).DateTimeOriginal.includes('1970-02-03'));
 before=terminal;await request('update-coordinates','PUT',path,200,{latitude:0,longitude:1},a.accessToken);terminal=await afterSidecar(first.id,before,r=>r.latitude===0&&r.longitude===1);const coordinates=sidecarTags(first.id,a.id);assert.equal(coordinates.GPSLatitude,0);assert.equal(coordinates.GPSLongitude,1);
 before=terminal;await request('update-zero-coordinates-source-clears','PUT',path,200,{latitude:0,longitude:0},a.accessToken);terminal=await afterSidecar(first.id,before,r=>r.latitude===null&&r.longitude===null);assert.equal(Object.hasOwn(sidecarTags(first.id,a.id),'GPSLongitude'),false);
 const duplicate=randomUUID();await request('update-bulk-core','PUT','/api/assets',204,{ids:[first.id,second.id],isFavorite:true,duplicateId:duplicate},a.accessToken);assert.equal(editState(first.id).duplicateId,duplicate);assert.equal(editState(second.id).isFavorite,true);await request('update-bulk-clear-duplicate','PATCH','/api/assets',204,{ids:[first.id,second.id],duplicateId:null},a.accessToken);assert.equal(editState(first.id).duplicateId,null);
 await request('update-bulk-mixed-denied','PUT','/api/assets',400,{ids:[first.id,other.id],isFavorite:false},a.accessToken);assert.equal(editState(first.id).isFavorite,true);await request('update-bulk-invalid-duplicate','PUT','/api/assets',500,{ids:[first.id],duplicateId:'bad'},a.accessToken);await request('update-bulk-empty','PUT','/api/assets',204,{ids:[],description:'empty no-op',dateTimeOriginal:'bad'},a.accessToken);await request('update-bulk-relative-and-absolute','PUT','/api/assets',400,{ids:[first.id],dateTimeRelative:0,dateTimeOriginal:'1970-01-02T00:00Z'},a.accessToken);
 const beforeFirst=editState(first.id),beforeSecond=editState(second.id);await request('update-bulk-exif','PUT','/api/assets',204,{ids:[first.id,second.id],description:'bulk 1970',rating:4,dateTimeOriginal:'1970-03-04T10:20:00Z'},a.accessToken);await afterSidecar(first.id,beforeFirst,r=>r.rating===4&&r.description==='bulk 1970'&&r.fileCreatedAt==='1970-03-04T10:20:00+00:00');await afterSidecar(second.id,beforeSecond,r=>r.rating===4&&r.description==='bulk 1970'&&r.fileCreatedAt==='1970-03-04T10:20:00+00:00');
 before=editState(first.id);await request('update-bulk-relative-zone','PATCH','/api/assets',204,{ids:[first.id],dateTimeRelative:90,timeZone:'Asia/Shanghai'},a.accessToken);terminal=await afterSidecar(first.id,before,r=>r.fileCreatedAt==='1970-03-04T11:50:00+00:00');assert.equal(terminal.localDateTime,'1970-03-04T19:50:00+00:00');await originalUnchanged(first,a);await originalUnchanged(second,a);
 await request('update-locked-denied','PUT','/api/assets/'+locked.id,400,{isFavorite:true},a.accessToken);await request('update-pin','POST','/api/auth/pin-code',204,{pinCode:'123456'},a.accessToken);
 // 原单项锁定保留相簿关系；有相簿读取权限时仍可返回详情。移除该关系后才能单独验证最终 PIN 读取拒绝。
 await request('update-single-lock-album-read','PUT',path,200,{visibility:'locked'},a.accessToken);assert.equal(editState(first.id).visibility,'locked');assert.equal(sql(`SELECT count(*) FROM album_asset WHERE "albumId"=${uuid(album.id)} AND "assetId"=${uuid(first.id)};`),'1');await request('update-unlock','POST','/api/auth/session/unlock',204,{pinCode:'123456'},a.accessToken);await request('update-single-restore-timeline','PATCH',path,200,{visibility:'timeline'},a.accessToken);
 await request('update-remove-album-reference','DELETE','/api/albums/'+album.id+'/assets',200,{ids:[first.id]},a.accessToken);await request('update-session-lock-for-owner-only','POST','/api/auth/session/lock',204,undefined,a.accessToken);await request('update-single-lock-post-write-read-denied','PUT',path,400,{visibility:'locked'},a.accessToken);assert.equal(editState(first.id).visibility,'locked');await request('update-owner-only-unlock','POST','/api/auth/session/unlock',204,{pinCode:'123456'},a.accessToken);await request('update-owner-only-restore','PATCH',path,200,{visibility:'timeline'},a.accessToken);
 await request('update-bulk-lock','PUT','/api/assets',204,{ids:[first.id,second.id],visibility:'locked'},a.accessToken);assert.equal(sql(`SELECT count(*) FROM album_asset WHERE "assetId" IN (${uuid(first.id)},${uuid(second.id)});`),'0');await request('update-bulk-unlock-visibility','PATCH','/api/assets',204,{ids:[first.id,second.id,locked.id],visibility:'timeline'},a.accessToken);
 const updateKey=(await request('update-only-key','POST','/api/api-keys',201,{permissions:['asset.update']},a.accessToken)).body;assert.equal((await request('update-key-no-extra-read-scope','PUT',path,200,{isFavorite:false},undefined,{'x-api-key':updateKey.secret})).body.isFavorite,false);
 // 实际 MP4 完整上传/提取后再做关联；不把改写数据库 type 的虚假视频作为 Live Photo 证据。
 const video=execFileSync('docker',['exec',identity.project+'-worker-1','/usr/bin/ffmpeg','-v','error','-f','lavfi','-i','testsrc2=size=96x64:rate=12','-t','1','-threads','1','-c:v','libx264','-pix_fmt','yuv420p','-metadata','creation_time=1970-01-02T00:00:00Z','-movflags','frag_keyframe+empty_moov+default_base_moof','-f','mp4','pipe:1'],{maxBuffer:4*1024*1024});const motion=(await upload('update-upload-motion',a.accessToken,video,'motion.mp4',201));assets.push(motion.id);await metadata(motion.id,a.id);
 const linked=(await request('update-link-motion','PUT',path,200,{livePhotoVideoId:motion.id},a.accessToken)).body;assert.equal(linked.livePhotoVideoId,motion.id);assert.equal(editState(motion.id).visibility,'hidden');await request('update-link-image-denied','PUT',path,400,{livePhotoVideoId:second.id},a.accessToken);await request('update-link-foreign-denied','PUT',path,400,{livePhotoVideoId:other.id},a.accessToken);await request('update-unlink-motion','PATCH',path,200,{livePhotoVideoId:null},a.accessToken);assert.equal(editState(motion.id).visibility,'timeline');await originalUnchanged({id:motion.id,bytes:video},a);
 // 从真实 HTTP 更新到 JSONL 的闭环，不用 SQL 写业务字段来替代这次增量验证。
 const initial=await stream('update-sync-before',{types:['AssetsV2','AssetExifsV1']},a.accessToken);await request('update-sync-ack','POST','/api/sync/ack',204,{acks:initial.map(f=>f.ack)},a.accessToken);await request('update-sync-favorite','PUT',path,200,{isFavorite:true},a.accessToken);await new Promise(resolve=>setTimeout(resolve,5));const delta=await stream('update-sync-after',{types:['AssetsV2','AssetExifsV1']},a.accessToken);assert(delta.some(f=>f.type==='AssetV2'&&f.data.id===first.id&&f.data.isFavorite));
 await originalUnchanged(locked,a);await originalUnchanged(other,b);
 protocolEvidence.push({kind:'HTTP single/bulk updates -> native SidecarWrite -> original metadata extraction -> HTTP read and sync',realHTTPMedia:5,sidecarDecodedIndependently:true,originalBytesPreserved:true,fields:['favorite','visibility','description','rating -1/null','coordinates','absolute/fixed/relative/IANA dates','duplicateId','motion link/unlink'],fixtures:'All users, media and albums are HTTP-created; SQL only reads terminal state',pending:'WebSocket update/hide/show events, Android unlinks, rare date formats, missing EXIF, concurrency and failures remain unverified'});
}catch(error){failure={message:error.message};}
finally{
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
 const summary={kind:'partial_asset_update_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Asset update subset; notifications, rare dates and full failures/concurrency are not accepted',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
