/** 通过独立 HTTP 客户端验证会话增量同步、检查点与原删除审计；只接受归属明确的隔离栈。 */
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
const runID=`sync1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let cleanup;let adminToken;

/** redact 递归隐藏 value 中的会话和密钥字符串，保留正文结构供独立评审；布尔密码状态保留。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|pinCode|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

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


const assets=[];const protocolEvidence=[];const fixtureAssets=[];const fixtureLibraries=[];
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

/** settled 等待数据库提交早于原 now()-1ms 窗口边界，不伪造同步游标或任务完成。 */
async function settled(){await new Promise(resolve=>setTimeout(resolve,5));}
/** assertIDs 精确检查 frames 中 kind 的 field 集合，保持重复、漏项和跨用户项均可观察。 */
function assertIDs(frames,kind,ids,field='id'){assert.deepEqual(frames.filter(f=>f.type===kind).map(f=>f.data[field]).sort(),[...ids].sort());}
/** withoutComplete 去掉每次窗口独立生成的完成帧，保留业务帧、顺序和完整确认以检查重放。 */
function withoutComplete(frames){return frames.filter(f=>f.type!=='SyncCompleteV1');}
/** stream 逐块读取 token 会话的 body 请求，严格解析 JSONL/头/终态；不把 Cookie、PIN 或 Token 写入证据。 */
async function stream(label,body,token){
 const response=await fetch(base+'/api/sync/stream',{method:'POST',headers:{Authorization:`Bearer ${token}`,'content-type':'application/json'},body:JSON.stringify(body),signal:AbortSignal.timeout(20000)});const frames=[];let buffered='';const decoder=new TextDecoder();let bytes=0;
 for await(const chunk of response.body){bytes+=chunk.length;buffered+=decoder.decode(chunk,{stream:true});let end;while((end=buffered.indexOf('\n'))>=0){const line=buffered.slice(0,end);buffered=buffered.slice(end+1);if(line)frames.push(JSON.parse(line));}}
 buffered+=decoder.decode();if(buffered)frames.push(JSON.parse(buffered));
 const record={label,method:'POST',path:'/api/sync/stream',status:response.status,expectedStatus:200,result:response.status===200?'passed':'failed',bytes,contentType:response.headers.get('content-type'),cacheControl:response.headers.get('cache-control'),frames:redact(frames)};records.push(record);writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,200,JSON.stringify(frames));assert.match(record.contentType,/^application\/jsonlines\+json/);assert.equal(record.cacheControl,'no-transform');assert(frames.length>0);assert(['SyncCompleteV1','SyncResetV1'].includes(frames.at(-1).type));for(const frame of frames){assert.equal(typeof frame.ack,'string');assert(frame.ack.startsWith(frame.type+'|'));assert.equal(typeof frame.data,'object');}return frames;
}
try{
 const adminCredentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const registration={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,registration,adminToken)).body;users.push({id:user.id});actors.push({...((await request('login-'+suffix,'POST','/api/auth/login',201,registration)).body),id:user.id,credentials:registration});}const [a,b]=actors;
 const secondSession=(await request('sync-second-session','POST','/api/auth/login',201,a.credentials)).body;
 const sessionID=(await request('sync-session-id','GET','/api/sessions',200,undefined,a.accessToken)).body.find(s=>s.current).id;
 const media=[];for(const [name,actor,visibility] of [['first',a,'timeline'],['locked',a,'locked'],['trashed',a,'timeline'],['other',b,'timeline']]){const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="#2171b5"/><desc>${runID}-${name}</desc></svg>`);const result=await upload('sync-upload-'+name,actor.accessToken,bytes,name+'.svg',201,{visibility});assets.push(result.id);await metadata(result.id,actor.id);media.push({id:result.id,owner:actor.id,bytes,name});}const [first,locked,trashed,other]=media;
 const deadline=Date.now()+30000;const thumbnails=media.filter(m=>m.id!==locked.id).map(m=>uuid(m.id));while(Number(sql(`SELECT count(*) FROM asset_file WHERE "assetId" IN (${thumbnails.join(',')}) AND type='thumbnail' AND NOT "isEdited";`))!==thumbnails.length){assert(Date.now()<deadline,'Thumbnail generation did not finish');await new Promise(resolve=>setTimeout(resolve,200));}
 await request('sync-soft-delete','DELETE','/api/assets',204,{ids:[trashed.id]},a.accessToken);await settled();
 const types=['AssetExifsV1','AssetsV2'];const ownIDs=[first.id,locked.id,trashed.id];
 assert.deepEqual((await request('sync-acks-initial','GET','/api/sync/ack',200,undefined,a.accessToken)).body,[]);
 const snapshot=await stream('sync-initial',{types},a.accessToken);assertIDs(snapshot,'AssetV2',ownIDs);assertIDs(snapshot,'AssetExifV1',ownIDs,'assetId');assert.equal(snapshot.at(-1).type,'SyncCompleteV1');assert.equal(snapshot.findIndex(f=>f.type==='AssetExifV1'),ownIDs.length);assert(snapshot.filter(f=>f.type==='AssetV2').every(f=>f.data.ownerId===a.id));
 const normal=snapshot.find(f=>f.type==='AssetV2'&&f.data.id===first.id).data;assert.deepEqual(Object.keys(normal).sort(),['id','ownerId','originalFileName','thumbhash','checksum','fileCreatedAt','fileModifiedAt','createdAt','localDateTime','duration','type','deletedAt','isFavorite','visibility','livePhotoVideoId','stackId','libraryId','width','height','isEdited'].sort());assert.equal(normal.checksum,createHash('sha1').update(first.bytes).digest('base64'));assert.equal(normal.fileCreatedAt,'1970-01-02T12:00:00.000Z');assert.equal(normal.duration,null);assert.equal(snapshot.find(f=>f.type==='AssetV2'&&f.data.id===locked.id).data.visibility,'locked');assert.equal(snapshot.find(f=>f.type==='AssetV2'&&f.data.id===trashed.id).data.deletedAt!==null,true);assert(!snapshot.some(f=>f.type==='AssetDeleteV1'));
 for(const frame of snapshot.filter(f=>f.type==='AssetV2'||f.type==='AssetExifV1')){const table=frame.type==='AssetV2'?'asset':'asset_exif';const idField=frame.type==='AssetV2'?'id':'assetId';const assetID=frame.data[idField];assert.equal(frame.ack.split('|')[1],sql(`SELECT "updateId" FROM ${table} WHERE "${idField}"=${uuid(assetID)};`));}assert.match(snapshot.at(-1).ack,/^SyncCompleteV1\|[a-f0-9]{8}-[a-f0-9]{4}-7[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);
 const initialExif=snapshot.find(f=>f.type==='AssetExifV1'&&f.data.assetId===first.id).data;assert.equal(initialExif.dateTimeOriginal,'1970-01-02T12:00:00.000Z');assert.equal(initialExif.fileSizeInByte,first.bytes.length);assert(Object.hasOwn(initialExif,'profileDescription'));assert(Object.hasOwn(initialExif,'fps'));
 assert.deepEqual((await request('sync-no-auto-ack','GET','/api/sync/ack',200,undefined,a.accessToken)).body,[]);
 const replay=await stream('sync-unacked-replay',{types},a.accessToken);assert.deepEqual(withoutComplete(replay),withoutComplete(snapshot));assertIDs(await stream('sync-other-owner',{types},b.accessToken),'AssetV2',[other.id]);
 const auth=await stream('sync-auth-versions',{types:['AuthUsersV2','AuthUsersV1']},a.accessToken);assert.deepEqual(auth.map(f=>f.type),['AuthUserV1','AuthUserV2','SyncCompleteV1']);assert.equal(auth[0].data.id,a.id);assert.equal(auth[0].data.oauthId,'');assert.equal(auth[1].data.oauthId,null);assert.equal(auth[1].data.avatarColor,null);assert(!Object.hasOwn(auth[1].data,'password'));
 await request('sync-pin-set','POST','/api/auth/pin-code',204,{pinCode:'123456'},a.accessToken);await settled();const privateUser=await stream('sync-auth-pin',{types:['AuthUsersV2']},a.accessToken);assert(privateUser[0].data.pinCode===sql(`SELECT "pinCode" FROM "user" WHERE id=${uuid(a.id)};`),'PIN hash does not match stored value');assert.notEqual(privateUser[0].data.pinCode,'123456');
 const publicUsers=await stream('sync-public-users',{types:['UsersV1']},a.accessToken);assert(publicUsers.some(f=>f.type==='UserV1'&&f.data.id===b.id));for(const frame of publicUsers.filter(f=>f.type==='UserV1')){assert(!Object.hasOwn(frame.data,'pinCode'));assert(!Object.hasOwn(frame.data,'quotaUsageInBytes'));assert(!Object.hasOwn(frame.data,'password'));}
 await request('sync-ack-initial','POST','/api/sync/ack',204,{acks:snapshot.map(f=>f.ack)},a.accessToken);const saved=(await request('sync-ack-read','GET','/api/sync/ack',200,undefined,a.accessToken)).body;assert.deepEqual(new Set(saved.map(r=>r.type)),new Set(['AssetV2','AssetExifV1','SyncCompleteV1']));await request('sync-ack-repeat','POST','/api/sync/ack',204,{acks:snapshot.map(f=>f.ack)},a.accessToken);assert.deepEqual((await request('sync-ack-repeat-read','GET','/api/sync/ack',200,undefined,a.accessToken)).body,saved);
 assert.deepEqual((await request('sync-second-session-isolation','GET','/api/sync/ack',200,undefined,secondSession.accessToken)).body,[]);assert.deepEqual((await request('sync-other-ack-isolation','GET','/api/sync/ack',200,undefined,b.accessToken)).body,[]);assert.equal((await stream('sync-no-changes',{types},a.accessToken)).length,1);
 await request('sync-invalid-ack-atomic','POST','/api/sync/ack',400,{acks:['AssetV2|invalid','invalid|no']},a.accessToken);assert.deepEqual((await request('sync-invalid-ack-unchanged','GET','/api/sync/ack',200,undefined,a.accessToken)).body,saved);
 // 仅调整本轮资产的真实字段，触发原 updateId；资产修改 HTTP 尚未实现，不能计为其验收。
 sql(`UPDATE asset SET "isFavorite"=true WHERE id=${uuid(first.id)} AND "ownerId"=${uuid(a.id)};UPDATE asset_exif SET description='sync <fixture> 成都',"dateTimeOriginal"='1970-01-02T12:00:00.123456Z' WHERE "assetId"=${uuid(first.id)};`);await settled();
 const delta=await stream('sync-incremental',{types},a.accessToken);assertIDs(delta,'AssetV2',[first.id]);assertIDs(delta,'AssetExifV1',[first.id],'assetId');assert.equal(delta.find(f=>f.type==='AssetV2').data.isFavorite,true);assert.equal(delta.find(f=>f.type==='AssetExifV1').data.description,'sync <fixture> 成都');assert.equal(delta.find(f=>f.type==='AssetExifV1').data.dateTimeOriginal,'1970-01-02T12:00:00.123Z');assert.deepEqual(withoutComplete(await stream('sync-unacked-delta',{types},a.accessToken)),withoutComplete(delta));await request('sync-ack-delta','POST','/api/sync/ack',204,{acks:delta.map(f=>f.ack)},a.accessToken);assert.equal((await stream('sync-delta-acknowledged',{types},a.accessToken)).length,1);
 // Fork 指纹选择必须保留 offline/在线和空 bytea 的区别；这些仅是本轮元数据夹具。
 const clientHash=createHash('sha1').update('client-'+runID).digest('hex');const libraryID=randomUUID();fixtureLibraries.push({id:libraryID,owner:a.id});sql(`INSERT INTO library (id,name,"ownerId","importPaths","exclusionPatterns") VALUES (${uuid(libraryID)},'sync-fixture',${uuid(a.id)},'{}','{}');UPDATE asset SET "libraryId"=${uuid(libraryID)},"contentChecksum"=decode('${clientHash}','hex') WHERE id=${uuid(first.id)};`);await settled();const representative=await stream('sync-client-checksum',{types:['AssetsV2']},a.accessToken);assert.equal(representative.find(f=>f.type==='AssetV2').data.checksum,Buffer.from(clientHash,'hex').toString('base64'));
 sql(`UPDATE asset SET "isOffline"=true WHERE id=${uuid(first.id)};`);await settled();const offline=await stream('sync-offline-original-checksum',{types:['AssetsV2']},a.accessToken);assert.equal(offline.find(f=>f.type==='AssetV2').data.checksum,createHash('sha1').update(first.bytes).digest('base64'));
 sql(`UPDATE asset SET "isOffline"=false,"contentChecksum"=decode('','hex') WHERE id=${uuid(first.id)};`);await settled();const emptyChecksum=await stream('sync-empty-client-checksum',{types:['AssetsV2']},a.accessToken);assert.equal(emptyChecksum.find(f=>f.type==='AssetV2').data.checksum,'');sql(`UPDATE asset SET "libraryId"=NULL,"contentChecksum"=NULL WHERE id=${uuid(first.id)};`);
 const original=sql(`SELECT "originalPath" FROM asset WHERE id=${uuid(first.id)};`);await request('sync-force-delete','DELETE','/api/assets',204,{ids:[first.id],force:true},a.accessToken);const deletedDeadline=Date.now()+30000;while(sql(`SELECT count(*) FROM asset WHERE id=${uuid(first.id)};`)!=='0'){assert(Date.now()<deletedDeadline,'Worker did not permanently delete fixture');await new Promise(resolve=>setTimeout(resolve,200));}assert(original.startsWith('/data/'));await settled();
 const deletion=await stream('sync-permanent-delete-audit',{types},a.accessToken);assert.deepEqual(deletion.filter(f=>f.type==='AssetDeleteV1').map(f=>f.data.assetId),[first.id]);assert(!deletion.some(f=>f.type==='AssetV2'||f.type==='AssetExifV1'));await request('sync-delete-ack','POST','/api/sync/ack',204,{acks:deletion.map(f=>f.ack)},a.accessToken);assert.equal((await stream('sync-delete-acknowledged',{types},a.accessToken)).length,1);assert(!(await stream('sync-no-foreign-audit',{types},b.accessToken)).some(f=>f.type==='AssetDeleteV1'&&f.data.assetId===first.id));
 await request('sync-mark-pending','PUT','/api/sessions/'+sessionID,200,{isPendingSyncReset:true},a.accessToken);const reset=await stream('sync-pending-reset',{types},a.accessToken);assert.deepEqual(reset,[{type:'SyncResetV1',data:{},ack:'SyncResetV1|reset'}]);assert.deepEqual(await stream('sync-pending-repeat',{types:[]},a.accessToken),reset);await request('sync-reset-short-circuit','POST','/api/sync/ack',204,{acks:['SyncResetV1|reset','invalid|ignored']},a.accessToken);assert.deepEqual((await request('sync-reset-clears-ack','GET','/api/sync/ack',200,undefined,a.accessToken)).body,[]);assert.equal(sql(`SELECT "isPendingSyncReset" FROM session WHERE id=${uuid(sessionID)};`),'f');assertIDs(await stream('sync-after-reset',{types},a.accessToken),'AssetV2',[locked.id,trashed.id]);
 await request('sync-save-expired','POST','/api/sync/ack',204,{acks:['SyncCompleteV1|00000000-0000-7000-8000-000000000001']},a.accessToken);assert.deepEqual(await stream('sync-expired-checkpoint',{types:[]},a.accessToken),reset);assert((await request('sync-expired-does-not-auto-clear','GET','/api/sync/ack',200,undefined,a.accessToken)).body.some(r=>r.type==='SyncCompleteV1'));assertIDs(await stream('sync-explicit-reset',{types,reset:true},a.accessToken),'AssetV2',[locked.id,trashed.id]);
 await request('sync-last-ack-wins','POST','/api/sync/ack',204,{acks:['AssetV2|first','AssetV2|last']},a.accessToken);assert.deepEqual((await request('sync-last-ack-read','GET','/api/sync/ack',200,undefined,a.accessToken)).body,[{type:'AssetV2',ack:'AssetV2|last'}]);await request('sync-delete-one','DELETE','/api/sync/ack',204,{types:['AssetV2']},a.accessToken);assert.deepEqual((await request('sync-delete-one-read','GET','/api/sync/ack',200,undefined,a.accessToken)).body,[]);
 for(const body of [{types:['invalid']},{types:null},{types:[null]},{reset:true},{types:[],reset:null}])await request('sync-invalid-stream-'+records.length,'POST','/api/sync/stream',400,body,a.accessToken);
 for(const body of [{},{acks:null},{acks:[null]},{acks:Array(1001).fill('AssetV2|a')}])await request('sync-invalid-acks-'+records.length,'POST','/api/sync/ack',400,body,a.accessToken);await request('sync-empty-acks-original-failure','POST','/api/sync/ack',500,{acks:[]},a.accessToken);await request('sync-empty-delete-original-failure','DELETE','/api/sync/ack',500,{types:[]},a.accessToken);await request('sync-null-delete','DELETE','/api/sync/ack',400,{types:null},a.accessToken);
 for(const type of ['AssetsV1','PartnerAssetsV1','AlbumAssetsV1','AssetFacesV1']){const result=(await request('sync-deprecated-'+type,'POST','/api/sync/stream',400,{types:[type]},a.accessToken)).body;assert.match(result.message,/deprecated/);}
 const key=(await request('sync-api-key','POST','/api/api-keys',201,{permissions:['all']},a.accessToken)).body;for(const [method,path,body]of [['GET','/api/sync/ack',undefined],['POST','/api/sync/ack',{acks:['AssetV2|a']}],['DELETE','/api/sync/ack',{}],['POST','/api/sync/stream',{types:[]}]]){const result=(await request('sync-key-session-required',method,path,403,body,undefined,{'x-api-key':key.secret})).body;assert.equal(result.message,'Sync endpoints cannot be used with API keys');}await request('sync-key-invalid-before-session','POST','/api/sync/stream',400,{types:['invalid']},undefined,{'x-api-key':key.secret});await request('sync-anonymous','GET','/api/sync/ack',401);
 // 大于单批大小的资产行只用来测试流式分页，不建立或伪造媒体文件/任务完成。
 for(let i=0;i<260;i++){fixtureAssets.push({id:randomUUID(),owner:a.id});}const values=fixtureAssets.map((f,i)=>`(${uuid(f.id)},${uuid(a.id)},'IMAGE','/data/upload/${a.id}/sync-fixture1970/${f.id}.svg','${f.id}.svg','1970-01-02T12:00:00Z','1970-01-02T12:00:00Z','1970-01-02T12:00:00Z',decode('${createHash('sha1').update(runID+'-'+i).digest('hex')}','hex'),'sha1','timeline')`).join(',');sql(`INSERT INTO asset (id,"ownerId",type,"originalPath","originalFileName","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm",visibility) VALUES ${values};INSERT INTO asset_exif ("assetId","fileSizeInByte") SELECT id,0 FROM asset WHERE id IN (${fixtureAssets.map(f=>uuid(f.id)).join(',')}) AND "ownerId"=${uuid(a.id)};`);await settled();await request('sync-clear-for-batch','DELETE','/api/sync/ack',204,{},a.accessToken);
 const batch=await stream('sync-batch-boundary',{types},a.accessToken);const expected=[locked.id,trashed.id,...fixtureAssets.map(f=>f.id)];assertIDs(batch,'AssetV2',expected);assertIDs(batch,'AssetExifV1',expected,'assetId');const batchAssets=batch.filter(f=>f.type==='AssetV2'),batchExifs=batch.filter(f=>f.type==='AssetExifV1');assert.equal(new Set(batchAssets.map(f=>f.ack)).size,expected.length);assert(batchAssets.every((f,i)=>i===0||f.ack.split('|')[1]>batchAssets[i-1].ack.split('|')[1]));await request('sync-ack-mid-batch','POST','/api/sync/ack',204,{acks:[batchAssets[255].ack,batchExifs[255].ack,batch.at(-1).ack]},a.accessToken);const resumed=await stream('sync-resume-mid-batch',{types},a.accessToken);assertIDs(resumed,'AssetV2',batchAssets.slice(256).map(f=>f.data.id));assertIDs(resumed,'AssetExifV1',batchExifs.slice(256).map(f=>f.data.assetId),'assetId');await request('sync-ack-batch-complete','POST','/api/sync/ack',204,{acks:resumed.map(f=>f.ack)},a.accessToken);assert.equal((await stream('sync-batch-no-duplicates',{types},a.accessToken)).length,1);
 await request('sync-clear-for-cancel','DELETE','/api/sync/ack',204,{},a.accessToken);const abort=new AbortController();const cancelled=await fetch(base+'/api/sync/stream',{method:'POST',headers:{Authorization:`Bearer ${a.accessToken}`,'content-type':'application/json'},body:JSON.stringify({types}),signal:abort.signal});assert.equal(cancelled.status,200);const reader=cancelled.body.getReader();assert((await reader.read()).value.length>0);abort.abort();await reader.cancel().catch(()=>{});await request('sync-after-client-cancel','GET','/api/server/ping',200);assert.deepEqual((await request('sync-cancel-no-ack-advanced','GET','/api/sync/ack',200,undefined,a.accessToken)).body,[]);
 protocolEvidence.push({kind:'Session-scoped acknowledgements and owned AssetsV2/EXIF/auth/public-user JSONL subset',httpCreatedMedia:media.length,sqlBatchFixtures:fixtureAssets.length,ownedAssetFramesAtBatch:expected.length,resumeAfterAcknowledgedFrames:256,remainingPerType:expected.length-256,noAutoAcknowledgement:true,hardDeletionFromOriginalWorkerAudit:true,softDeletionRemainsAsset:true,lockedOwnAssetWithoutPIN:'original sync behavior retained; other users excluded',cancelObservation:'Client cancelled after first read; subsequent ping works and no acknowledgements advanced; sustained backpressure/heap not measured',fixtures:'SQL only modifies fresh test rows and creates exact no-file batch rows; asset mutation API not accepted'});
}catch(error){failure={message:error.message};}
finally{
 try{
  for(const library of fixtureLibraries)sql(`UPDATE asset SET "libraryId"=NULL,"contentChecksum"=NULL,"isOffline"=false WHERE "libraryId"=${uuid(library.id)} AND "ownerId"=${uuid(library.owner)};DELETE FROM library WHERE id=${uuid(library.id)} AND "ownerId"=${uuid(library.owner)};`);
  if(fixtureAssets.length)sql(`DELETE FROM asset WHERE id IN (${fixtureAssets.map(f=>uuid(f.id)).join(',')}) AND "ownerId" IN (${users.map(u=>uuid(u.id)).join(',')});`);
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
 const summary={kind:'partial_sync_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Owned asset/exif/auth/public-user/checkpoint subset only; partner/album/backfill/other entities, live concurrency, sustained backpressure and failures unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
