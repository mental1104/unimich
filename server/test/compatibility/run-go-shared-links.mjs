/** 通过独立 HTTP 客户端验证共享链接范围、匿名隐私及撤销；只接受归属明确的隔离栈。 */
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
const runID=`shares1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

/** editState 独立读取 id 的本轮元数据/任务状态，不代替资产更新 HTTP；所有 ID 来自本轮上传。 */
function editState(id){return JSON.parse(sql(`SELECT row_to_json(x) FROM (SELECT a.id,a.visibility,a."isFavorite",a."duplicateId",a."originalPath",a."fileCreatedAt",a."localDateTime",e.description,e.rating,e.latitude,e.longitude,e."dateTimeOriginal",e."timeZone",e."lockedProperties",t.status,t."completedAt",(SELECT f.path FROM asset_file f WHERE f."assetId"=a.id AND f.type='sidecar' AND NOT f."isEdited") AS sidecar FROM asset a LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' WHERE a.id=${uuid(id)}) x;`));}
/** afterSidecar 等待 id 在原 worker 完成新一轮提取且有实际旁车，before 为写入前记录，predicate 检查期望业务值。 */
async function afterSidecar(id,before,predicate){const deadline=Date.now()+60000;while(true){const row=editState(id);writeFileSync(resolve(output,'terminal-'+id+'.json'),JSON.stringify(row,null,2));assert(row.status!=='failed','Original metadata worker failed');if(row.sidecar&&row.status==='completed'&&row.completedAt!==before.completedAt&&predicate(row)){assert(row.sidecar.startsWith('/data/upload/'));return row;}assert(Date.now()<deadline,'Sidecar/metadata terminal assertion did not become true');await new Promise(resolve=>setTimeout(resolve,250));}}
/** sidecarTags 只读取本轮 id 已登记且归属 owner 的旁车，由独立 ExifTool 解码，返回所需字段。 */
function sidecarTags(id,owner){const row=editState(id);assert(row.sidecar.startsWith('/data/upload/'+owner+'/'));return JSON.parse(execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e','const {exiftool}=require("exiftool-vendored");exiftool.read(process.argv[1]).then(t=>process.stdout.write(JSON.stringify({Description:t.Description,Rating:t.Rating,DateTimeOriginal:t.DateTimeOriginal?.toString(),GPSLatitude:t.GPSLatitude,GPSLongitude:t.GPSLongitude}))).finally(()=>exiftool.end());',row.sidecar],{encoding:'utf8'}));}
/** originalUnchanged 按 actor 权限下载本轮 media 原片，逐字节验证编辑没有重写它。 */
async function originalUnchanged(media,actor){const path='/api/assets/'+media.id+'/original';const response=await fetch(base+path,{headers:{Authorization:`Bearer ${actor.accessToken}`},signal:AbortSignal.timeout(10000)});const bytes=Buffer.from(await response.arrayBuffer());const actual=createHash('sha1').update(bytes).digest('hex'),expected=createHash('sha1').update(media.bytes).digest('hex');records.push({label:'update-original-unchanged-'+(media.name??'motion'),method:'GET',path,status:response.status,expectedStatus:200,result:response.status===200&&bytes.equals(media.bytes)?'passed':'failed',bytes:bytes.length,sha1:actual,expectedSHA1:expected});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,200);assert(bytes.equals(media.bytes),'Editing changed original media bytes');}

/** sharedFile 实际请求本轮分享原片或缩略图；token 只在内存用于 query/header，证据路径不保留密钥。 */
async function sharedFile(label,id,key,status,expected,kind='original',headers={}){const path='/api/assets/'+id+'/'+kind;const response=await fetch(base+path+'?key='+encodeURIComponent(key),{headers,signal:AbortSignal.timeout(10000)});const bytes=Buffer.from(await response.arrayBuffer());records.push({label,method:'GET',path:path+'?key=<redacted>',status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',bytes:bytes.length,sha1:createHash('sha1').update(bytes).digest('hex')});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,status,label);if(expected)assert(bytes.equals(expected));return response.headers;}
try{
 const adminCredentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actors.push({...((await request('login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id});}const[a,b]=actors;
 const media=[];let index=0;for(const[name,actor]of[['first',a],['second',a],['outside',a],['other',b]]){const date=`1970-01-0${++index+1}T12:00:00Z`;const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="${date}"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="#2171b5"/><desc>${runID}-${name}</desc></svg>`);const created=await upload('share-upload-'+name,actor.accessToken,bytes,name+'.svg',201,{fileCreatedAt:date,fileModifiedAt:date});assets.push(created.id);await metadata(created.id,actor.id);media.push({id:created.id,bytes,name});}const[first,second,outside,other]=media;
 assert.equal(sql(`SELECT count(*) FROM asset WHERE id IN (${media.map(x=>uuid(x.id)).join(',')}) AND "fileCreatedAt">='1970-01-01T00:00:00Z' AND "fileCreatedAt"<'1971-01-01T00:00:00Z';`),'4');
 assert.deepEqual((await request('share-initial-list','GET','/api/shared-links',200,undefined,a.accessToken)).body,[]);
 for(const body of [{},{type:'BAD'},{type:'INDIVIDUAL',assetIds:[]},{type:'ALBUM'},{type:'INDIVIDUAL',assetIds:[first.id],albumId:randomUUID()},{type:'INDIVIDUAL',assetIds:[first.id],allowUpload:null},{type:'INDIVIDUAL',assetIds:[first.id],expiresAt:'bad'}])await request('share-invalid-'+records.length,'POST','/api/shared-links',400,body,a.accessToken);
 await request('share-cross-create','POST','/api/shared-links',400,{type:'INDIVIDUAL',assetIds:[first.id,other.id]},a.accessToken);
 const link=(await request('share-create','POST','/api/shared-links',201,{type:'INDIVIDUAL',assetIds:[first.id,second.id],description:'',slug:runID},a.accessToken)).body;assert.equal(Buffer.from(link.key,'base64url').length,50);assert.equal(link.userId,a.id);assert.equal(link.allowUpload,true);assert.equal(link.allowDownload,true);assert.equal(link.showMetadata,true);assert.equal(link.description,null);assert.equal(link.password,null);assert.equal(link.expiresAt,null);assert(!('album'in link));assert.equal(link.assets.length,2);for(const image of link.assets){assert(!('exifInfo'in image));assert(!('owner'in image));assert(!('tags'in image));assert(!('stack'in image));assert.deepEqual(image.people,[]);}
 const path='/api/shared-links/'+link.id;const query='?key='+encodeURIComponent(link.key);const full=(await request('share-owner-get','GET',path,200,undefined,a.accessToken)).body;assert(full.assets.every(x=>x.exifInfo));const listed=(await request('share-list-cover','GET','/api/shared-links',200,undefined,a.accessToken)).body;assert.equal(listed[0].assets.length,1);assert.equal(listed[0].assets[0].id,first.id);assert(!('exifInfo'in listed[0].assets[0]));assert.equal((await request('share-filter-id','GET','/api/shared-links?id='+link.id,200,undefined,a.accessToken)).body.length,1);assert.equal((await request('share-filter-other-empty','GET','/api/shared-links?id='+link.id,200,undefined,b.accessToken)).body.length,0);
 await request('share-owner-other-denied','GET',path,400,undefined,b.accessToken);await request('share-admin-no-bypass','GET',path,400,undefined,adminToken);await request('share-owner-me-forbidden','GET','/api/shared-links/me',403,undefined,a.accessToken);
 const mine=(await request('share-anonymous-me','GET','/api/shared-links/me'+query,200)).body;assert.equal(mine.id,link.id);assert.deepEqual(mine.assets.map(x=>x.id),[first.id,second.id]);assert(mine.assets.every(x=>!('owner'in x)&&!('taskStatuses'in x)&&x.people.length===0));
 for(const key of [Buffer.from(link.key,'base64url').toString('hex'),Buffer.from(link.key,'base64url').toString('base64'),link.key+'$'])assert.equal((await request('share-key-format-'+records.length,'GET','/api/shared-links/me?key='+encodeURIComponent(key),200)).body.id,link.id);
 assert.equal((await request('share-key-header','GET','/api/shared-links/me',200,undefined,undefined,{'x-immich-share-key':link.key})).body.id,link.id);assert.equal((await request('share-slug-query','GET','/api/shared-links/me?slug='+runID,200)).body.id,link.id);assert.equal((await request('share-slug-header','GET','/api/shared-links/me',200,undefined,undefined,{'x-immich-share-slug':runID})).body.id,link.id);
 await request('share-invalid-key-no-owner-fallback','GET','/api/shared-links/me?key=bad',401,undefined,a.accessToken);await request('share-valid-key-private-route','GET','/api/users/me'+query,403,undefined,a.accessToken);await request('share-valid-key-management-forbidden','GET',path+query,403);await request('share-key-member-detail','GET','/api/assets/'+first.id+query,200,undefined,undefined,{});const asset=(await request('share-private-fields','GET','/api/assets/'+first.id+query,200)).body;assert(!('owner'in asset));assert(!('taskStatuses'in asset));assert.deepEqual(asset.people,[]);await request('share-key-owner-outside-denied','GET','/api/assets/'+outside.id+query,400);await sharedFile('share-download-member',first.id,link.key,200,first.bytes);await sharedFile('share-download-outside',outside.id,link.key,404);
 const added=(await request('share-add-mixed','PUT',path+'/assets',200,{assetIds:[first.id,outside.id,other.id]},a.accessToken)).body;assert.deepEqual(added,[{assetId:first.id,success:false,error:'duplicate'},{assetId:outside.id,success:true},{assetId:other.id,success:false,error:'no_permission'}]);await request('share-added-access','GET','/api/assets/'+outside.id+query,200);const removed=(await request('share-remove-duplicates','DELETE',path+'/assets',200,{assetIds:[outside.id,outside.id,other.id]},a.accessToken)).body;assert.deepEqual(removed,[{assetId:outside.id,success:true},{assetId:outside.id,success:true},{assetId:other.id,success:false,error:'not_found'}]);await request('share-revoked-member-denied','GET','/api/assets/'+outside.id+query,400);
 await request('share-no-password-login','POST','/api/shared-links/login'+query,400,{password:'x'});const password=randomBytes(12).toString('hex');const edited=(await request('share-password-patch','PATCH',path,200,{password,description:''},a.accessToken)).body;assert.equal(edited.password,password);assert.equal(edited.description,'');assert.equal(edited.slug,null);await request('share-old-slug-cleared','GET','/api/shared-links/me?slug='+runID,401);await request('share-password-required','GET','/api/shared-links/me'+query,401);await request('share-wrong-password','POST','/api/shared-links/login'+query,401,{password:'wrong'});await sharedFile('share-password-media-source-behavior',first.id,link.key,200,first.bytes);
 const login=await request('share-login','POST','/api/shared-links/login'+query,201,{password},undefined,{'x-forwarded-proto':'https'});const cookie=login.headers.get('set-cookie');assert(cookie.includes('HttpOnly'));assert(cookie.includes('SameSite=Lax'));assert(cookie.includes('Secure'));assert(cookie.includes('Max-Age=86400'));const sessionCookie=cookie.split(';')[0];assert.equal((await request('share-password-cookie','GET','/api/shared-links/me'+query,200,undefined,undefined,{Cookie:sessionCookie})).body.id,link.id);
 await request('share-password-rotate','PATCH',path,200,{password:password+'new'},a.accessToken);await request('share-old-cookie-invalid','GET','/api/shared-links/me'+query,401,undefined,undefined,{Cookie:sessionCookie});await request('share-password-clear','PATCH',path,200,{password:null},a.accessToken);await request('share-password-clear-mine','GET','/api/shared-links/me'+query,200);
 await request('share-expiry-minute-precision','PATCH',path,200,{expiresAt:'2100-01-01T00:00+05:30'},a.accessToken);await request('share-future-expiry-valid','GET','/api/shared-links/me'+query,200);
 await request('share-expire','PATCH',path,200,{expiresAt:'1970-01-01T00:00:00Z'},a.accessToken);await request('share-expired-key','GET','/api/shared-links/me'+query,401);await request('share-expired-owner-manage','GET',path,200,undefined,a.accessToken);await request('share-expiry-clear','PATCH',path,200,{expiresAt:null},a.accessToken);
 const hidden=(await request('share-hide-metadata-create','POST','/api/shared-links',201,{type:'INDIVIDUAL',assetIds:[first.id],showMetadata:false,allowDownload:true},a.accessToken)).body;assert.equal(hidden.allowDownload,false);const hq='?key='+encodeURIComponent(hidden.key);const safe=(await request('share-sanitized-detail','GET','/api/assets/'+first.id+hq,200)).body;assert.deepEqual(Object.keys(safe).sort(),['duration','hasMetadata','height','id','livePhotoVideoId','localDateTime','originalMimeType','thumbhash','type','width']);assert.equal(safe.hasMetadata,false);const safeMine=(await request('share-sanitized-mine','GET','/api/shared-links/me'+hq,200)).body;assert.deepEqual(Object.keys(safeMine.assets[0]).sort(),Object.keys(safe).sort());await sharedFile('share-download-disabled',first.id,hidden.key,404);await sharedFile('share-thumbnail-still-visible',first.id,hidden.key,200,undefined,'thumbnail');await request('share-edit-download-independent','PATCH','/api/shared-links/'+hidden.id,200,{allowDownload:true},a.accessToken);await sharedFile('share-download-explicitly-enabled',first.id,hidden.key,200,first.bytes);
 const album=(await request('share-album-create','POST','/api/albums',201,{albumName:runID,assetIds:[first.id,second.id],albumUsers:[{userId:b.id,role:'viewer'}]},a.accessToken)).body;await request('share-viewer-album-denied','POST','/api/shared-links',400,{type:'ALBUM',albumId:album.id},b.accessToken);const albumLink=(await request('share-album-link','POST','/api/shared-links',201,{type:'ALBUM',albumId:album.id},a.accessToken)).body;assert(!('album'in albumLink));const ownerAlbum=(await request('share-album-owner-get','GET','/api/shared-links/'+albumLink.id,200,undefined,a.accessToken)).body;assert.equal(ownerAlbum.album.assetCount,2);assert.equal(ownerAlbum.album.albumUsers.length,1);assert(ownerAlbum.album.hasSharedLink&&ownerAlbum.album.shared);const albumMine=(await request('share-album-anonymous-me','GET','/api/shared-links/me?key='+encodeURIComponent(albumLink.key),200)).body;assert.deepEqual(albumMine.album.albumUsers,[]);assert.equal(albumMine.album.assetCount,2);await request('share-album-member-access','GET','/api/assets/'+second.id+'?key='+encodeURIComponent(albumLink.key),200);await request('share-album-other-denied','GET','/api/assets/'+outside.id+'?key='+encodeURIComponent(albumLink.key),400);await request('share-album-assets-change-invalid','PUT','/api/shared-links/'+albumLink.id+'/assets',400,{assetIds:[outside.id]},a.accessToken);const albumList=(await request('share-album-list-filter','GET','/api/shared-links?albumId='+album.id,200,undefined,a.accessToken)).body;assert.equal(albumList.length,1);assert.equal(albumList[0].album.assetCount,0);
 await request('share-slug-set','PATCH',path,200,{slug:runID},a.accessToken);await request('share-slug-conflict','POST','/api/shared-links',400,{type:'INDIVIDUAL',assetIds:[other.id],slug:runID},b.accessToken);
 const key=(await request('share-api-key-create','POST','/api/api-keys',201,{name:runID,permissions:['sharedLink.create']},a.accessToken)).body;await request('share-create-scope-only','POST','/api/shared-links',201,{type:'INDIVIDUAL',assetIds:[first.id]},undefined,{'x-api-key':key.secret});assert.equal((await request('share-api-key-me-scope','GET','/api/shared-links/me',403,undefined,undefined,{'x-api-key':key.secret})).body.message,'Missing required permission: all');await request('share-api-key-read-denied','GET','/api/shared-links',403,undefined,undefined,{'x-api-key':key.secret});
 await request('share-delete','DELETE',path,204,undefined,a.accessToken);await request('share-deleted-key','GET','/api/shared-links/me'+query,401);await request('share-deleted-slug','GET','/api/shared-links/me?slug='+runID,401);await sharedFile('share-deleted-file-access',first.id,link.key,401);
 for(const image of media)await originalUnchanged(image,image.id===other.id?b:a);protocolEvidence.push({kind:'HTTP shared link CRUD, scoped media authentication, password cookies, expiry and revocation',realHTTPMedia:4,originalBytesPreserved:true,fixtures:'All resources HTTP-created; SQL read-only',pending:'Anonymous album/search/upload/download archive integrations, complete nested body comparisons, concurrency, motion links and fault injection remain unverified'});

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
 const summary={kind:'partial_shared_links_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Shared link management and media subset; remaining anonymous integrations and concurrency are not accepted',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
