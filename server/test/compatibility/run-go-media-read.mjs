/** 通过独立 HTTP 客户端验证 Go 媒体上传、判重及原 worker 处理闭环；只接受归属明确的隔离栈。 */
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
const runID=`mediaread1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 const response=await fetch(base+'/api/assets',{method:'POST',headers:{...(token?{Authorization:`Bearer ${token}`} : {}),...headers},body:form,signal:AbortSignal.timeout(20000)});const value=await response.json();
 records.push({label,method:'POST',path:'/api/assets',status:response.status,expectedStatus:expected,result:response.status===expected?'passed':'failed',response:redact(value)});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,expected,`${label}: unexpected status`);return value;
}
/** metadata 等待 id 在原 worker 实际完成，ownerID 限定本轮资产；返回独立只读查询的状态、尺寸与任务次数。 */
async function metadata(id,ownerID){const deadline=Date.now()+60000;while(true){const rows=JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('id',a.id,'width',a.width,'height',a.height,'state',t.status,'attempts',t.attempts,'thumbnail',f.path,'size',e."fileSizeInByte")),'[]'::json) FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='thumbnail' AND NOT f."isEdited" WHERE a.id=${uuid(id)} AND a."ownerId"=${uuid(ownerID)}; COMMIT;`));const row=rows[0];assert(row?.state!=='failed',JSON.stringify(row));if(row?.state==='completed'&&row?.thumbnail){return row};assert(Date.now()<deadline,'Original worker did not complete actual metadata and thumbnail');await new Promise(resolve=>setTimeout(resolve,300));}}

const fixtureGroups=[];const fixtureStacks=[];
/** binary 使用 token 对 path 发起 method 的文件请求，expected 是原服务状态；headers 只设置测试协议头。
 * 返回 bytes/headers，证据仅记录字节数、哈希及公开文件头，不保存原片正文。
 */
async function binary(label,method,path,expected,token,headers={}){const response=await fetch(base+path,{method,headers:{...(token?{Authorization:`Bearer ${token}`} : {}),...headers},redirect:'manual',signal:AbortSignal.timeout(15000)});const bytes=Buffer.from(await response.arrayBuffer());records.push({label,method,path,status:response.status,expectedStatus:expected,result:response.status===expected?'passed':'failed',bytes:bytes.length,sha256:createHash('sha256').update(bytes).digest('hex'),headers:Object.fromEntries(['content-type','content-disposition','content-range','content-length','accept-ranges','etag','cache-control','location','content-security-policy','x-content-type-options'].map(k=>[k,response.headers.get(k)]))});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,expected,label);return {bytes,headers:response.headers};}
try{
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const registration={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,registration,adminToken)).body;users.push({id:user.id,cluster:user.clusterGroupId});const login=(await request('login-'+suffix,'POST','/api/auth/login',201,registration)).body;actors.push({...login,id:user.id});}const [a,b]=actors;
 const xmp='<metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata>';
 const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64">${xmp}<rect width="96" height="64" fill="#2171b5"/><desc>${runID}</desc></svg>`);
 const created=await upload('read-upload',a.accessToken,bytes,'中文 fixture.svg',201,{isFavorite:'true'});assets.push(created.id);const terminal=await metadata(created.id,a.id);assert.equal(terminal.state,'completed');
 const path='/api/assets/'+created.id;
 const detail=(await request('read-detail','GET',path,200,undefined,a.accessToken)).body;
 assert.equal(detail.exifInfo.dateTimeOriginal,'1970-01-02T12:00:00+00:00');assert.equal(detail.exifInfo.modifyDate,'1970-01-02T12:00:00+00:00');
 assert.equal(detail.ownerId,a.id);assert.equal(detail.owner.id,a.id);assert.equal(detail.type,'IMAGE');assert.equal(detail.width,96);assert.equal(detail.height,64);assert.equal(detail.checksum,createHash('sha1').update(bytes).digest('base64'));assert.equal(detail.thumbhash.length>0,true);assert.equal(detail.exifInfo.fileSizeInByte,bytes.length);assert.equal(detail.fileCreatedAt,'1970-01-02T12:00:00.000Z');assert.equal(detail.originalMimeType,'image/svg+xml');assert.equal(detail.isFavorite,true);assert.equal(detail.hasMetadata,true);assert.deepEqual(detail.people,[]);assert.deepEqual(detail.tags,[]);assert.equal(detail.stack,null);assert(detail.taskStatuses.some(t=>t.taskName==='metadata-extraction'&&t.status==='completed'));assert(!('password'in detail.owner));
 // 只调整本轮上传资产的 EXIF 夹具，冻结 PostgreSQL JSON 的微秒精度和 null，随后恢复原测试值。
 sql(`UPDATE asset_exif SET "dateTimeOriginal"='1970-01-02T20:00:00.123456+08:00',"modifyDate"=NULL WHERE "assetId"=${uuid(created.id)};`);
 const precise=(await request('read-exif-json-precision','GET',path,200,undefined,a.accessToken)).body;assert.equal(precise.exifInfo.dateTimeOriginal,'1970-01-02T12:00:00.123456+00:00');assert.equal(precise.exifInfo.modifyDate,null);
 sql(`UPDATE asset_exif SET "dateTimeOriginal"='1970-01-02T12:00:00Z',"modifyDate"='1970-01-02T12:00:00Z' WHERE "assetId"=${uuid(created.id)};`);
 await request('read-other-detail-denied','GET',path,400,undefined,b.accessToken);
 await request('read-admin-no-bypass','GET',path,400,undefined,adminToken);
 await binary('read-other-original-denied','GET',path+'/original',404,b.accessToken);
 const original=await binary('read-original','GET',path+'/original',200,a.accessToken);assert.deepEqual(original.bytes,bytes);assert.equal(original.headers.get('accept-ranges'),'bytes');assert.equal(original.headers.get('content-type'),'image/svg+xml');assert.match(original.headers.get('content-security-policy'),/sandbox/);assert.equal(original.headers.get('x-content-type-options'),'nosniff');assert.equal(original.headers.get('content-disposition'),"inline; filename*=UTF-8''"+encodeURIComponent('中文 fixture.svg'));assert.match(original.headers.get('cache-control'),/^private, max-age=86400/);const etag=original.headers.get('etag');assert(etag);
 const head=await binary('read-head','HEAD',path+'/original',200,a.accessToken);assert.equal(head.bytes.length,0);assert.equal(Number(head.headers.get('content-length')),bytes.length);assert.equal(head.headers.get('etag'),etag);
 for(const [name,range,start,end] of [['prefix','bytes=0-15',0,15],['suffix','bytes=-16',bytes.length-16,bytes.length-1],['open','bytes=16-',16,bytes.length-1]]){const response=await binary('read-range-'+name,'GET',path+'/original',206,a.accessToken,{Range:range});assert.deepEqual(response.bytes,bytes.subarray(start,end+1));assert.equal(response.headers.get('content-range'),`bytes ${start}-${end}/${bytes.length}`);}
 const conditional=await binary('read-conditional','GET',path+'/original',304,a.accessToken,{'If-None-Match':etag,'Cache-Control':'max-age=0'});assert.equal(conditional.bytes.length,0);
 const impossible=await binary('read-range-impossible','GET',path+'/original',404,a.accessToken,{Range:`bytes=${bytes.length+1}-`});assert.equal(impossible.headers.get('content-range'),`bytes */${bytes.length}`);assert.deepEqual(JSON.parse(impossible.bytes),{message:'Not Found'});assert.equal(impossible.headers.get('etag'),etag);assert.equal(impossible.headers.get('accept-ranges'),'bytes');assert.equal(impossible.headers.get('cache-control'),original.headers.get('cache-control'));
 for(const [name,range,status,expected] of [['malformed','bytes=invalid',200,bytes],['multiple','bytes=0-3,8-11',200,bytes],['adjacent','bytes=0-3,4-7',206,bytes.subarray(0,8)],['overlong-suffix','bytes=-'+(bytes.length+10),404,null]]){const result=await binary('read-range-'+name,'GET',path+'/original',status,a.accessToken,{Range:range});if(expected)assert.deepEqual(result.bytes,expected);}
 const freshRange=await binary('read-if-range-current-etag','GET',path+'/original',206,a.accessToken,{Range:'bytes=0-15','If-Range':etag});assert.deepEqual(freshRange.bytes,bytes.subarray(0,16));
 const staleRange=await binary('read-if-range-stale-etag','GET',path+'/original',200,a.accessToken,{Range:'bytes=0-15','If-Range':'"stale"'});assert.deepEqual(staleRange.bytes,bytes);
 await request('read-invalid-id','GET','/api/assets/not-a-uuid',400,undefined,a.accessToken);
 const viewKey=(await request('read-view-scope-key','POST','/api/api-keys',201,{permissions:['asset.view']},a.accessToken)).body;
 await binary('read-view-key-thumbnail','GET',path+'/thumbnail',200,undefined,{'x-api-key':viewKey.secret});await binary('read-view-key-original-forbidden','GET',path+'/original',403,undefined,{'x-api-key':viewKey.secret});
 const thumbnail=await binary('read-thumbnail','GET',path+'/thumbnail',200,a.accessToken);assert.equal(thumbnail.headers.get('content-type'),'image/webp');
 const probe=JSON.parse(execFileSync('docker',['run','--rm','-i','--network','none','--cap-drop','ALL','--security-opt','no-new-privileges:true','--memory','512m','--entrypoint','/usr/bin/ffprobe',identity.worker||identity.api,'-v','error','-show_entries','stream=codec_name,width,height','-of','json','pipe:0'],{input:thumbnail.bytes,maxBuffer:1e6,timeout:30000}));assert.equal(probe.streams[0].codec_name,'webp');assert.equal(probe.streams[0].width,96);assert.equal(probe.streams[0].height,64);protocolEvidence.push({kind:'HTTP thumbnail decoded independently',streams:probe.streams,originalHashMatches:true});
 await binary('read-invalid-size','GET',path+'/thumbnail?size=invalid',400,a.accessToken);
 await binary('read-original-size-redirect','GET',path+'/thumbnail?size=original&edited=false',302,a.accessToken);
 const preview=await binary('read-fullsize-fallback','GET',path+'/thumbnail?size=fullsize',302,a.accessToken);assert.match(preview.headers.get('location'),/thumbnail\?size=preview$/);
 const album=(await request('read-share-album','POST','/api/albums',201,{albumName:runID,assetIds:[created.id],albumUsers:[{userId:b.id,role:'viewer'}]},a.accessToken)).body;
 const shared=(await request('read-shared-detail','GET',path,200,undefined,b.accessToken)).body;assert.equal(shared.isFavorite,false);assert(!('taskStatuses'in shared));assert.deepEqual(shared.people,[]);assert.equal(shared.owner.id,a.id);
 assert.deepEqual((await binary('read-shared-original','GET',path+'/original',200,b.accessToken)).bytes,bytes);
 // 非空关联采用明确 SQL 关系夹具，资产和原片仍全部来自 HTTP；不冒充标签/人物管理接口验收。
 const tagID=randomUUID();sql(`INSERT INTO tag (id,"userId",value,color) VALUES (${uuid(tagID)},${uuid(a.id)},'fixture/标签','#123456'); INSERT INTO tag_asset ("assetId","tagId") VALUES (${uuid(created.id)},${uuid(tagID)});`);
 const personID=randomUUID();fixtureGroups.push(personID);sql(`INSERT INTO person_group (id,"clusterGroupId") VALUES (${uuid(personID)},${uuid(users[0].cluster)});INSERT INTO person ("personGroupId","ownerId",name,"birthDate") VALUES (${uuid(personID)},${uuid(a.id)},'fixture person','1970-01-01');INSERT INTO asset_face ("assetId","personGroupId","ownerId","assetVisibility") VALUES (${uuid(created.id)},${uuid(personID)},${uuid(a.id)},'timeline');`);
 const related=(await request('read-nonempty-relations','GET',path,200,undefined,a.accessToken)).body;assert.equal(related.tags.length,1);assert.equal(related.tags[0].id,tagID);assert.equal(related.tags[0].name,'标签');assert.equal(related.tags[0].value,'fixture/标签');assert.equal(related.people.length,1);assert.equal(related.people[0].id,personID);assert.equal(related.people[0].name,'fixture person');assert.equal(related.people[0].birthDate,'1970-01-01');
 const visible=(await request('read-shared-person-name-hidden','GET',path,200,undefined,b.accessToken)).body;assert.deepEqual(visible.people,[]);assert.equal(visible.tags[0].id,tagID);
 // Stack 关系夹具只关联本轮 HTTP 上传的两张图片，验证非空计数和原 timeline 过滤。
 const secondary=await upload('read-stack-second-upload',a.accessToken,Buffer.from(bytes.toString().replace(runID,runID+'-second')),'second.svg',201);assets.push(secondary.id);await metadata(secondary.id,a.id);const stackID=randomUUID();fixtureStacks.push({id:stackID,owner:a.id});sql(`INSERT INTO stack (id,"ownerId","primaryAssetId") VALUES (${uuid(stackID)},${uuid(a.id)},${uuid(created.id)});UPDATE asset SET "stackId"=${uuid(stackID)} WHERE id IN (${uuid(created.id)},${uuid(secondary.id)}) AND "ownerId"=${uuid(a.id)};`);
 const stacked=(await request('read-stack-nonempty','GET',path,200,undefined,a.accessToken)).body;assert.deepEqual(stacked.stack,{id:stackID,primaryAssetId:created.id,assetCount:2});
 sql(`UPDATE asset SET visibility='archive' WHERE id=${uuid(secondary.id)} AND "ownerId"=${uuid(a.id)};`);assert.equal((await request('read-stack-archive-not-counted','GET',path,200,undefined,a.accessToken)).body.stack,null);sql(`UPDATE asset SET visibility='timeline' WHERE id=${uuid(secondary.id)} AND "ownerId"=${uuid(a.id)};`);
 // 独立工具容器生成真实 PNG，覆盖 fullsize 使用原片的重定向路径。
 const png=execFileSync('docker',['run','--rm','--network','none','--cap-drop','ALL','--security-opt','no-new-privileges:true','--memory','512m','--entrypoint','/usr/bin/ffmpeg',identity.worker||identity.api,'-v','error','-f','lavfi','-i','color=c=blue:s=16x8','-frames:v','1','-threads','1','-c:v','png','-f','image2pipe','pipe:1'],{maxBuffer:1e6,timeout:30000});
 const web=await upload('read-web-image-upload',a.accessToken,png,'web.png',201);assets.push(web.id);await metadata(web.id,a.id);const webRedirect=await binary('read-web-fullsize-original-redirect','GET','/api/assets/'+web.id+'/thumbnail?size=fullsize',302,a.accessToken);assert.equal(webRedirect.headers.get('location'),'original?');assert.deepEqual((await binary('read-web-original','GET','/api/assets/'+web.id+'/original',200,a.accessToken)).bytes,png);
 await request('read-unshare','DELETE','/api/albums/'+album.id+'/user/'+b.id,204,undefined,a.accessToken);await binary('read-revoked-original','GET',path+'/original',404,b.accessToken);
 const locked=await upload('read-locked-upload',a.accessToken,Buffer.from(bytes.toString().replace(runID,runID+'-locked')),'locked.svg',201,{visibility:'locked'});assets.push(locked.id);await metadata(locked.id,a.id);
 await request('read-locked-detail-denied','GET','/api/assets/'+locked.id,400,undefined,a.accessToken);await binary('read-locked-original-denied','GET','/api/assets/'+locked.id+'/original',404,a.accessToken);
 await request('read-pin-create','POST','/api/auth/pin-code',204,{pinCode:'123456'},a.accessToken);await request('read-pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'123456'},a.accessToken);
 await request('read-pin-unlocked-detail','GET','/api/assets/'+locked.id,200,undefined,a.accessToken);await binary('read-pin-unlocked-original','GET','/api/assets/'+locked.id+'/original',200,a.accessToken);
 await request('read-pin-lock','POST','/api/auth/session/lock',204,undefined,a.accessToken);await request('read-pin-relocked-detail-denied','GET','/api/assets/'+locked.id,400,undefined,a.accessToken);
}catch(error){failure={message:error.message};}
finally{
 try{
  // 精确清理本轮新增的人物组，避免独立 SQL 关系夹具留下组记录。
  for(const stack of fixtureStacks)sql(`DELETE FROM stack WHERE id=${uuid(stack.id)} AND "ownerId"=${uuid(stack.owner)};`);
  for(const id of fixtureGroups)sql(`DELETE FROM person_group WHERE id=${uuid(id)};`);
  if(users.length){
   const ids=users.map(u=>uuid(u.id)).join(',');
   // 只操作本客户端通过 HTTP 新建的账号与媒体，通过公开删除请求交由原 worker 清理。
   // 账号与全部媒体均为本轮 HTTP 创建，原 worker 负责实际文件和资产清理。
   for(const user of users){const result=(await request('cleanup-user-worker','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken)).body;assert.equal(result.status,'removing');}
   const deadline=Date.now()+30000;let remaining;
   while(true){remaining=Number(sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id IN (${ids}); COMMIT;`));if(remaining===0)break;assert(Date.now()<deadline,'Original worker did not finish user deletion');await new Promise(resolve=>setTimeout(resolve,250));}
   cleanup={method:'Go HTTP deletion -> BullMQ -> original TypeScript worker; read-only database terminal check',remainingUsers:remaining};
   assert.equal(cleanup.remainingUsers,0);assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');for(const user of users){const result=execFileSync('docker',['exec',`${identity.project}-worker-1`,'sh','-c','test ! -d "$1" || find "$1" -type f','fixture-check','/data/upload/'+user.id],{encoding:'utf8'}).trim();assert.equal(result,'');}cleanup.remainingAssets=0;cleanup.remainingOriginalFiles=[];
  }
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'partial_asset_read_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'asset detail and normal image read subset; external backups/HLS/remaining branches unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
