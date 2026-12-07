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
const runID=`syncties1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 const record={label,method:'POST',path:'/api/sync/stream',status:response.status,expectedStatus:200,result:response.status===200?'passed':'failed',bytes,contentType:response.headers.get('content-type'),cacheControl:response.headers.get('cache-control'),frames:redact(frames)};records.push(record);writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,200,JSON.stringify(frames));assert.match(record.contentType,/^application\/jsonlines\+json/);assert.equal(record.cacheControl,'no-transform');assert(frames.length>0);assert(['SyncCompleteV1','SyncResetV1'].includes(frames.at(-1).type));for(const frame of frames){assert(!Object.keys(frame.data).some(key=>key.toLowerCase().startsWith('_sync')),'Internal paging key leaked');assert.equal(typeof frame.ack,'string');assert(frame.type==='SyncAckV1'||frame.ack.startsWith(frame.type+'|'));assert.equal(typeof frame.data,'object');}return frames;
}const ownedAlbums=[];const groups=[];
try{
 const admin=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,admin)).body.accessToken;
 const credentials={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:'sync-ties-1970',shouldChangePassword:false};const actor=(await request('create-owner','POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:actor.id});groups.push(actor.clusterGroupId);const token=(await request('login-owner','POST','/api/auth/login',201,credentials)).body.accessToken;
 for(let i=0;i<2;i++){const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><rect width="96" height="64" fill="#2171b5"/><desc>unimich-sync-ties-1970-${i}</desc></svg>`);const asset=await upload('upload-'+i,token,bytes,'ties-'+i+'.svg',201);assets.push(asset.id);await metadata(asset.id,actor.id);}
 for(let i=0;i<260;i++)ownedAlbums.push(randomUUID());
 sql(`BEGIN;INSERT INTO album(id,"albumName") VALUES ${ownedAlbums.map(id=>`(${uuid(id)},'sync-ties-1970')`).join(',')};INSERT INTO album_user("albumId","userId",role) VALUES ${ownedAlbums.map(id=>`(${uuid(id)},${uuid(actor.id)},'owner')`).join(',')};INSERT INTO album_asset("albumId","assetId") VALUES ${ownedAlbums.flatMap(id=>assets.map(asset=>`(${uuid(id)},${uuid(asset)})`)).join(',')};COMMIT;`);await settled();
 const types=['AlbumAssetsV2','AlbumAssetExifsV1'];const first=await stream('initial-shared-creates',{types},token);for(const [entity,field]of[['AlbumAssetCreateV2','id'],['AlbumAssetExifCreateV1','assetId']]){for(const id of assets)assert.equal(first.filter(f=>f.type===entity&&f.data[field]===id).length,260,'Missing initial relation creates '+entity);}
 await request('ack-initial','POST','/api/sync/ack',204,{acks:[...new Map(first.map(f=>[f.ack.split('|')[0],f.ack])).values()]},token);assert.deepEqual((await stream('initial-acknowledged',{types},token)).map(f=>f.type),['SyncCompleteV1']);
 for(let i=0;i<assets.length;i++){sql(`UPDATE asset SET "originalFileName"='tied-delta-${i}.svg' WHERE id=${uuid(assets[i])} AND "ownerId"=${uuid(actor.id)};UPDATE asset_exif SET description='tied-delta-${i}' WHERE "assetId"=${uuid(assets[i])};`);await settled();}
 const delta=await stream('shared-update-page-boundary',{types},token);for(const frame of [...new Map(delta.filter(f=>f.type==='AlbumAssetUpdateV2'||f.type==='AlbumAssetExifUpdateV1').map(f=>[f.ack,f])).values()]){const field=frame.type==='AlbumAssetUpdateV2'?'id':'assetId',table=frame.type==='AlbumAssetUpdateV2'?'asset':'asset_exif';assert.equal(frame.ack.split('|')[1],sql(`SELECT \"updateId\" FROM ${table} WHERE \"${field}\"=${uuid(frame.data[field])};`));}const counts={};for(const [entity,field]of[['AlbumAssetUpdateV2','id'],['AlbumAssetExifUpdateV1','assetId']]){counts[entity]=assets.map(id=>delta.filter(f=>f.type===entity&&f.data[field]===id).length);}writeFileSync(resolve(output,'page-counts.json'),JSON.stringify(counts,null,2));for(const values of Object.values(counts))assert.deepEqual(values,[260,260],'Shared-asset update lost duplicate relation rows');
 for(const [entity,field]of[['AlbumAssetUpdateV2','id'],['AlbumAssetExifUpdateV1','assetId']])for(const id of assets){const rows=delta.filter(f=>f.type===entity&&f.data[field]===id);assert.equal(new Set(rows.map(f=>f.ack)).size,1,'Same asset must retain same original cursor for all relations');assert(rows.every(row=>JSON.stringify(row.data)===JSON.stringify(rows[0].data)));}
 await request('ack-delta','POST','/api/sync/ack',204,{acks:[...new Map(delta.map(f=>[f.ack.split('|')[0],f.ack])).values()]},token);assert.deepEqual((await stream('delta-acknowledged',{types},token)).map(f=>f.type),['SyncCompleteV1']);
 // 客户端只确认一个资产的更新时，原ACK语义跳过它的全部关联，第二个资产仍完整重放。
 await request('reset-update-acks','DELETE','/api/sync/ack',204,{types:['AlbumAssetUpdateV2','AlbumAssetExifUpdateV1']},token);const missingUpdateAck=await stream('updates-without-update-ack',{types},token);for(const [entity,field]of[['AlbumAssetUpdateV2','id'],['AlbumAssetExifUpdateV1','assetId']])for(const id of assets)assert.equal(missingUpdateAck.filter(f=>f.type===entity&&f.data[field]===id).length,260,'Missing rows without update ACK');const firstAssetAcks=['AlbumAssetUpdateV2','AlbumAssetExifUpdateV1'].map(type=>delta.find(f=>f.type===type&&(f.data.id??f.data.assetId)===assets[0]).ack);await request('ack-one-asset','POST','/api/sync/ack',204,{acks:firstAssetAcks},token);
 const resumed=await stream('resume-at-asset-ack',{types},token);for(const [entity,field]of[['AlbumAssetUpdateV2','id'],['AlbumAssetExifUpdateV1','assetId']]){assert.equal(resumed.filter(f=>f.type===entity&&f.data[field]===assets[0]).length,0);assert.equal(resumed.filter(f=>f.type===entity&&f.data[field]===assets[1]).length,260);}
 protocolEvidence.push({albums:260,ownedRealUploads:2,initialCreateFrames:1040,updateFrames:1040,rowsPerAssetPerType:260,cursorSharedAcrossRelations:true,noUpdateAckPagination:true,clientAssetAckSkipsAllItsRelations:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{
  if(ownedAlbums.length)sql(`DELETE FROM album WHERE id IN(${ownedAlbums.map(uuid).join(',')});`);
  for(const user of users)await request('cleanup-owner','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);
  if(users.length){const ids=users.map(u=>uuid(u.id)).join(','),deadline=Date.now()+40000;while(sql(`SELECT count(*) FROM "user" WHERE id IN(${ids});`)!=='0'){assert(Date.now()<deadline,'Worker cleanup timeout');await new Promise(resolve=>setTimeout(resolve,200));}assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN(${ids});`),'0');for(const user of users){assert.equal(execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -d "$1" || find "$1" -type f','verify','/data/upload/'+user.id],{encoding:'utf8'}).trim(),'');}}
  if(groups.length){sql(`DELETE FROM cluster_group g WHERE id IN(${groups.map(uuid).join(',')}) AND NOT EXISTS(SELECT 1 FROM "user" u WHERE u."clusterGroupId"=g.id) AND NOT EXISTS(SELECT 1 FROM person_group p WHERE p."clusterGroupId"=g.id);`);assert.equal(sql(`SELECT count(*) FROM cluster_group WHERE id IN(${groups.map(uuid).join(',')});`),'0');}
  cleanup={remainingUsers:0,remainingAssets:0,remainingAlbums:0,remainingGroups:0,remainingOriginalFiles:0};
 }catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 const summary={kind:'sync_shared_asset_tied_page_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Two real owned assets in 260 shared albums, original duplicate relation update/EXIF rows across native page boundary; concurrency/fault behavior unverified',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
