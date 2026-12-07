/** 通过独立 HTTP 客户端验证资产文件列表/下载/删除及原 worker 物理清理；只接受归属明确的隔离栈。 */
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
const runID=`assetfiles1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

const fileEvidence=[];let sidecarBytes;
/** fileRows 在只读事务中获取本次 assetId 的真实文件记录，不创建媒体或伪造任务终态。 */
function fileRows(assetId){return JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('id',id,'createdAt',"createdAt",'updatedAt',"updatedAt",'type',type,'path',path,'isEdited',"isEdited",'isProgressive',"isProgressive",'isTransparent',"isTransparent")),'[]'::json) FROM asset_file WHERE "assetId"=${uuid(assetId)}; COMMIT;`));}
/** exactRows 逐字段对照实际 JSON 与数据库，时间按 Date.toJSON 转为相同毫秒精度，不抹去 DTO 字段。 */
function exactRows(actual,expected){assert.equal(actual.length,expected.length);for(let i=0;i<actual.length;i++){const row=expected[i];assert.deepEqual(actual[i],{...row,createdAt:new Date(row.createdAt).toISOString(),updatedAt:new Date(row.updatedAt).toISOString()});}}
/** waitFiles 等待原 worker 生成真实 thumbnail/preview 和 sidecar；随后记录元数据用于跨栈映射。 */
async function waitFiles(assetId){const deadline=Date.now()+60000;while(true){const rows=fileRows(assetId);if(['thumbnail','preview','sidecar'].every(type=>rows.some(x=>x.type===type))){fileEvidence.push(...rows);return rows;}assert(Date.now()<deadline,'Original worker did not produce asset files');await new Promise(resolve=>setTimeout(resolve,250));}}
/** bytesRequest 从外部以 method/path 请求实际文件；记录状态、头和摘要，禁止把令牌写入证据。 */
async function bytesRequest(label,method,path,status,token,headers={}){const response=await fetch(base+path,{method,headers:{...(token?{Authorization:'Bearer '+token}:{}),...headers},redirect:'manual',signal:AbortSignal.timeout(15000)});const bytes=Buffer.from(await response.arrayBuffer());let body=null;if(bytes.length&&response.headers.get('content-type')?.includes('json'))body=JSON.parse(bytes.toString());const selected=Object.fromEntries(['content-type','content-disposition','cache-control','accept-ranges','content-range','content-length','etag','last-modified'].map(key=>[key,response.headers.get(key)]));records.push({label,method,path,status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',response:body,bytes:bytes.length,sha256:createHash('sha256').update(bytes).digest('hex'),headers:selected});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,status,label);return {bytes,body,headers:selected};}
/** readFixtureFile 仅从已核验 worker 读取本次登记 path 的合成文件，返回实际字节作独立下载对照。 */
function readFixtureFile(path){assert(fileEvidence.some(row=>row.path===path));assert(path.startsWith('/data/'));return execFileSync('docker',['exec',identity.project+'-worker-1','cat',path]);}
/** existsFixtureFile 只检查本次登记 path 是否尚在，退出状态 1 表示原 worker 已删除。 */
function existsFixtureFile(path){assert(fileEvidence.some(row=>row.path===path));try{execFileSync('docker',['exec',identity.project+'-worker-1','test','-e',path],{stdio:'pipe'});return true;}catch(error){assert.equal(error.status,1);return false;}}
try{
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 const tokens=[];for(const label of ['owner','viewer']){const credentials={email:runID+'-'+label+'@example.invalid',password:'SyntheticFiles1970!',name:'Asset files 1970 '+label};const user=(await request('create-'+label,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);tokens.push((await request('login-'+label,'POST','/api/auth/login',201,credentials)).body.accessToken);}
 const [owner,viewer]=tokens;
 const image=execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e','const sharp=require("sharp");sharp({create:{width:96,height:64,channels:4,background:{r:85,g:170,b:255,alpha:0.8}}}).png().toBuffer().then(bytes=>process.stdout.write(bytes));']);sidecarBytes=Buffer.from('<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta>');
 const form=new FormData();form.set('fileCreatedAt','1970-01-02T12:00:00.000Z');form.set('fileModifiedAt','1970-01-02T12:00:00.000Z');form.set('assetData',new Blob([image]),'files-1970.png');form.set('sidecarData',new Blob([sidecarBytes]),'files-1970.png.xmp');
 const uploaded=await fetch(base+'/api/assets',{method:'POST',headers:{Authorization:'Bearer '+owner},body:form,signal:AbortSignal.timeout(20000)});const asset=await uploaded.json();records.push({label:'upload-with-sidecar',method:'POST',path:'/api/assets',status:uploaded.status,expectedStatus:201,result:uploaded.status===201?'passed':'failed',response:redact(asset)});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));if(uploaded.status===201)assets.push(asset.id);assert.equal(uploaded.status,201);await metadata(asset.id,users[0].id);const originalRows=await waitFiles(asset.id);const thumbnail=originalRows.find(x=>x.type==='thumbnail'),preview=originalRows.find(x=>x.type==='preview'),sidecar=originalRows.find(x=>x.type==='sidecar');
 await bytesRequest('original-before','GET','/api/assets/'+asset.id+'/original?edited=false',200,owner).then(result=>assert.deepEqual(result.bytes,image));
 const list=(await request('list-all','GET','/api/asset-files?assetId='+asset.id,200,undefined,owner)).body;exactRows(list,originalRows);
 for(const type of ['fullsize','preview','thumbnail','sidecar','encoded_video']){const rows=(await request('type-'+type,'GET',`/api/asset-files?assetId=${asset.id}&type=${type}`,200,undefined,owner)).body;exactRows(rows,originalRows.filter(x=>x.type===type));}
 for(const flag of ['isEdited','isProgressive','isTransparent'])for(const value of [true,false]){const rows=(await request(flag+'-'+value,'GET',`/api/asset-files?assetId=${asset.id}&${flag}=${value}`,200,undefined,owner)).body;exactRows(rows,originalRows.filter(x=>x[flag]===value));}
 exactRows((await request('combined-filter','GET',`/api/asset-files?assetId=${asset.id}&type=sidecar&isEdited=false&isTransparent=false`,200,undefined,owner)).body,[sidecar]);
 for(const row of originalRows)exactRows([(await request('get-'+row.type,'GET','/api/asset-files/'+row.id,200,undefined,owner)).body],[row]);
 const downloaded=await bytesRequest('download-thumbnail','GET','/api/asset-files/'+thumbnail.id+'/download',200,owner);assert.deepEqual(downloaded.bytes,readFixtureFile(thumbnail.path));assert.equal(downloaded.headers['cache-control'],'private, max-age=86400, no-transform, stale-while-revalidate=2592000, stale-if-error=2592000');assert.equal(downloaded.headers['content-disposition'],"inline; filename*=UTF-8''"+encodeURIComponent(thumbnail.path.split('/').at(-1)));
 const partial=await bytesRequest('download-range','GET','/api/asset-files/'+thumbnail.id+'/download',206,owner,{Range:'bytes=2-11'});assert.deepEqual(partial.bytes,downloaded.bytes.subarray(2,12));assert.equal(partial.headers['content-range'],`bytes 2-11/${downloaded.bytes.length}`);
 await bytesRequest('download-head','HEAD','/api/asset-files/'+thumbnail.id+'/download',200,owner).then(result=>{assert.equal(result.bytes.length,0);assert.equal(Number(result.headers['content-length']),downloaded.bytes.length);});
 await bytesRequest('download-etag','GET','/api/asset-files/'+thumbnail.id+'/download',304,owner,{'If-None-Match':downloaded.headers.etag,'Cache-Control':'max-age=0'});
 const sidecarDownload=await bytesRequest('download-sidecar','GET','/api/asset-files/'+sidecar.id+'/download',200,owner);assert.deepEqual(sidecarDownload.bytes,sidecarBytes);
 await request('delete-sidecar-denied','DELETE','/api/asset-files/'+sidecar.id,400,undefined,owner);assert(existsFixtureFile(sidecar.path));assert.equal(fileRows(asset.id).filter(x=>x.type==='sidecar').length,1);
 const album=(await request('create-shared-album','POST','/api/albums',201,{albumName:runID,assetIds:[asset.id],albumUsers:[{userId:users[1].id,role:'viewer'}]},owner)).body;
 exactRows((await request('shared-viewer-list','GET','/api/asset-files?assetId='+asset.id,200,undefined,viewer)).body,originalRows);
 for(const [label,token]of [['viewer',viewer],['admin',adminToken]]){await request(label+'-get-denied','GET','/api/asset-files/'+thumbnail.id,400,undefined,token);await request(label+'-delete-denied','DELETE','/api/asset-files/'+thumbnail.id,400,undefined,token);await bytesRequest(label+'-download-denied','GET','/api/asset-files/'+thumbnail.id+'/download',404,token);}
 await request('remove-shared-album','DELETE','/api/albums/'+album.id,204,undefined,owner);await request('viewer-no-share-list-denied','GET','/api/asset-files?assetId='+asset.id,400,undefined,viewer);
 const permissions={read:['assetFile.read'],download:['assetFile.download'],delete:['assetFile.delete']},keyValues={};for(const [label,scope]of Object.entries(permissions))keyValues[label]=(await request('create-'+label+'-key','POST','/api/api-keys',201,{name:runID+' '+label,permissions:scope},owner)).body;
 exactRows((await request('read-key-list-without-asset-read-scope','GET','/api/asset-files?assetId='+asset.id,200,undefined,undefined,{'x-api-key':keyValues.read.secret})).body,originalRows);await request('read-key-get','GET','/api/asset-files/'+thumbnail.id,200,undefined,undefined,{'x-api-key':keyValues.read.secret});await request('download-key-get-denied','GET','/api/asset-files/'+thumbnail.id,403,undefined,undefined,{'x-api-key':keyValues.download.secret});await bytesRequest('download-key-file','GET','/api/asset-files/'+thumbnail.id+'/download',200,undefined,{'x-api-key':keyValues.download.secret});await bytesRequest('read-key-download-denied','GET','/api/asset-files/'+thumbnail.id+'/download',403,undefined,{'x-api-key':keyValues.read.secret});await request('read-key-delete-denied','DELETE','/api/asset-files/'+preview.id,403,undefined,undefined,{'x-api-key':keyValues.read.secret});
 for(const path of ['/api/asset-files?assetId='+asset.id,'/api/asset-files/'+thumbnail.id,'/api/asset-files/'+thumbnail.id+'/download'])await request('anonymous-'+path,'GET',path,401);
 for(const path of ['/api/asset-files','/api/asset-files?assetId=bad','/api/asset-files?assetId='+asset.id+'&type=bad','/api/asset-files?assetId='+asset.id+'&isEdited=TRUE','/api/asset-files?assetId='+asset.id+'&isTransparent=1','/api/asset-files?assetId='+asset.id+'&isProgressive=','/api/asset-files?assetId='+asset.id+'&isEdited=true&isEdited=false'])await request('invalid-'+path,'GET',path,400,undefined,owner);
 await request('invalid-file-id','GET','/api/asset-files/bad',400,undefined,owner);await request('invalid-file-download-id','GET','/api/asset-files/bad/download',400,undefined,owner);await request('missing-file-id','GET','/api/asset-files/'+randomUUID(),400,undefined,owner);await request('missing-file-delete','DELETE','/api/asset-files/'+randomUUID(),400,undefined,owner);await bytesRequest('missing-file-download','GET','/api/asset-files/'+randomUUID()+'/download',404,owner);
 await request('pin-create','POST','/api/auth/pin-code',204,{pinCode:'246810'},owner);await request('pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'246810'},owner);await request('asset-lock','PUT','/api/assets/'+asset.id,200,{visibility:'locked'},owner);await request('pin-lock','POST','/api/auth/session/lock',204,undefined,owner);
 await request('locked-list-denied','GET','/api/asset-files?assetId='+asset.id,400,undefined,owner);await request('locked-get-denied','GET','/api/asset-files/'+thumbnail.id,400,undefined,owner);await bytesRequest('locked-download-denied','GET','/api/asset-files/'+thumbnail.id+'/download',404,owner);await request('locked-read-key-denied','GET','/api/asset-files/'+thumbnail.id,400,undefined,undefined,{'x-api-key':keyValues.read.secret});
 await request('pin-reunlock','POST','/api/auth/session/unlock',204,{pinCode:'246810'},owner);await request('locked-elevated-get','GET','/api/asset-files/'+thumbnail.id,200,undefined,owner);await bytesRequest('locked-elevated-download','GET','/api/asset-files/'+thumbnail.id+'/download',200,owner);await request('asset-unlock','PUT','/api/assets/'+asset.id,200,{visibility:'timeline'},owner);

 await request('apply-rotate-edit','PUT','/api/assets/'+asset.id+'/edits',200,{edits:[{action:'rotate',parameters:{angle:90}}]},owner);
 const editDeadline=Date.now()+60000;let editedRows;
 while(true){editedRows=fileRows(asset.id).filter(row=>row.isEdited);if(['fullsize','preview','thumbnail'].every(type=>editedRows.some(row=>row.type===type)))break;assert(Date.now()<editDeadline,'Original worker did not generate edited files');await new Promise(resolve=>setTimeout(resolve,250));}
 fileEvidence.push(...editedRows);const editedThumb=editedRows.find(row=>row.type==='thumbnail');
 exactRows((await request('edited-nonempty-filter','GET','/api/asset-files?assetId='+asset.id+'&isEdited=true',200,undefined,owner)).body,editedRows);
 exactRows((await request('unedited-remains-filter','GET','/api/asset-files?assetId='+asset.id+'&isEdited=false',200,undefined,owner)).body,fileRows(asset.id).filter(row=>!row.isEdited));
 exactRows([(await request('edited-thumbnail-get','GET','/api/asset-files/'+editedThumb.id,200,undefined,owner)).body],[editedThumb]);
 const editedBytes=await bytesRequest('edited-thumbnail-download','GET','/api/asset-files/'+editedThumb.id+'/download',200,owner);assert.deepEqual(editedBytes.bytes,readFixtureFile(editedThumb.path));
 await request('edited-thumbnail-delete','DELETE','/api/asset-files/'+editedThumb.id,204,undefined,owner);const editedDeleteDeadline=Date.now()+30000;while(existsFixtureFile(editedThumb.path)){assert(Date.now()<editedDeleteDeadline,'Original worker did not delete edited thumbnail');await new Promise(resolve=>setTimeout(resolve,250));}
 assert(!fileRows(asset.id).some(row=>row.id===editedThumb.id));assert(existsFixtureFile(thumbnail.path));assert.equal(fileRows(asset.id).filter(row=>row.type==='thumbnail'&&!row.isEdited).length,1);
 await request('delete-preview-by-key','DELETE','/api/asset-files/'+preview.id,204,undefined,undefined,{'x-api-key':keyValues.delete.secret});assert.equal(fileRows(asset.id).filter(x=>x.id===preview.id).length,0);const deletionDeadline=Date.now()+30000;while(existsFixtureFile(preview.path)){assert(Date.now()<deletionDeadline,'Original FileDelete worker did not remove preview');await new Promise(resolve=>setTimeout(resolve,250));}
 await request('deleted-preview-get','GET','/api/asset-files/'+preview.id,400,undefined,owner);await bytesRequest('deleted-preview-download','GET','/api/asset-files/'+preview.id+'/download',404,owner);await request('deleted-preview-repeat-delete','DELETE','/api/asset-files/'+preview.id,400,undefined,owner);assert(existsFixtureFile(thumbnail.path));assert(existsFixtureFile(sidecar.path));
 await bytesRequest('original-after','GET','/api/assets/'+asset.id+'/original?edited=false',200,owner).then(result=>assert.deepEqual(result.bytes,image));exactRows((await request('list-after-delete','GET','/api/asset-files?assetId='+asset.id,200,undefined,owner)).body,fileRows(asset.id));
 protocolEvidence.push({actualHTTPUpload:true,originalWorkerGeneratedThumbnailAndPreview:true,originalWorkerGeneratedThreeEditedFiles:true,editedDeletionPreservedUneditedThumbnail:true,actualSidecarUploadAndImmutableDeleteDenial:true,sharedAlbumListDoesNotGrantFileOwnership:true,lockedAssetRequiresElevatedSession:true,nativeFileDeleteConsumedByOriginalWorker:true,remainingOriginalBytesExact:true});
}catch(error){failure={message:error.message};}
finally{
 try{for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);const deadline=Date.now()+30000;while(sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id=${uuid(user.id)}; COMMIT;`)!=='0'){assert(Date.now()<deadline,'Original worker user cleanup timed out');await new Promise(resolve=>setTimeout(resolve,250));}}
 if(users.length){const ids=users.map(x=>uuid(x.id)).join(',');assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM api_key WHERE "userId" IN (${ids});`),'0');}for(const row of fileEvidence)assert(!existsFixtureFile(row.path));cleanup={remainingUsers:0,remainingAssets:0,remainingKeys:0,remainingCapturedFiles:0};
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'asset_files_http_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,fileEvidence,scope:'Real synthetic upload and original worker derivative/sidecar files, ownership/album/PIN/API Key boundaries, real download/Range/HEAD/cache and FileDelete; full fault/concurrency/edited/video corpus remains open',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
