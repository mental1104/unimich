/** 通过独立 HTTP 客户端验证 Go 媒体上传、判重及原 worker 处理闭环；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes} from 'node:crypto';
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
assert(!container.Config.Env.includes('IMMICH_FORK_CONTENT_STORAGE_ENABLED=true'),'Normal lifecycle harness requires content storage disabled');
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
const runID=`lifecycle1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
async function metadata(id,ownerID){const deadline=Date.now()+60000;while(true){const rows=JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('id',a.id,'width',a.width,'height',a.height,'state',t.status,'attempts',t.attempts,'thumbnail',f.path,'size',e."fileSizeInByte")),'[]'::json) FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='thumbnail' AND NOT f."isEdited" WHERE a.id=${uuid(id)} AND a."ownerId"=${uuid(ownerID)}; COMMIT;`));const row=rows[0];assert(row?.state!=='failed',JSON.stringify(row));if(row?.state==='completed'&&row?.thumbnail){return row};assert(Date.now()<deadline,'Original worker did not complete actual metadata and thumbnail');await new Promise(resolve=>setTimeout(resolve,300));}}
/** assetState 用独立只读 SQL 查询 id 的实际状态和已登记文件；id 必须为本轮 HTTP 创建的 UUID。 */
function assetState(id){return JSON.parse(sql(`BEGIN READ ONLY; SELECT row_to_json(x) FROM (SELECT a.id,a.status,a."deletedAt" AS deleted,a."isOffline" AS offline,a."originalPath" AS path,COALESCE((SELECT json_agg(f.path) FROM asset_file f WHERE f."assetId"=a.id),'[]'::json) AS files FROM asset a WHERE a.id=${uuid(id)}) x; COMMIT;`)||'null');}
/** checkFiles 使用原 worker 的只读文件检查，验证 paths 是否仍存在；不删除或修改任何文件。 */
function checkFiles(paths,present){assert(paths.every(p=>p.startsWith('/data/')));const values=JSON.parse(execFileSync('docker',['exec',`${identity.project}-worker-1`,'node','-e','const fs=require("node:fs");process.stdout.write(JSON.stringify(JSON.parse(process.argv[1]).map(p=>fs.existsSync(p))))',JSON.stringify(paths)],{encoding:'utf8'}));assert(values.every(v=>v===present),`Unexpected file existence; expected ${present}`);}
/** gone 等待 ids 在原 worker 的数据库和文件系统均完成删除，paths 是删除前只读采集的精确路径。 */
async function gone(ids,paths){const deadline=Date.now()+30000;while(true){const rows=Number(sql(`BEGIN READ ONLY; SELECT count(*) FROM asset WHERE id IN (${ids.map(uuid).join(',')}); COMMIT;`));if(rows===0){try{checkFiles(paths,false);break;}catch(error){assert(Date.now()<deadline,error.message);}}assert(Date.now()<deadline,'Original worker did not finish actual asset/file deletion');await new Promise(resolve=>setTimeout(resolve,250));}}
try{
 const adminCredentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const registration={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,registration,adminToken)).body;users.push({id:user.id});const login=(await request('login-'+suffix,'POST','/api/auth/login',201,registration)).body;actors.push({...login,id:user.id});}const [a,b]=actors;
 const media=[];for(const [suffix,actor,visibility] of [['a1',a,'timeline'],['a2',a,'timeline'],['b1',b,'timeline'],['locked',a,'locked']]){const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="#2171b5"/><desc>${runID}-${suffix}</desc></svg>`);const result=await upload('lifecycle-upload-'+suffix,actor.accessToken,bytes,suffix+'.svg',201,{visibility});assets.push(result.id);await metadata(result.id,actor.id);const row=assetState(result.id);const paths=[row.path,...row.files];checkFiles(paths,true);media.push({id:result.id,owner:actor.id,bytes,paths});}const [first,second,other,locked]=media;
 const quota=first.bytes.length+second.bytes.length+locked.bytes.length;
 assert.equal((await request('lifecycle-initial-quota','GET','/api/users/me',200,undefined,a.accessToken)).body.quotaUsageInBytes,quota);
 const album=(await request('lifecycle-shared-album','POST','/api/albums',201,{albumName:runID,assetIds:[first.id],albumUsers:[{userId:b.id,role:'editor'}]},a.accessToken)).body;
 await request('lifecycle-shared-editor-cannot-delete','DELETE','/api/assets',400,{ids:[first.id],force:true},b.accessToken);
 await request('lifecycle-admin-no-bypass','DELETE','/api/assets',400,{ids:[first.id],force:true},adminToken);
 await request('lifecycle-mixed-owner-batch-denied','DELETE','/api/assets',400,{ids:[first.id,other.id],force:true},a.accessToken);assert.equal(assetState(first.id).status,'active');assert.equal(assetState(other.id).status,'active');checkFiles(first.paths,true);
 await request('lifecycle-missing-id-denied','DELETE','/api/assets',400,{ids:['00000000-0000-4000-8000-000000000001']},a.accessToken);
 await request('lifecycle-invalid-id','DELETE','/api/assets',400,{ids:['invalid']},a.accessToken);
 await request('lifecycle-null-force','DELETE','/api/assets',400,{ids:[first.id],force:null},a.accessToken);
 await request('lifecycle-empty-delete','DELETE','/api/assets',204,{ids:[]},a.accessToken);
 await request('lifecycle-soft-delete-case-sensitive-force','DELETE','/api/assets',204,{ids:[first.id],Force:true},a.accessToken);assert.equal(assetState(first.id).status,'trashed');assert(assetState(first.id).deleted);checkFiles(first.paths,true);
 assert.equal((await request('lifecycle-soft-delete-info','GET','/api/assets/'+first.id,200,undefined,a.accessToken)).body.isTrashed,true);
 assert.equal((await request('lifecycle-soft-delete-keeps-quota','GET','/api/users/me',200,undefined,a.accessToken)).body.quotaUsageInBytes,quota);
 // 原片在回收站仍允许 owner 读取；逐字节核验软删没有改动原片。
 const original=await fetch(base+'/api/assets/'+first.id+'/original',{headers:{Authorization:`Bearer ${a.accessToken}`}});assert.equal(original.status,200);assert.deepEqual(Buffer.from(await original.arrayBuffer()),first.bytes);
 assert.equal((await request('lifecycle-restore-duplicates-input-count','POST','/api/trash/restore/assets',200,{ids:[first.id,first.id]},a.accessToken)).body.count,2);assert.equal(assetState(first.id).status,'active');assert.equal(assetState(first.id).deleted,null);checkFiles(first.paths,true);
 assert.equal((await request('lifecycle-restore-already-active-input-count','POST','/api/trash/restore/assets',200,{ids:[first.id]},a.accessToken)).body.count,1);
 assert.equal((await request('lifecycle-restore-empty','POST','/api/trash/restore/assets',200,{ids:[]},a.accessToken)).body.count,0);
 await request('lifecycle-restore-other-denied','POST','/api/trash/restore/assets',400,{ids:[other.id]},a.accessToken);
 // 只在隔离测试库为本轮资产模拟旧版离线标记，读取DTO与真实HTTP操作必须一致。
 sql(`UPDATE asset SET status='active',"deletedAt"=now(),"isOffline"=true WHERE id=${uuid(first.id)};`);
 assert.equal((await request('legacy-trash-info','GET','/api/assets/'+first.id,200,undefined,a.accessToken)).body.isTrashed,true);
 assert.equal((await request('legacy-trash-selected-restore','POST','/api/trash/restore/assets',200,{ids:[first.id]},a.accessToken)).body.count,1);
 assert.equal(assetState(first.id).deleted,null);assert.equal(assetState(first.id).offline,true);checkFiles(first.paths,true);
 sql(`UPDATE asset SET "deletedAt"=now() WHERE id IN (${uuid(first.id)},${uuid(other.id)});`);
 assert.equal((await request('legacy-trash-restore-all-owner','POST','/api/trash/restore',200,undefined,a.accessToken)).body.count,1);
 assert.equal(assetState(first.id).deleted,null);assert(assetState(other.id).deleted);assert.equal(assetState(first.id).offline,true);
 assert.equal((await request('legacy-trash-restore-other-owner','POST','/api/trash/restore/assets',200,{ids:[other.id]},b.accessToken)).body.count,1);
 // 消除本测试模拟的离线字段，恢复原有后续物理清理场景；原片始终存在且未改写。
 sql(`UPDATE asset SET "isOffline"=false WHERE id IN (${uuid(first.id)},${uuid(other.id)});`);
 await request('lifecycle-soft-delete-a2','DELETE','/api/assets',204,{ids:[first.id,second.id]},a.accessToken);
 await request('lifecycle-soft-delete-b1','DELETE','/api/assets',204,{ids:[other.id]},b.accessToken);
 // 即使控制器不使用正文，原全局 JSON 解析仍会在任何写入前拒绝损坏 JSON。
 for(const endpoint of ['empty','restore']){const response=await fetch(base+'/api/trash/'+endpoint,{method:'POST',headers:{Authorization:`Bearer ${a.accessToken}`,'content-type':'application/json'},body:'{"broken":',signal:AbortSignal.timeout(10000)});const value=await response.json();records.push({label:'lifecycle-malformed-body-'+endpoint,method:'POST',path:'/api/trash/'+endpoint,status:response.status,expectedStatus:400,result:response.status===400?'passed':'failed',response:redact(value)});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,400,'Malformed JSON must be rejected before trash mutation');assert.deepEqual(value,{message:'Unexpected end of JSON input'});assert.equal(assetState(first.id).status,'trashed');assert.equal(assetState(second.id).status,'trashed');checkFiles(first.paths,true);}
 assert.equal((await request('lifecycle-restore-all-a','POST','/api/trash/restore',200,undefined,a.accessToken)).body.count,2);assert.equal(assetState(first.id).status,'active');assert.equal(assetState(second.id).status,'active');assert.equal(assetState(other.id).status,'trashed');checkFiles(other.paths,true);
 assert.equal((await request('lifecycle-empty-empty-a','POST','/api/trash/empty',200,undefined,a.accessToken)).body.count,0);
 await request('lifecycle-force-first','DELETE','/api/assets',204,{ids:[first.id],force:true},a.accessToken);await gone([first.id],first.paths);
 assert.equal((await request('lifecycle-force-quota-reduced','GET','/api/users/me',200,undefined,a.accessToken)).body.quotaUsageInBytes,second.bytes.length+locked.bytes.length);
 assert.equal(assetState(second.id).status,'active');assert.equal(assetState(other.id).status,'trashed');checkFiles(second.paths,true);checkFiles(other.paths,true);
 await request('lifecycle-soft-delete-second','DELETE','/api/assets',204,{ids:[second.id]},a.accessToken);
 // 保留真实删除时间，仅把本人合成资产改回旧active状态，验证清空接口能实际纳入它。
 sql(`UPDATE asset SET status='active' WHERE id=${uuid(second.id)};`);
 assert.equal((await request('legacy-trash-before-empty','GET','/api/assets/'+second.id,200,undefined,a.accessToken)).body.isTrashed,true);
 assert.equal((await request('lifecycle-empty-a','POST','/api/trash/empty',200,undefined,a.accessToken)).body.count,1);await gone([second.id],second.paths);assert.equal(assetState(other.id).status,'trashed');checkFiles(other.paths,true);
 await request('lifecycle-locked-delete-denied','DELETE','/api/assets',400,{ids:[locked.id]},a.accessToken);
 await request('lifecycle-pin-create','POST','/api/auth/pin-code',204,{pinCode:'123456'},a.accessToken);await request('lifecycle-pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'123456'},a.accessToken);
 await request('lifecycle-locked-soft-delete','DELETE','/api/assets',204,{ids:[locked.id]},a.accessToken);await request('lifecycle-pin-lock','POST','/api/auth/session/lock',204,undefined,a.accessToken);
 await request('lifecycle-locked-selected-restore-denied','POST','/api/trash/restore/assets',400,{ids:[locked.id]},a.accessToken);
 // 原整个回收站恢复仅按 owner/status，不使用逐项 PIN 权限；明确冻结这个差异。
 assert.equal((await request('lifecycle-locked-restore-all','POST','/api/trash/restore',200,undefined,a.accessToken)).body.count,1);assert.equal(assetState(locked.id).status,'active');checkFiles(locked.paths,true);
 await request('lifecycle-pin-unlock-again','POST','/api/auth/session/unlock',204,{pinCode:'123456'},a.accessToken);await request('lifecycle-locked-force-delete','DELETE','/api/assets',204,{ids:[locked.id],force:true},a.accessToken);await gone([locked.id],locked.paths);
 assert.equal((await request('lifecycle-owner-quota-zero','GET','/api/users/me',200,undefined,a.accessToken)).body.quotaUsageInBytes,0);
 assert.equal((await request('lifecycle-restore-b','POST','/api/trash/restore',200,undefined,b.accessToken)).body.count,1);checkFiles(other.paths,true);
 const deleteKey=(await request('lifecycle-delete-only-key','POST','/api/api-keys',201,{permissions:['asset.delete']},b.accessToken)).body;
 await request('lifecycle-key-force-delete','DELETE','/api/assets',204,{ids:[other.id],force:true},undefined,{'x-api-key':deleteKey.secret});await gone([other.id],other.paths);
 assert.equal((await request('lifecycle-other-quota-zero','GET','/api/users/me',200,undefined,b.accessToken)).body.quotaUsageInBytes,0);
 assert.equal(sql(`SELECT count(*) FROM album_asset WHERE "albumId"=${uuid(album.id)};`),'0');
 protocolEvidence.push({kind:'HTTP trash/restore and force deletion -> original AssetEmptyTrash/AssetDelete/FileDelete',createdAssets:media.length,verifiedDeletedAssets:media.length,originalAndDerivedFiles:media.reduce((s,m)=>s+m.paths.length,0),allFilesRemoved:true,quotaBothUsers:0,otherUserTrashedAssetPreservedUntilOwnDeletion:true,fixtureSetup:'All media, users and albums created via HTTP; scoped SQL only simulates legacy trash flags on this run assets'});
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
   cleanup={method:'Go HTTP deletion -> BullMQ -> original TypeScript worker; read-only database terminal check',remainingUsers:remaining};
   assert.equal(cleanup.remainingUsers,0);assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');for(const user of users){const result=execFileSync('docker',['exec',`${identity.project}-worker-1`,'sh','-c','test ! -d "$1" || find "$1" -type f','fixture-check','/data/upload/'+user.id],{encoding:'utf8'}).trim();assert.equal(result,'');}cleanup.remainingAssets=0;cleanup.remainingOriginalFiles=[];
  }
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'partial_asset_lifecycle_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'normal media trash/restore/delete subset; shared physical backups/Live Photo/concurrency/events unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
