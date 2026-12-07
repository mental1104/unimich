/** 通过独立 HTTP 客户端验证资产关联复制、旁车复制及管理员 OAuth 全局解绑；只接受归属明确的隔离栈。 */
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
const runID=`copy1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

const media=[];const sidecars=[];const observations=[];const adminKeys=[];const preservedOAuth=new Map();let heldSource;
/** waitFor 在 timeout 内轮询实际 predicate，不写入或伪造 worker 完成状态。 */
async function waitFor(label,predicate,timeout=60000){const deadline=Date.now()+timeout;while(!predicate()){assert(Date.now()<deadline,label);await new Promise(resolve=>setTimeout(resolve,250));}}
/** assetState 对本次 id 独立读取关系、收藏与 sidecar；包含任务代次供无操作/失败边界比较。 */
function assetState(id){return JSON.parse(sql(`BEGIN READ ONLY; SELECT json_build_object('id',a.id,'stackId',a."stackId",'favorite',a."isFavorite",'originalPath',a."originalPath",'updatedAt',a."updatedAt",'albums',(SELECT COALESCE(json_agg("albumId" ORDER BY "albumId"),'[]') FROM album_asset WHERE "assetId"=a.id),'shares',(SELECT COALESCE(json_agg("sharedLinkId" ORDER BY "sharedLinkId"),'[]') FROM shared_link_asset WHERE "assetId"=a.id),'sidecar',(SELECT json_build_object('id',id,'path',path) FROM asset_file WHERE "assetId"=a.id AND type='sidecar' AND NOT "isEdited" LIMIT 1),'task',(SELECT json_build_object('status',status,'generation',generation,'attempts',attempts) FROM fork_asset_task_status WHERE "assetId"=a.id AND "taskName"='metadata-extraction')) FROM asset a WHERE a.id=${uuid(id)}; COMMIT;`));}
/** copy 发送源 source/目标 target 的真实复制请求，flags 只包含原五项开关，status 为明确原行为。 */
async function copy(label,token,source,target,flags={},status=204,headers={}){return request(label,'PUT','/api/assets/copy',status,{sourceId:source.id,targetId:target.id,...flags},token,headers);}
const off={albums:false,sharedLinks:false,stack:false,favorite:false,sidecar:false};
/** fixturePath 只接受本次 HTTP 上传/元数据确认的用户文件路径，不能接触其他账号或根外文件。 */
function fixturePath(path){assert(media.some(row=>path===row.originalPath||path===row.originalPath+'.xmp')||sidecars.includes(path));assert(users.some(user=>path.startsWith('/data/upload/'+user.id+'/')));return path;}
/** fileExists 检查受限 path 的实际文件；仅退出码 1 表示不存在，其余错误不隐藏。 */
function fileExists(path){fixturePath(path);try{execFileSync('docker',['exec',identity.project+'-worker-1','test','-e',path],{stdio:'pipe'});return true;}catch(error){assert.equal(error.status,1);return false;}}
/** fileBytes 只读取已确认夹具 path 的实际字节，返回摘要核验输入，不保存媒体内容。 */
function fileBytes(path){fixturePath(path);return execFileSync('docker',['exec',identity.project+'-worker-1','cat',path]);}
/** fileMode 独立读取夹具 path 的真实权限，用于核对 Node copyFile 的源权限继承。 */
function fileMode(path){fixturePath(path);return Number(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','process.stdout.write(String(require("fs").statSync(process.argv[1]).mode&511))',path],{encoding:'utf8'}));}
/** holdSource 将本次源 sidecar 暂时移到同目录，restore 恢复它；这是只针对合成数据的精确 I/O 故障夹具。 */
function holdSource(path,restore=false){fixturePath(path);const held=path+'.'+runID+'.held';execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','require("fs").renameSync(process.argv[1],process.argv[2])',restore?held:path,restore?path:held]);heldSource=restore?undefined:path;}
/** uploadFixture 用实际 multipart 上传 bytes 和可选 XMP，返回原片路径/输入；所有日期固定 1970。
 * sidecarText 为 null 时不上传伴随文件；不 SQL 插入或手动登记资产。
 */
async function uploadFixture(label,actor,bytes,sidecarText){const form=new FormData();form.set('fileCreatedAt','1970-01-02T12:00:00.000Z');form.set('fileModifiedAt','1970-01-02T12:00:00.000Z');form.set('assetData',new Blob([bytes]),label+'.png');if(sidecarText!==null)form.set('sidecarData',new Blob([Buffer.from(sidecarText)]),label+'.png.xmp');const response=await fetch(base+'/api/assets',{method:'POST',headers:{Authorization:'Bearer '+actor.token},body:form,signal:AbortSignal.timeout(20000)});const body=await response.json();records.push({label:'upload-'+label,method:'POST',path:'/api/assets',status:response.status,expectedStatus:201,result:response.status===201?'passed':'failed',response:redact(body)});if(response.status===201)assets.push(body.id);assert.equal(response.status,201);await metadata(body.id,actor.id);const state=assetState(body.id);const item={...body,originalPath:state.originalPath,bytes,ownerID:actor.id};media.push(item);if(state.sidecar)sidecars.push(state.sidecar.path);return item;}
/** oauthFixture 只为本次新建用户 id 设置合成 OAuth 关联，用于验收解绑持久化；不是 OAuth 登录验收。 */
function oauthFixture(id,value){assert(users.some(user=>user.id===id));const hex=Buffer.from(value).toString('hex');sql(`UPDATE "user" SET "oauthId"=convert_from(decode('${hex}','hex'),'UTF8') WHERE id=${uuid(id)};`);}
try{
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 const actors=[];for(const label of ['owner','other','deleted']){const credentials={email:runID+'-'+label+'@example.invalid',password:'SyntheticCopy1970!',name:'Copy 1970 '+label};const user=(await request('create-'+label,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const token=(await request('login-'+label,'POST','/api/auth/login',201,credentials)).body.accessToken;actors.push({...user,token});}
 const [owner,other,deleted]=actors;
 const xmp=description=>'<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" xmlns:dc="http://purl.org/dc/elements/1.1/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"><dc:description><rdf:Alt><rdf:li xml:lang="x-default">'+description+'</rdf:li></rdf:Alt></dc:description></rdf:Description></rdf:RDF></x:xmpmeta>';
 for(let i=0;i<7;i++){const bytes=execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e',`const sharp=require('sharp');sharp({create:{width:48,height:32,channels:3,background:{r:${20+i*30},g:150,b:50}}}).png().toBuffer().then(bytes=>process.stdout.write(bytes));`]);await uploadFixture('copy-'+i,i===6?other:owner,bytes,i<2?xmp(i===0?'source metadata 1970':'target metadata 1970'):null);}
 const [source,target,peer,newTarget,newPeer,noSidecar,foreign]=media;
 await request('source-favorite','PUT','/api/assets/'+source.id,200,{isFavorite:true},owner.token);
 const sourceAlbum=(await request('source-album','POST','/api/albums',201,{albumName:runID+' source',assetIds:[source.id],albumUsers:[{userId:other.id,role:'viewer'}]},owner.token)).body;
 const targetAlbum=(await request('target-album','POST','/api/albums',201,{albumName:runID+' target',assetIds:[target.id]},owner.token)).body;
 const sourceShare=(await request('source-share','POST','/api/shared-links',201,{type:'INDIVIDUAL',assetIds:[source.id]},owner.token)).body;
 const targetShare=(await request('target-share','POST','/api/shared-links',201,{type:'INDIVIDUAL',assetIds:[target.id]},owner.token)).body;
 const sourceStack=(await request('source-stack','POST','/api/stacks',201,{assetIds:[source.id,peer.id]},owner.token)).body;
 let before=assetState(target.id);await copy('all-disabled',owner.token,source,target,off);assert.deepEqual(assetState(target.id),before);
 await copy('favorite-only',owner.token,source,target,{...off,favorite:true});assert.equal(assetState(target.id).favorite,true);assert.deepEqual(assetState(target.id).albums,[targetAlbum.id]);
 await request('reset-target-favorite','PUT','/api/assets/'+target.id,200,{isFavorite:false},owner.token);await copy('albums-only',owner.token,source,target,{...off,albums:true});assert.deepEqual(new Set(assetState(target.id).albums),new Set([sourceAlbum.id,targetAlbum.id]));assert.equal(assetState(target.id).favorite,false);assert.deepEqual(assetState(target.id).shares,[targetShare.id]);
 await copy('shares-only',owner.token,source,target,{...off,sharedLinks:true});assert.deepEqual(new Set(assetState(target.id).shares),new Set([sourceShare.id,targetShare.id]));assert.equal(assetState(target.id).stackId,null);
 await copy('stack-only',owner.token,source,target,{...off,stack:true});assert.equal(assetState(target.id).stackId,sourceStack.id);await request('remove-target-from-stack','DELETE','/api/stacks/'+sourceStack.id+'/assets/'+target.id,204,undefined,owner.token);
 const sourcePath=assetState(source.id).sidecar.path,oldTargetPath=assetState(target.id).sidecar.path;execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','require("fs").chmodSync(process.argv[1],416)',fixturePath(sourcePath)]);assert.equal(fileMode(sourcePath),0o640);const generation=assetState(target.id).task.generation;
 await copy('copy-default-all',owner.token,source,target);const copiedPath=target.originalPath+'.xmp';await waitFor('Copied target metadata did not complete',()=>{const row=assetState(target.id).task;return row.generation===generation+1&&row.status==='completed';});assert.equal(assetState(target.id).sidecar.path,copiedPath);assert(!fileExists(oldTargetPath));assert.deepEqual(fileBytes(copiedPath),fileBytes(sourcePath));assert.equal(fileMode(copiedPath),0o640);assert.equal(assetState(target.id).favorite,true);assert.equal(assetState(target.id).stackId,sourceStack.id);assert.equal((await request('copied-target-detail','GET','/api/assets/'+target.id,200,undefined,owner.token)).body.exifInfo.description,'source metadata 1970');
 observations.push({label:'default-copy',albums:assetState(target.id).albums.length,shares:assetState(target.id).shares.length,stackJoined:true,favorite:true,sidecarBytesEqual:true,sourceModePreserved:true,metadataGenerationDelta:1,description:'source metadata 1970'});
 const repeated=assetState(target.id);await copy('relations-repeat-without-stack-sidecar',owner.token,source,target,{stack:false,sidecar:false});assert.deepEqual(assetState(target.id).albums,repeated.albums);assert.deepEqual(assetState(target.id).shares,repeated.shares);assert.equal(assetState(target.id).task.generation,repeated.task.generation);
 const destinationStack=(await request('destination-stack','POST','/api/stacks',201,{assetIds:[newTarget.id,newPeer.id]},owner.token)).body;await request('trash-source-stack-member','DELETE','/api/assets',204,{ids:[peer.id]},owner.token);await copy('merge-existing-stacks',owner.token,source,newTarget,{...off,stack:true});for(const row of [source,target,peer,newTarget,newPeer])assert.equal(assetState(row.id).stackId,destinationStack.id);assert.equal(sql(`SELECT count(*) FROM stack WHERE id=${uuid(sourceStack.id)};`),'0');assert.equal((await request('destination-primary-preserved','GET','/api/stacks/'+destinationStack.id,200,undefined,owner.token)).body.primaryAssetId,newTarget.id);await request('restore-stack-member','POST','/api/trash/restore/assets',200,{ids:[peer.id]},owner.token);
 await copy('same-stack-original-dissolve',owner.token,source,newTarget,{...off,stack:true});for(const row of [source,target,peer,newTarget,newPeer])assert.equal(assetState(row.id).stackId,null);observations.push({label:'stack-merge-and-same-stack',movedMembers:5,trashedMemberMoved:true,targetPrimaryPreserved:true,sameStackDissolved:true});
 const retainedStack=(await request('retained-target-stack','POST','/api/stacks',201,{assetIds:[newTarget.id,newPeer.id]},owner.token)).body;await copy('source-without-stack-noop',owner.token,noSidecar,newTarget,{...off,stack:true});assert.equal(assetState(newTarget.id).stackId,retainedStack.id);
 before=assetState(target.id);await copy('source-without-sidecar-noop',owner.token,noSidecar,target,{...off,sidecar:true});assert.deepEqual(assetState(target.id),before);
 for(const [label,token,src,dst]of [['foreign-source',owner.token,foreign,target],['foreign-target',owner.token,source,foreign],['shared-viewer',other.token,source,target],['admin-not-owner',adminToken,source,target]])await copy(label,token,src,dst,off,400);
 await copy('self-copy-denied',owner.token,source,source,off,400);await copy('missing-copy-denied',owner.token,source,{id:randomUUID()},off,400);await copy('uppercase-source-denied',owner.token,{id:source.id.toUpperCase()},target,off,400);await copy('anonymous-copy',undefined,source,target,off,401);
 const copyKey=(await request('copy-key','POST','/api/api-keys',201,{name:runID+' copy',permissions:['asset.copy']},owner.token)).body;await copy('exact-copy-key',undefined,source,target,off,204,{'x-api-key':copyKey.secret});const wrongKey=(await request('wrong-copy-key','POST','/api/api-keys',201,{name:runID+' read',permissions:['asset.read']},owner.token)).body;await copy('wrong-copy-scope',undefined,source,target,off,403,{'x-api-key':wrongKey.secret});
 await request('copy-pin-create','POST','/api/auth/pin-code',204,{pinCode:'246810'},owner.token);await request('copy-pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'246810'},owner.token);await request('lock-copy-source','PUT','/api/assets/'+source.id,200,{visibility:'locked'},owner.token);await request('copy-pin-lock','POST','/api/auth/session/lock',204,undefined,owner.token);await copy('locked-copy-denied',owner.token,source,target,off,400);await copy('locked-copy-key-denied',undefined,source,target,off,400,{'x-api-key':copyKey.secret});await request('copy-pin-reunlock','POST','/api/auth/session/unlock',204,{pinCode:'246810'},owner.token);await copy('locked-copy-elevated',owner.token,source,target,off);await request('unlock-copy-source','PUT','/api/assets/'+source.id,200,{visibility:'timeline'},owner.token);
 for(const body of [{},{sourceId:null,targetId:'bad'},{sourceId:source.id,targetId:target.id,albums:null},{sourceId:source.id,targetId:target.id,sharedLinks:'true',favorite:1,sidecar:[]},{SourceId:source.id,targetId:target.id}])await request('copy-invalid-'+JSON.stringify(body),'PUT','/api/assets/copy',400,body,owner.token);

 // 原 unlink 不删除目录；合成目录故障不能因为 Go Remove 的目录语义而变成成功复制。
 const directoryHold=copiedPath+'.'+runID+'.directory-held';fixturePath(copiedPath);
 execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','const fs=require("fs");fs.renameSync(process.argv[1],process.argv[2]);fs.mkdirSync(process.argv[1]);',copiedPath,directoryHold]);
 try{await copy('sidecar-directory-unlink-denied',owner.token,source,target,{...off,sidecar:true},500);assert.equal(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','process.stdout.write(String(require("fs").lstatSync(process.argv[1]).isDirectory()))',copiedPath],{encoding:'utf8'}),'true');}
 finally{execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','const fs=require("fs");const p=process.argv[1];if(fs.existsSync(p)){if(fs.lstatSync(p).isDirectory())fs.rmdirSync(p);else fs.unlinkSync(p);}fs.renameSync(process.argv[2],p);',copiedPath,directoryHold]);}
 // 精确隐藏本次源 XMP，验证原非原子顺序：前序关系/收藏已提交，旧目标 XMP 已删，任务不入队。
 const failureAlbum=(await request('failure-source-album','POST','/api/albums',201,{albumName:runID+' failure',assetIds:[source.id]},owner.token)).body;await request('source-not-favorite','PUT','/api/assets/'+source.id,200,{isFavorite:false},owner.token);const beforeFailure=assetState(target.id);holdSource(sourcePath);try{await copy('missing-sidecar-copy-partial-failure',owner.token,source,target,{...off,albums:true,favorite:true,sidecar:true},500);}finally{holdSource(sourcePath,true);}const afterFailure=assetState(target.id);assert(afterFailure.albums.includes(failureAlbum.id));assert.equal(afterFailure.favorite,false);assert.equal(afterFailure.sidecar.path,copiedPath);assert(!fileExists(copiedPath));assert.equal(afterFailure.task.generation,beforeFailure.task.generation);observations.push({label:'partial-copy-failure',albumCommitted:true,favoriteCommitted:true,previousTargetSidecarRemoved:true,taskNotQueued:true,sourceRestored:true});
 for(const row of media)assert.deepEqual(fileBytes(row.originalPath),row.bytes);
 // OAuth ID 只有测试 SQL 夹具，解绑操作及权限验证均走公开 HTTP；已有合成管理员关联单独保留。
 for(const row of JSON.parse(sql('BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object(\'id\',id,\'oauthId\',"oauthId")),\'[]\'::json) FROM "user"; COMMIT;')))if(!users.some(user=>user.id===row.id))preservedOAuth.set(row.id,row.oauthId);
 for(const user of users)oauthFixture(user.id,runID+'-'+user.id);await request('soft-delete-oauth-fixture','DELETE','/api/admin/users/'+deleted.id,200,{force:false},adminToken);
 const beforeOAuth=Number(sql(`SELECT count(*) FROM "user" WHERE id IN (${users.map(u=>uuid(u.id)).join(',')}) AND "oauthId" IS NOT NULL;`));assert.equal(beforeOAuth,3);await request('unlink-anonymous','POST','/api/admin/auth/unlink-all',401);await request('unlink-ordinary','POST','/api/admin/auth/unlink-all',403,undefined,owner.token);
 const ordinaryAdminKey=(await request('ordinary-admin-unlink-key','POST','/api/api-keys',201,{name:runID+' ordinary admin',permissions:['adminAuth.unlinkAll']},owner.token)).body;await request('unlink-ordinary-admin-key-denied','POST','/api/admin/auth/unlink-all',403,undefined,undefined,{'x-api-key':ordinaryAdminKey.secret});const adminWrong=(await request('admin-wrong-key','POST','/api/api-keys',201,{name:runID+' wrong',permissions:['adminUser.read']},adminToken)).body;adminKeys.push(adminWrong.id);await request('unlink-admin-wrong-scope','POST','/api/admin/auth/unlink-all',403,undefined,undefined,{'x-api-key':adminWrong.secret});assert.equal(Number(sql(`SELECT count(*) FROM "user" WHERE id IN (${users.map(u=>uuid(u.id)).join(',')}) AND "oauthId" IS NOT NULL;`)),3);
 const adminUnlink=(await request('admin-unlink-key','POST','/api/api-keys',201,{name:runID+' unlink',permissions:['adminAuth.unlinkAll']},adminToken)).body;adminKeys.push(adminUnlink.id);const sessionCount=sql(`SELECT count(*) FROM session WHERE "userId"=${uuid(owner.id)};`);await request('unlink-admin-exact-key','POST','/api/admin/auth/unlink-all',204,undefined,undefined,{'x-api-key':adminUnlink.secret});assert.equal(sql('SELECT count(*) FROM "user" WHERE "oauthId" IS NOT NULL;'),'0');assert.equal(sql(`SELECT count(*) FROM session WHERE "userId"=${uuid(owner.id)};`),sessionCount);await request('session-survives-unlink','GET','/api/users/me',200,undefined,owner.token);await copy('copy-key-survives-unlink',undefined,noSidecar,target,off,204,{'x-api-key':copyKey.secret});await request('unlink-repeat-admin-session','POST','/api/admin/auth/unlink-all',204,undefined,adminToken);await request('restore-deleted-oauth-fixture','POST','/api/admin/users/'+deleted.id+'/restore',200,undefined,adminToken);
 observations.push({label:'global-oauth-unlink',linkedFixtures:3,softDeletedFixtureCleared:true,sessionCountPreserved:true,sessionAndAPIKeyRemainValid:true});
 protocolEvidence.push({realHTTPMedia:7,fiveCopyFlags:true,actualSidecarBytesAndPermissions:true,originalWorkerMetadataRefresh:true,mergeAndSameStackOriginalBehavior:true,exactPartialFailureBoundary:true,allOriginalBytesUnchanged:true,actualGlobalOAuthUnlink:true});
}catch(error){failure={message:error.message};}
finally{
 try{if(heldSource)holdSource(heldSource,true);for(const [id,value]of preservedOAuth){const expression=value===null?'NULL':`convert_from(decode('${Buffer.from(value).toString('hex')}','hex'),'UTF8')`;sql(`UPDATE "user" SET "oauthId"=${expression} WHERE id=${uuid(id)};`);}for(const id of adminKeys)await request('cleanup-admin-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor('Original worker user cleanup timed out',()=>sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id=${uuid(user.id)}; COMMIT;`)==='0',30000);}if(users.length){const ids=users.map(user=>uuid(user.id)).join(',');assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM api_key WHERE "userId" IN (${ids});`),'0');}for(const row of media)assert(!fileExists(row.originalPath));for(const path of sidecars)assert(!fileExists(path));for(const row of media)assert(!fileExists(row.originalPath+'.xmp'));cleanup={remainingUsers:0,remainingAssets:0,remainingKeys:0,remainingCapturedFiles:0,baselineOAuthRestored:true};
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 writeFileSync(resolve(output,'observations.json'),JSON.stringify(observations,null,2));const summary={kind:'asset_copy_admin_unlink_http_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(row=>row.result==='passed').length,failed:records.filter(row=>row.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Five copy flags, real sidecar/metadata worker, original same-stack and partial I/O failure behavior plus global OAuth unlink; full OIDC, external paths, concurrency and broader faults remain open',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
