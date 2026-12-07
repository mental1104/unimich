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
const runID=`download1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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


const assets=[];const protocolEvidence=[];const motionFixtures=[];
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
async function metadata(id,ownerID){const deadline=Date.now()+60000;while(true){const rows=JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('id',a.id,'width',a.width,'height',a.height,'state',t.status,'attempts',t.attempts,'thumbnail',f.path,'size',e."fileSizeInByte")),'[]'::json) FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='thumbnail' AND NOT f."isEdited" WHERE a.id=${uuid(id)} AND a."ownerId"=${uuid(ownerID)}; COMMIT;`));const row=rows[0];assert(row?.state!=='failed',JSON.stringify(row));if(row?.state==='completed'&&row?.thumbnail){return row};assert(Date.now()<deadline,'Original worker did not complete actual metadata and thumbnail');await new Promise(resolve=>setTimeout(resolve,300));}}
/** archive 对 path 以 token 发起 JSON 或表单 body；返回实际 ZIP bytes 并保存只读解包所需文件。
 * expected 是状态，label 只用于证据命名，不传给业务服务器。
 */
async function archive(label,token,body,expected=200,form=false){const response=await fetch(base+'/api/download/archive',{method:'POST',headers:{Authorization:`Bearer ${token}`,'content-type':form?'application/x-www-form-urlencoded':'application/json'},body:form?body.toString():JSON.stringify(body),signal:AbortSignal.timeout(20000)});const bytes=Buffer.from(await response.arrayBuffer());records.push({label,method:'POST',path:'/api/download/archive',status:response.status,expectedStatus:expected,result:response.status===expected?'passed':'failed',bytes:bytes.length,disposition:response.headers.get('content-disposition')});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,expected,label);if(expected!==200)return {bytes,headers:response.headers};const file=resolve(output,label+'.zip');writeFileSync(file,bytes);return {file,bytes,headers:response.headers};}
/** unpack 验证 file 中每项名字、大小和 SHA-1；ZIP_STORED 可由中央目录逐项解析，包括同名条目。
 * 返回按中央目录顺序排列的条目，避免 unzip -p 同名输出拼接掩盖重复命名错误。
 */
function unpack(file){const bytes=readFileSync(file);const end=bytes.lastIndexOf(Buffer.from([0x50,0x4b,0x05,0x06]));assert(end>=0);const count=bytes.readUInt16LE(end+10);let position=bytes.readUInt32LE(end+16);const entries=[];for(let i=0;i<count;i++){assert.equal(bytes.readUInt32LE(position),0x02014b50);const method=bytes.readUInt16LE(position+10);assert.equal(method,0,'ZIP must use original store strategy');const size=bytes.readUInt32LE(position+24);const compressed=bytes.readUInt32LE(position+20);const nameLength=bytes.readUInt16LE(position+28),extraLength=bytes.readUInt16LE(position+30),commentLength=bytes.readUInt16LE(position+32);const name=bytes.subarray(position+46,position+46+nameLength).toString();const local=bytes.readUInt32LE(position+42);assert.equal(bytes.readUInt32LE(local),0x04034b50);const start=local+30+bytes.readUInt16LE(local+26)+bytes.readUInt16LE(local+28);const data=bytes.subarray(start,start+compressed);assert.equal(data.length,size);entries.push({name,size,hash:createHash('sha1').update(data).digest('hex')});position+=46+nameLength+extraLength+commentLength;}if(entries.length)execFileSync('unzip',['-t',file],{encoding:'utf8'});return entries;}
try{
 const adminCredentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const registration={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,registration,adminToken)).body;users.push({id:user.id});const login=(await request('login-'+suffix,'POST','/api/auth/login',201,registration)).body;actors.push({...login,id:user.id});}const [a,b]=actors;
 const originals=[];for(const [suffix,name] of [['X','asset.svg'],['Y','asset.svg'],['Z','CON.svg']]){const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="#2171b5"/><desc>${runID}-${suffix}</desc></svg>`);const result=await upload('download-upload-'+suffix,a.accessToken,bytes,name,201);assets.push(result.id);originals.push({id:result.id,name,bytes,hash:createHash('sha1').update(bytes).digest('hex')});await metadata(result.id,a.id);}
 const ids=originals.map(o=>o.id);const total=originals.reduce((s,o)=>s+o.bytes.length,0);
 await request('download-info-no-selector','POST','/api/download/info',400,{},a.accessToken);await request('download-info-invalid-id','POST','/api/download/info',400,{assetIds:['bad']},a.accessToken);await request('download-info-zero-size','POST','/api/download/info',400,{assetIds:ids,archiveSize:0},a.accessToken);await request('download-info-cross-user','POST','/api/download/info',400,{assetIds:ids},b.accessToken);await request('download-info-admin-no-bypass','POST','/api/download/info',400,{assetIds:ids},adminToken);
 assert.deepEqual((await request('download-info-empty','POST','/api/download/info',201,{assetIds:[]},a.accessToken)).body,{totalSize:0,archives:[]});
 const plan=(await request('download-info-assets','POST','/api/download/info',201,{assetIds:ids},a.accessToken)).body;assert.equal(plan.totalSize,total);assert.equal(plan.archives.length,1);assert.deepEqual(plan.archives[0].assetIds.sort(),[...ids].sort());
 const small=(await request('download-info-small-groups','POST','/api/download/info',201,{assetIds:ids,archiveSize:1},a.accessToken)).body;assert.equal(small.archives.length,3);assert.deepEqual(small.archives.flatMap(a=>a.assetIds).sort(),[...ids].sort());
 const equal=(await request('download-info-exact-threshold','POST','/api/download/info',201,{assetIds:ids.slice(0,2),archiveSize:originals[0].bytes.length},a.accessToken)).body;assert.equal(equal.archives.length,1);assert.equal(equal.archives[0].size,originals[0].bytes.length+originals[1].bytes.length);
 const album=(await request('download-create-album','POST','/api/albums',201,{albumName:runID,assetIds:ids,albumUsers:[{userId:b.id,role:'viewer'}]},a.accessToken)).body;
 const shared=(await request('download-info-shared-album','POST','/api/download/info',201,{albumId:album.id},b.accessToken)).body;assert.equal(shared.totalSize,total);assert.deepEqual(shared.archives.flatMap(a=>a.assetIds).sort(),[...ids].sort());
 assert.deepEqual((await request('download-info-selector-precedence','POST','/api/download/info',201,{assetIds:[],albumId:album.id,userId:b.id},a.accessToken)).body,{totalSize:0,archives:[]});
 assert.equal((await request('download-info-own-timeline','POST','/api/download/info',201,{userId:a.id},a.accessToken)).body.totalSize,total);await request('download-info-other-timeline','POST','/api/download/info',400,{userId:a.id},b.accessToken);
 const key=(await request('download-key','POST','/api/api-keys',201,{permissions:['asset.download']},a.accessToken)).body;assert.equal((await request('download-key-plan-no-extra-user-scope','POST','/api/download/info',201,{userId:a.id},undefined,{'x-api-key':key.secret})).body.totalSize,total);
 // 只为下载规划建立嵌入运动资源的隔离 metadata 夹具，不创建文件、不冒充 Live Photo 处理。
 const motionID=randomUUID();motionFixtures.push({id:motionID,owner:a.id});sql(`INSERT INTO asset (id,"ownerId",type,"originalPath","originalFileName","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm",visibility) VALUES (${uuid(motionID)},${uuid(a.id)},'VIDEO','/data/encoded-video/${a.id}/${runID}-motion.mp4','motion.mp4','1970-01-02T00:00:00Z','1970-01-02T00:00:00Z','1970-01-02T00:00:00Z',decode('${randomBytes(20).toString('hex')}','hex'),'sha1','hidden');INSERT INTO asset_exif ("assetId","fileSizeInByte") VALUES (${uuid(motionID)},321);UPDATE asset SET "livePhotoVideoId"=${uuid(motionID)} WHERE id=${uuid(ids[0])} AND "ownerId"=${uuid(a.id)};`);
 const excluded=(await request('download-embedded-motion-default-excluded','POST','/api/download/info',201,{assetIds:[ids[0]]},a.accessToken)).body;assert.equal(excluded.totalSize,originals[0].bytes.length);assert.deepEqual(excluded.archives.flatMap(a=>a.assetIds),[ids[0]]);
 await request('download-embedded-preference-on','PATCH','/api/users/me/preferences',200,{download:{includeEmbeddedVideos:true}},a.accessToken);
 const included=(await request('download-embedded-motion-included','POST','/api/download/info',201,{assetIds:[ids[0]]},a.accessToken)).body;assert.equal(included.totalSize,originals[0].bytes.length+321);assert.deepEqual(included.archives.flatMap(a=>a.assetIds),[ids[0],motionID]);
 await request('download-embedded-preference-off','PATCH','/api/users/me/preferences',200,{download:{includeEmbeddedVideos:false}},a.accessToken);sql(`UPDATE asset SET "livePhotoVideoId"=NULL WHERE id=${uuid(ids[0])} AND "ownerId"=${uuid(a.id)};DELETE FROM asset WHERE id=${uuid(motionID)} AND "ownerId"=${uuid(a.id)};`);motionFixtures.pop();
 const zip=await archive('download-normal',a.accessToken,{assetIds:ids,archiveName:'中文 下载'});assert.equal(zip.headers.get('content-type'),'application/octet-stream');assert.equal(zip.headers.get('content-disposition'),"attachment; filename*=UTF-8''"+encodeURIComponent('中文 下载')+'.zip');
 assert.deepEqual(unpack(zip.file),originals.map((o,i)=>({name:i===0?'asset.svg':i===1?'asset+1.svg':'unnamed.svg',size:o.bytes.length,hash:o.hash})));
 const comma=await archive('download-json-comma-edited-fallback',a.accessToken,{assetIds:ids.slice(0,2).join(','),edited:'true'});assert.deepEqual(unpack(comma.file).map(e=>e.hash),originals.slice(0,2).map(o=>o.hash));
 const repeat=await archive('download-repeat-id',a.accessToken,{assetIds:[ids[0],ids[0]]});assert.deepEqual(unpack(repeat.file).map(e=>e.name),['asset.svg','asset+1.svg']);assert(unpack(repeat.file).every(e=>e.hash===originals[0].hash));assert.equal(repeat.headers.get('content-disposition'),null);
 const form=await archive('download-form',a.accessToken,new URLSearchParams({assetIds:ids.slice(0,2).join(','),archiveName:'form',edited:'false'}),200,true);assert.deepEqual(unpack(form.file).map(e=>e.hash),originals.slice(0,2).map(o=>o.hash));
 await archive('download-empty-zip',a.accessToken,{assetIds:[]},500);
 await archive('download-missing-ids',a.accessToken,{},400);await archive('download-null-ids',a.accessToken,{assetIds:null},400);await archive('download-bad-edited',a.accessToken,{assetIds:ids,edited:'invalid'},400);
 // 临时撤销成员后再次检查：旧计划不能成为新的媒体访问凭据。
 await request('download-revoke-share','DELETE','/api/albums/'+album.id+'/user/'+b.id,204,undefined,a.accessToken);await request('download-info-revoked-album','POST','/api/download/info',400,{albumId:album.id},b.accessToken);await archive('download-revoked-archive',b.accessToken,{assetIds:ids},400);
 protocolEvidence.push({kind:'ZIP decoded from central and local records; every entry has exact original bytes',archives:4,entries:unpack(zip.file).map(e=>({name:e.name,size:e.size,sha1Matches:true})),fixtureSetup:'Real media/albums created through HTTP; one isolated SQL embedded-motion metadata fixture for planning only; no Live Photo media acceptance'});
}catch(error){failure={message:error.message};}
finally{
 try{
  for(const f of motionFixtures)sql(`DELETE FROM asset WHERE id=${uuid(f.id)} AND "ownerId"=${uuid(f.owner)};`);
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
 const summary={kind:'partial_download_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'normal asset/album/timeline planning and ZIP subset; Live Photo/backup recovery and remaining branches unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
