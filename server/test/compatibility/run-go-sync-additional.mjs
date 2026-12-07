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
const runID=`syncall1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

/** settled 等待数据库提交早于原 now()-1ms 窗口边界，不伪造同步游标或任务完成。 */
async function settled(){await new Promise(resolve=>setTimeout(resolve,5));}
/** assertIDs 精确检查 frames 中 kind 的 field 集合，保持重复、漏项和跨用户项均可观察。 */
function assertIDs(frames,kind,ids,field='id'){assert.deepEqual(frames.filter(f=>f.type===kind).map(f=>f.data[field]).sort(),[...ids].sort());}
/** databaseProof 只读取本轮账号/资产/相簿关联的原始行，供事后独立验证随机时间及ACK；不读取user密码或系统配置。 */
function databaseProof(){
 const ids=users.map(v=>uuid(v.id)).join(','),assetIDs=fixtures.assets.map(uuid).join(','),albums=[fixtures.album,fixtures.lateAlbum].filter(Boolean).map(uuid).join(',');
 const conditions={asset:`id IN (${assetIDs})`,asset_exif:`"assetId" IN (${assetIDs})`,stack:`"ownerId" IN (${ids})`,album:`id IN (${albums})`,album_user:`"albumId" IN (${albums})`,album_asset:`"albumId" IN (${albums})`,memory:`"ownerId" IN (${ids})`,memory_asset:`"assetId" IN (${assetIDs})`,partner:`"sharedById" IN (${ids}) AND "sharedWithId" IN (${ids})`,person:`"ownerId" IN (${ids})`,asset_face:`"assetId" IN (${assetIDs})`,asset_ocr:`"assetId" IN (${assetIDs})`,user_metadata:`"userId" IN (${ids})`,asset_metadata:`"assetId" IN (${assetIDs})`,asset_edit:`"assetId" IN (${assetIDs})`,album_audit:`"userId" IN (${ids})`,album_user_audit:`"albumId" IN (${albums})`,album_asset_audit:`"albumId" IN (${albums})`,memory_audit:`"userId" IN (${ids})`,memory_asset_audit:`"assetId" IN (${assetIDs})`,partner_audit:`"sharedById" IN (${ids}) AND "sharedWithId" IN (${ids})`,person_audit:`"ownerId" IN (${ids})`,stack_audit:`"userId" IN (${ids})`,asset_face_audit:`"assetId" IN (${assetIDs})`,asset_ocr_audit:`"assetId" IN (${assetIDs})`,user_metadata_audit:`"userId" IN (${ids})`,asset_metadata_audit:`"assetId" IN (${assetIDs})`,asset_edit_audit:`"assetId" IN (${assetIDs})`};
 return JSON.parse(sql('BEGIN READ ONLY;SELECT jsonb_build_object('+Object.entries(conditions).map(([table,where])=>`'${table}',(SELECT COALESCE(jsonb_agg(to_jsonb(t)),'[]'::jsonb) FROM "${table}" t WHERE ${where})`).join(',')+');COMMIT;'));
}

/** stream 逐块读取 token 会话的 body 请求，严格解析 JSONL/头/终态；不把 Cookie、PIN 或 Token 写入证据。 */
async function stream(label,body,token){
 const startedAt=Date.now();const database=databaseProof();
 const response=await fetch(base+'/api/sync/stream',{method:'POST',headers:{Authorization:`Bearer ${token}`,'content-type':'application/json'},body:JSON.stringify(body),signal:AbortSignal.timeout(20000)});const frames=[];let buffered='';const decoder=new TextDecoder();let bytes=0;
 for await(const chunk of response.body){bytes+=chunk.length;buffered+=decoder.decode(chunk,{stream:true});let end;while((end=buffered.indexOf('\n'))>=0){const line=buffered.slice(0,end);buffered=buffered.slice(end+1);if(line)frames.push(JSON.parse(line));}}
 buffered+=decoder.decode();if(buffered)frames.push(JSON.parse(buffered));
 const record={label,database,startedAt,finishedAt:Date.now(),method:'POST',path:'/api/sync/stream',status:response.status,expectedStatus:200,result:response.status===200?'passed':'failed',bytes,contentType:response.headers.get('content-type'),cacheControl:response.headers.get('cache-control'),frames};records.push(record);writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,200,JSON.stringify(frames));assert.match(record.contentType,/^application\/jsonlines\+json/);assert.equal(record.cacheControl,'no-transform');assert(frames.length>0);assert(['SyncCompleteV1','SyncResetV1'].includes(frames.at(-1).type));for(const frame of frames){assert.equal(typeof frame.ack,'string');assert(frame.type==='SyncAckV1'||frame.ack.startsWith(frame.type+'|'));assert.equal(typeof frame.data,'object');}return frames;
}// 每类均建立非空的本轮数据；SQL只作为同步协议夹具，不声称相关写入API已经验收。
const types=['PartnersV1','StacksV1','PartnerAssetsV2','PartnerStacksV1','AlbumAssetsV2','AlbumsV1','AlbumsV2','AlbumUsersV1','AlbumToAssetsV1','AlbumAssetExifsV1','AssetOcrV1','PartnerAssetExifsV1','MemoriesV1','MemoriesV2','MemoryToAssetsV1','MemoryToAssetsV2','PeopleV1','AssetFacesV2','AssetFacesV3','UserMetadataV1','AssetMetadataV1','AssetEditsV1'];
const entities=['PartnerV1','StackV1','PartnerAssetV2','PartnerStackV1','AlbumAssetCreateV2','AlbumV1','AlbumV2','AlbumUserV1','AlbumToAssetV1','AlbumAssetExifCreateV1','AssetOcrV1','PartnerAssetExifV1','MemoryV1','MemoryV2','MemoryToAssetV1','MemoryToAssetV2','PersonV1','AssetFaceV2','AssetFaceV3','UserMetadataV1','AssetMetadataV1','AssetEditV1'];
const groups=[];const fixtures={};
try{
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const actors=[];for(const suffix of ['owner','partner','stranger']){const registration={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,registration,adminToken)).body;users.push({id:user.id});groups.push(sql(`SELECT "clusterGroupId" FROM "user" WHERE id=${uuid(user.id)};`));actors.push({...((await request('login-'+suffix,'POST','/api/auth/login',201,registration)).body),id:user.id,credentials:registration});}const [a,b,c]=actors;
 fixtures.actors=actors.map(v=>({id:v.id}));
 const media=[];for(const [i,actor] of actors.entries()){const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><rect width="96" height="64" fill="#2171b5"/><desc>unimich-sync-additional-1970-${i}</desc></svg>`);const result=await upload('upload-'+i,actor.accessToken,bytes,'sync-'+i+'.svg',201);assets.push(result.id);await metadata(result.id,actor.id);media.push(result.id);}const [own,partner,foreign]=media;fixtures.assets=media;
 const album=randomUUID(),memory=randomUUID(),customMemory=randomUUID(),person=randomUUID(),face=randomUUID(),ocr=randomUUID(),edit=randomUUID(),stack=randomUUID(),partnerStack=randomUUID();Object.assign(fixtures,{album,memory,customMemory,person,face,ocr,edit,stack,partnerStack});
 sql(`BEGIN;
 INSERT INTO partner ("sharedById","sharedWithId","inTimeline") VALUES (${uuid(b.id)},${uuid(a.id)},true);
 INSERT INTO stack (id,"primaryAssetId","ownerId") VALUES (${uuid(stack)},${uuid(own)},${uuid(a.id)}),(${uuid(partnerStack)},${uuid(partner)},${uuid(b.id)});
 UPDATE asset SET "stackId"=${uuid(stack)} WHERE id=${uuid(own)};UPDATE asset SET "stackId"=${uuid(partnerStack)},"isFavorite"=true WHERE id=${uuid(partner)};
 INSERT INTO album (id,"albumName",description) VALUES (${uuid(album)},'sync <1970>',NULL);
 INSERT INTO album_user ("albumId","userId",role) VALUES (${uuid(album)},${uuid(b.id)},'owner');SELECT pg_sleep(0.003);INSERT INTO album_user ("albumId","userId",role) VALUES (${uuid(album)},${uuid(a.id)},'editor');
 INSERT INTO album_asset ("albumId","assetId") VALUES (${uuid(album)},${uuid(partner)});
 INSERT INTO memory (id,"ownerId",type,data,"memoryAt") VALUES (${uuid(memory)},${uuid(a.id)},'on_this_day','{"year":1970}','1970-01-02T12:00:00Z');SELECT pg_sleep(0.003);INSERT INTO memory (id,"ownerId",type,data,"memoryAt") VALUES (${uuid(customMemory)},${uuid(a.id)},'custom','{"text":"fixture"}','1970-01-02T12:00:00Z');
 INSERT INTO memory_asset ("memoriesId","assetId") VALUES (${uuid(memory)},${uuid(own)});SELECT pg_sleep(0.003);INSERT INTO memory_asset ("memoriesId","assetId") VALUES (${uuid(customMemory)},${uuid(own)});
 INSERT INTO person_group (id,"clusterGroupId") VALUES (${uuid(person)},${uuid(groups[0])});
 INSERT INTO person ("personGroupId","ownerId",name,"birthDate") VALUES (${uuid(person)},${uuid(a.id)},'sync <person>','1970-01-02');
 INSERT INTO asset_face (id,"assetId","personGroupId","ownerId","assetVisibility","imageWidth","imageHeight","boundingBoxX2","boundingBoxY2") VALUES (${uuid(face)},${uuid(own)},${uuid(person)},${uuid(a.id)},'timeline',96,64,32,24);
 INSERT INTO asset_ocr (id,"assetId",x1,y1,x2,y2,x3,y3,x4,y4,"boxScore","textScore",text) VALUES (${uuid(ocr)},${uuid(own)},0.1,0.2,0.3,0.4,0.5,0.6,0.7,0.8,0.9,0.95,'OCR <1970> 成都');
 INSERT INTO user_metadata ("userId",key,value) VALUES (${uuid(a.id)},'sync-1970','{"text":"<fixture>","items":[1,null,true],"large":9007199254740993}');
 INSERT INTO asset_metadata ("assetId",key,value) VALUES (${uuid(own)},'sync-1970','{"nullable":null,"array":["成都",2]}');
 INSERT INTO asset_edit (id,"assetId",action,parameters,sequence) VALUES (${uuid(edit)},${uuid(own)},'crop','{"x":0.1,"y":0.2}',0);
 COMMIT;`);await settled();
 writeFileSync(resolve(output,'fixtures.json'),JSON.stringify(fixtures,null,2));
 for(let i=0;i<types.length;i++){
  const kind=types[i],entity=entities[i];const frames=await stream('initial-'+kind,{types:[kind],reset:true},a.accessToken);
  assert(frames.some(f=>f.type===entity),'Missing nonempty entity '+kind);
  if(kind==='MemoriesV1')assertIDs(frames,entity,[memory]);
  if(kind==='MemoriesV2')assertIDs(frames,entity,[memory,customMemory]);
  if(kind==='AlbumAssetsV2')assert.equal(frames.find(f=>f.type===entity).data.isFavorite,false);
  if(kind==='AlbumsV1')assert.equal(frames.find(f=>f.type===entity).data.ownerId,b.id);
  if(kind==='AlbumsV1'||kind==='AlbumsV2')assert.equal(frames.find(f=>f.type===entity).data.description,'');
  if(kind==='PeopleV1')assert.equal(frames.find(f=>f.type===entity).data.birthDate,'1970-01-02T00:00:00.000Z');
  await request('ack-'+kind,'POST','/api/sync/ack',204,{acks:frames.map(f=>f.ack)},a.accessToken);
  const again=await stream('acknowledged-'+kind,{types:[kind]},a.accessToken);assert.deepEqual(again.map(f=>f.type),['SyncCompleteV1'],'Unexpected replay '+kind);
  const strangers=await stream('stranger-'+kind,{types:[kind],reset:true},c.accessToken);assert(!strangers.some(f=>JSON.stringify(f.data).includes(own)||JSON.stringify(f.data).includes(partner)||JSON.stringify(f.data).includes(a.id)||JSON.stringify(f.data).includes(b.id)),'Foreign data leak '+kind);
 }
 // 先建立尚未共享的旧资产关联，再推进当前可见记录；后续新授权必须通过回填找回这些旧行。
 const lateAlbum=randomUUID(),lateStack=randomUUID();Object.assign(fixtures,{lateAlbum,lateStack});
 sql(`BEGIN;INSERT INTO album(id,"albumName") VALUES(${uuid(lateAlbum)},'late-share-1970');INSERT INTO album_user("albumId","userId",role) VALUES(${uuid(lateAlbum)},${uuid(c.id)},'owner');INSERT INTO album_asset("albumId","assetId") VALUES(${uuid(lateAlbum)},${uuid(foreign)});INSERT INTO stack(id,"primaryAssetId","ownerId") VALUES(${uuid(lateStack)},${uuid(foreign)},${uuid(c.id)});UPDATE asset SET "stackId"=${uuid(lateStack)} WHERE id=${uuid(foreign)};COMMIT;`);await settled();
 sql(`UPDATE asset SET "originalFileName"='partner-stable.svg' WHERE id=${uuid(partner)};UPDATE asset_exif SET description='partner-stable' WHERE "assetId"=${uuid(partner)};UPDATE stack SET "updatedAt"=now() WHERE id=${uuid(partnerStack)};UPDATE album_asset SET "updatedAt"=now() WHERE "albumId"=${uuid(album)};UPDATE album_user SET "updatedAt"=now() WHERE "albumId"=${uuid(album)} AND "userId"=${uuid(b.id)};SELECT pg_sleep(0.003);UPDATE album_user SET "updatedAt"=now() WHERE "albumId"=${uuid(album)} AND "userId"=${uuid(a.id)};`);await settled();
 const initialAll=await stream('combined-initial',{types,reset:true},a.accessToken);await request('combined-ack','POST','/api/sync/ack',204,{acks:initialAll.map(f=>f.ack)},a.accessToken);
 assert.deepEqual((await stream('combined-no-change',{types},a.accessToken)).map(f=>f.type),['SyncCompleteV1']);
 sql(`INSERT INTO partner("sharedById","sharedWithId") VALUES(${uuid(c.id)},${uuid(a.id)});INSERT INTO album_user("albumId","userId",role) VALUES(${uuid(lateAlbum)},${uuid(a.id)},'viewer');`);await settled();
 const backfillTypes=['PartnerAssetsV2','PartnerAssetExifsV1','PartnerStacksV1','AlbumAssetsV2','AlbumAssetExifsV1','AlbumUsersV1','AlbumToAssetsV1'];
 const backfillEntities=['PartnerAssetBackfillV2','PartnerAssetExifBackfillV1','PartnerStackBackfillV1','AlbumAssetBackfillV2','AlbumAssetExifBackfillV1','AlbumUserBackfillV1','AlbumToAssetBackfillV1'];
 const filled=await stream('late-share-backfill',{types:backfillTypes},a.accessToken);
 for(const entity of backfillEntities){assert(filled.some(f=>f.type===entity),'Missing late backfill '+entity);assert(filled.some(f=>f.type==='SyncAckV1'&&f.ack.startsWith(entity+'|')&&f.ack.endsWith('|complete')),'Missing complete '+entity);}
 const firstBackfill=backfillEntities.map(entity=>filled.find(f=>f.type===entity));await request('backfill-partial-ack','POST','/api/sync/ack',204,{acks:firstBackfill.map(f=>f.ack)},a.accessToken);
 const resumedBackfill=await stream('late-share-resumed',{types:backfillTypes},a.accessToken);for(const first of firstBackfill){assert(!resumedBackfill.some(f=>f.ack===first.ack),'Backfill cursor replayed');assert.equal(resumedBackfill.filter(f=>f.type===first.type).length,filled.filter(f=>f.type===first.type).length-1);}
 await request('backfill-complete-ack','POST','/api/sync/ack',204,{acks:resumedBackfill.map(f=>f.ack)},a.accessToken);assert.deepEqual((await stream('late-share-completed',{types:backfillTypes},a.accessToken)).map(f=>f.type),['SyncCompleteV1']);
 // 回到全类型一致检查点后修改真实字段，逐类证明增量更新而不是重复全量。
 const beforeDelta=await stream('before-delta',{types},a.accessToken);await request('before-delta-ack','POST','/api/sync/ack',204,{acks:beforeDelta.map(f=>f.ack)},a.accessToken);
 sql(`BEGIN;UPDATE partner SET "inTimeline"=false WHERE "sharedById"=${uuid(b.id)} AND "sharedWithId"=${uuid(a.id)};UPDATE stack SET "updatedAt"=now() WHERE id IN(${uuid(stack)},${uuid(partnerStack)});UPDATE album SET description='delta <1970>' WHERE id=${uuid(album)};UPDATE album_user SET role='viewer' WHERE "albumId"=${uuid(album)} AND "userId"=${uuid(a.id)};UPDATE asset SET "originalFileName"='delta-partner.svg' WHERE id=${uuid(partner)};UPDATE asset_exif SET description='delta-exif' WHERE "assetId"=${uuid(partner)};UPDATE memory SET "isSaved"=true WHERE id=${uuid(memory)};SELECT pg_sleep(0.003);UPDATE memory SET "isSaved"=true WHERE id=${uuid(customMemory)};UPDATE memory_asset SET "updatedAt"=now() WHERE "memoriesId"=${uuid(memory)};SELECT pg_sleep(0.003);UPDATE memory_asset SET "updatedAt"=now() WHERE "memoriesId"=${uuid(customMemory)};UPDATE person SET "isHidden"=true WHERE "personGroupId"=${uuid(person)};UPDATE asset_face SET "boundingBoxX1"=3 WHERE id=${uuid(face)};UPDATE asset_ocr SET text='OCR delta <1970>' WHERE id=${uuid(ocr)};UPDATE user_metadata SET value='{"delta":true}' WHERE "userId"=${uuid(a.id)} AND key='sync-1970';UPDATE asset_metadata SET value='{"delta":[null,3]}' WHERE "assetId"=${uuid(own)} AND key='sync-1970';UPDATE asset_edit SET parameters='{"x":0.3}' WHERE id=${uuid(edit)};COMMIT;`);await settled();
 const delta=await stream('all-types-delta',{types},a.accessToken);const deltaEntities=entities.map(v=>v==='AlbumAssetCreateV2'?'AlbumAssetUpdateV2':v==='AlbumAssetExifCreateV1'?'AlbumAssetExifUpdateV1':v).filter(v=>v!=='AlbumToAssetV1');for(const entity of deltaEntities)assert(delta.some(f=>f.type===entity),'Missing delta '+entity);
 assert.equal(delta.find(f=>f.type==='AssetOcrV1').data.text,'OCR delta <1970>');await request('all-delta-ack','POST','/api/sync/ack',204,{acks:delta.map(f=>f.ack)},a.accessToken);assert.deepEqual((await stream('all-delta-confirmed',{types},a.accessToken)).map(f=>f.type),['SyncCompleteV1']);
 // 删除审计必须来自实际DELETE触发器；保留资产/共享关系以便按原版权限查询这些审计。
 sql(`BEGIN;DELETE FROM stack WHERE id IN(${uuid(stack)},${uuid(partnerStack)});DELETE FROM memory_asset WHERE "memoriesId"=${uuid(memory)};SELECT pg_sleep(0.003);DELETE FROM memory_asset WHERE "memoriesId"=${uuid(customMemory)};DELETE FROM person WHERE "personGroupId"=${uuid(person)};DELETE FROM asset_face WHERE id=${uuid(face)};DELETE FROM asset_ocr WHERE id=${uuid(ocr)};DELETE FROM user_metadata WHERE "userId"=${uuid(a.id)} AND key='sync-1970';DELETE FROM asset_metadata WHERE "assetId"=${uuid(own)} AND key='sync-1970';DELETE FROM asset_edit WHERE id=${uuid(edit)};DELETE FROM album_asset WHERE "albumId"=${uuid(album)};COMMIT;`);await settled();
 const deleted=await stream('all-delete-audits',{types},a.accessToken);const deletionEntities=['StackDeleteV1','PartnerStackDeleteV1','MemoryToAssetDeleteV1','PersonDeleteV1','AssetFaceDeleteV1','AssetOcrDeleteV1','UserMetadataDeleteV1','AssetMetadataDeleteV1','AssetEditDeleteV1','AlbumToAssetDeleteV1'];for(const entity of deletionEntities)assert(deleted.some(f=>f.type===entity),'Missing deletion '+entity);
 const ocrDeletion=deleted.find(f=>f.type==='AssetOcrDeleteV1');assert.equal(ocrDeletion.data.id,ocrDeletion.ack.split('|')[1]);await request('all-deletion-ack','POST','/api/sync/ack',204,{acks:deleted.map(f=>f.ack)},a.accessToken);assert.deepEqual((await stream('all-deletion-confirmed',{types},a.accessToken)).map(f=>f.type),['SyncCompleteV1']);
 sql(`DELETE FROM memory WHERE id=${uuid(memory)};SELECT pg_sleep(0.003);DELETE FROM memory WHERE id=${uuid(customMemory)};`);await settled();const memoryDeleted=await stream('memory-deletion-after-links',{types:['MemoriesV1','MemoriesV2']},a.accessToken);assert(memoryDeleted.some(f=>f.type==='MemoryDeleteV1'));await request('memory-deletion-ack','POST','/api/sync/ack',204,{acks:memoryDeleted.map(f=>f.ack)},a.accessToken);
 protocolEvidence.push({lateShareBackfillTypes:7,partialBackfillResume:true,completeCheckpointSuppressesReplay:true,updatedEntityTypes:deltaEntities.length,deletionEntityTypes:deletionEntities.length,originalAuditIdInOcrPayload:true});
 writeFileSync(resolve(output,'fixtures.json'),JSON.stringify(fixtures,null,2));
 // 260条本轮metadata跨越256行页界；中途ACK后只允许返回剩余记录，删除审计也必须跨页完整。
 const pageKeys=Array.from({length:260},(_,i)=>'page1970-'+i.toString().padStart(3,'0'));
 sql(`DO $fixture$ DECLARE item integer;BEGIN FOR item IN 0..259 LOOP INSERT INTO user_metadata("userId",key,value) VALUES (${uuid(a.id)},'page1970-'||lpad(item::text,3,'0'),'{"page":true}');PERFORM pg_sleep(0.003);END LOOP;END $fixture$;`);await settled();
 const page=await stream('metadata-page-260',{types:['UserMetadataV1'],reset:true},a.accessToken);const pageFrames=page.filter(f=>f.type==='UserMetadataV1'&&pageKeys.includes(f.data.key));assert.equal(pageFrames.length,260);assert.equal(new Set(pageFrames.map(f=>f.ack)).size,260);
 await request('metadata-page-partial-ack','POST','/api/sync/ack',204,{acks:[pageFrames[255].ack,page.at(-1).ack]},a.accessToken);const pageResume=await stream('metadata-page-resume',{types:['UserMetadataV1']},a.accessToken);assert.deepEqual(pageResume.filter(f=>f.type==='UserMetadataV1').map(f=>f.ack),pageFrames.slice(256).map(f=>f.ack));await request('metadata-page-final-ack','POST','/api/sync/ack',204,{acks:pageResume.map(f=>f.ack)},a.accessToken);
 sql(`DO $fixture$ DECLARE item integer;BEGIN FOR item IN 0..259 LOOP DELETE FROM user_metadata WHERE "userId"=${uuid(a.id)} AND key='page1970-'||lpad(item::text,3,'0');PERFORM pg_sleep(0.003);END LOOP;END $fixture$;`);await settled();const pageDeleted=await stream('metadata-delete-page-260',{types:['UserMetadataV1']},a.accessToken);assert.equal(pageDeleted.filter(f=>f.type==='UserMetadataDeleteV1'&&pageKeys.includes(f.data.key)).length,260);await request('metadata-page-delete-ack','POST','/api/sync/ack',204,{acks:pageDeleted.map(f=>f.ack)},a.accessToken);assert.deepEqual((await stream('metadata-page-complete',{types:['UserMetadataV1']},a.accessToken)).map(f=>f.type),['SyncCompleteV1']);
 protocolEvidence.push({userMetadataPageRecords:260,resumeFromRecord:256,remainingRecords:4,deletedAuditRecords:260});
 protocolEvidence.push({nonemptyRequestTypes:types.length,types,emptyAfterAcknowledgement:true,strangerIsolation:true,writeAPIsAccepted:false});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{
  // 所有ID均为本轮生成；先拆相簿/人群关系，再让原worker负责实际媒体与账户回收。
  if(fixtures.lateAlbum)sql(`DELETE FROM album WHERE id=${uuid(fixtures.lateAlbum)};`);
  if(fixtures.album)sql(`DELETE FROM album WHERE id=${uuid(fixtures.album)};`);
  if(fixtures.person)sql(`DELETE FROM asset_face WHERE id=${uuid(fixtures.face)};DELETE FROM person WHERE "personGroupId"=${uuid(fixtures.person)};DELETE FROM person_group WHERE id=${uuid(fixtures.person)};`);
  for(const user of users)await request('cleanup-'+user.id,'DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);
  if(users.length){const ids=users.map(v=>uuid(v.id)).join(',');const deadline=Date.now()+40000;while(sql(`SELECT count(*) FROM "user" WHERE id IN (${ids});`)!=='0'){assert(Date.now()<deadline,'Worker cleanup timeout');await new Promise(resolve=>setTimeout(resolve,250));}assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');for(const user of users){assert.equal(execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -d "$1" || find "$1" -type f','verify','/data/upload/'+user.id],{encoding:'utf8'}).trim(),'');}}
  if(groups.length){const ids=groups.map(uuid).join(',');sql(`DELETE FROM cluster_group WHERE id IN (${ids}) AND NOT EXISTS(SELECT 1 FROM "user" WHERE "clusterGroupId"=cluster_group.id) AND NOT EXISTS(SELECT 1 FROM person_group WHERE "clusterGroupId"=cluster_group.id);`);assert.equal(sql(`SELECT count(*) FROM cluster_group WHERE id IN (${ids});`),'0');}
  cleanup={remainingUsers:0,remainingAssets:0,remainingGroups:0,remainingOriginalFiles:0};
 }catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 const summary={kind:'additional_sync_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'22 nonempty types, ACK/isolation, seven late-share backfills and partial resume, updates/deletion audits, 260-row metadata paging; remaining variants and concurrency/fault acceptance unclosed',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
