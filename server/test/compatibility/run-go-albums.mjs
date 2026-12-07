/** 通过独立 HTTP 客户端验证 相册角色、持久化及原 worker 删除闭环；只接受归属明确的隔离栈。 */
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
// 同一客户端允许冻结的 TypeScript 参照和纯 Go 候选；入口差异由镜像身份记录。
assert.equal(container.Config.Labels['com.docker.compose.project'],identity.project);
assert(container.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
const network=container.NetworkSettings.Networks[`${identity.project}_default`];
assert(network?.IPAddress);
assert.equal(JSON.parse(execFileSync('docker',['network','inspect',network.NetworkID],{encoding:'utf8'}))[0].Internal,true);
const database=JSON.parse(execFileSync('docker',['inspect',`${identity.project}-database-1`],{encoding:'utf8'}))[0];
assert.equal(database.Config.Labels['com.docker.compose.project'],identity.project);
assert.equal(database.Image,identity.postgres);
assert(database.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
const base=`http://${network.IPAddress}:2283`;
const runID=`albums1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const fixtureAssets=[];const users=[];let failure;let cleanup;let adminToken;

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

try{
 const adminCredentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));
 adminToken=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body.accessToken;
 const actors=[];
 for(const suffix of ['owner','editor','viewer','outsider']){
  const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};
  const user=(await request('create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;
  users.push({id:user.id,email:credentials.email});
  const login=(await request('login-'+suffix,'POST','/api/auth/login',201,credentials)).body;
  actors.push({...login,id:user.id});
 }
 const [a,b,c,d]=actors;const missing='00000000-0000-4000-8000-000000000001';
 await request('album-anonymous','GET','/api/albums',401);
 await request('album-list-invalid-bool','GET','/api/albums?isOwned=True',400,undefined,a.accessToken);
 await request('album-list-invalid-id','GET','/api/albums?id=',400,undefined,a.accessToken);
 await request('album-create-required-name','POST','/api/albums',400,{},a.accessToken);
 await request('album-create-required-member-role','POST','/api/albums',400,{albumName:runID,albumUsers:[{userId:b.id}]},a.accessToken);
 await request('album-create-invalid-user','POST','/api/albums',400,{albumName:runID,albumUsers:[{userId:missing,role:'editor'}]},a.accessToken);
 await request('album-create-null-name','POST','/api/albums',400,{albumName:null},a.accessToken);
 await request('album-default-order','PATCH','/api/users/me/preferences',200,{albums:{defaultAssetOrder:'asc'}},a.accessToken);
 const created=(await request('album-create','POST','/api/albums',201,{albumName:runID,description:'',albumUsers:[{userId:a.id,role:'viewer'}],assetIds:[missing]},a.accessToken)).body;
 const id=created.id;const path='/api/albums/'+id;
 assert.equal(created.description,'');assert.equal(created.order,'asc');assert.equal(created.assetCount,0);assert.equal(created.shared,false);assert.equal(created.albumThumbnailAssetId,null);assert.equal(created.albumUsers.length,1);assert.equal(created.albumUsers[0].role,'owner');assert(!('tags'in created));assert(!('assets'in created));assert(!('startDate'in created));
 assert.equal(sql(`BEGIN READ ONLY; SELECT count(*) FROM album_user WHERE "albumId"=${uuid(id)} AND "userId"=${uuid(a.id)} AND role='owner'; COMMIT;`),'1');
 const get=(await request('album-get','GET',path,200,undefined,a.accessToken)).body;
 assert.deepEqual(get.tags,[]);assert(!('contributorCounts'in get));assert.equal(get.id,id);
 assert.deepEqual((await request('album-empty-map','GET',path+'/map-markers',200,undefined,a.accessToken)).body,[]);
 await request('album-outsider-get','GET',path,400,undefined,d.accessToken);
 await request('album-admin-no-bypass','GET',path,400,undefined,adminToken);
 const changed=(await request('album-update','PATCH',path,200,{albumName:'改名',customGroupName:'  测试组  ',description:'description',isActivityEnabled:false,order:'desc',tagIds:[]},a.accessToken)).body;
 assert.equal(changed.customGroupName,'测试组');assert.equal(changed.description,'description');assert.equal(changed.isActivityEnabled,false);assert.equal(changed.order,'desc');assert.deepEqual(changed.tags,[]);
 await request('album-thumbnail-not-in-album','PATCH',path,400,{albumThumbnailAssetId:missing},a.accessToken);
 await request('album-tag-not-owned','PATCH',path,400,{tagIds:[missing]},a.accessToken);
 const cleared=(await request('album-null-fields','PATCH',path,200,{customGroupName:null,description:null},a.accessToken)).body;
 assert.equal(cleared.customGroupName,null);assert.equal(cleared.description,'');
 assert.equal((await request('album-name-query','GET','/api/albums?name='+encodeURIComponent('改名'),200,undefined,a.accessToken)).body[0].id,id);
 assert.deepEqual((await request('album-name-mismatch','GET','/api/albums?name='+runID,200,undefined,a.accessToken)).body,[]);
 const shared=(await request('album-add-users','PUT',path+'/users',200,{albumUsers:[{userId:b.id},{userId:c.id,role:'viewer'}]},a.accessToken)).body;
 assert.equal(shared.shared,true);assert.deepEqual(shared.albumUsers.map(m=>m.role),['owner','editor','viewer']);assert(!('tags'in shared));
 const viewer=(await request('album-viewer-get','GET',path,200,undefined,c.accessToken)).body;
 assert.deepEqual(viewer.contributorCounts,[]);assert.equal(viewer.albumUsers[0].user.id,a.id);
 await request('album-viewer-no-update','PATCH',path,400,{albumName:'forbidden'},c.accessToken);
 await request('album-viewer-no-add-assets','PUT',path+'/assets',400,{ids:[]},c.accessToken);
 await request('album-editor-update','PATCH',path,200,{description:'editor'},b.accessToken);
 await request('album-editor-no-delete','DELETE',path,400,undefined,b.accessToken);
 await request('album-viewer-no-share','PUT',path+'/users',400,{albumUsers:[{userId:d.id}]},c.accessToken);
 await request('album-share-owner-forbidden','PUT',path+'/users',400,{albumUsers:[{userId:d.id,role:'owner'}]},a.accessToken);
 const unchanged=(await request('album-existing-member-keeps-role','PUT',path+'/users',200,{albumUsers:[{userId:c.id,role:'editor'}]},a.accessToken)).body;
 assert.equal(unchanged.albumUsers.find(m=>m.user.id===c.id).role,'viewer');
 await request('album-share-invalid-user','PUT',path+'/users',400,{albumUsers:[{userId:missing}]},a.accessToken);
 assert.deepEqual((await request('album-missing-assets-add','PUT',path+'/assets',200,{ids:[missing,missing]},a.accessToken)).body,[{id:missing,success:false,error:'no_permission'},{id:missing,success:false,error:'no_permission'}]);
 assert.deepEqual((await request('album-missing-assets-remove','DELETE',path+'/assets',200,{ids:[missing]},a.accessToken)).body,[{id:missing,success:false,error:'not_found'}]);
 assert.deepEqual((await request('album-bulk-no-shareable-assets','PUT','/api/albums/assets',200,{albumIds:[id],assetIds:[missing]},a.accessToken)).body,{success:false,error:'no_permission'});
 assert.deepEqual((await request('album-bulk-no-editable-album','PUT','/api/albums/assets',200,{albumIds:[id],assetIds:[missing]},c.accessToken)).body,{success:false,error:'no_permission'});
 const statistics=(await request('album-owner-statistics','GET','/api/albums/statistics',200,undefined,a.accessToken)).body;
 assert.deepEqual(statistics,{owned:1,shared:1,notShared:0});
 assert.deepEqual((await request('album-viewer-statistics','GET','/api/albums/statistics',200,undefined,c.accessToken)).body,{owned:0,shared:1,notShared:0});
 assert.deepEqual((await request('album-owner-isOwned-false','GET','/api/albums?isOwned=false',200,undefined,a.accessToken)).body,[]);
 assert.equal((await request('album-viewer-isOwned-false','GET','/api/albums?isOwned=false',200,undefined,c.accessToken)).body[0].id,id);
 const key=(await request('album-scope-key','POST','/api/api-keys',201,{permissions:['album.read']},c.accessToken)).body;
 await request('album-scope-read','GET',path,200,undefined,undefined,{'x-api-key':key.secret});
 await request('album-scope-update-forbidden','PATCH',path,403,{},undefined,{'x-api-key':key.secret});
 await request('album-owner-cannot-demote','PUT',path+'/user/'+a.id,400,{role:'viewer'},b.accessToken);
 await request('album-update-viewer-role','PUT',path+'/user/'+c.id,204,{role:'editor'},a.accessToken);
 await request('album-promoted-editor-update','PATCH',path,200,{description:'promoted'},c.accessToken);
 await request('album-viewer-leaves','DELETE',path+'/user/me',204,undefined,c.accessToken);
 await request('album-left-user-denied','GET',path,400,undefined,c.accessToken);
 await request('album-last-owner-cannot-leave','DELETE',path+'/user/me',400,undefined,a.accessToken);
 await request('album-owner-removes-editor','DELETE',path+'/user/'+b.id,204,undefined,a.accessToken);
 assert.deepEqual((await request('album-now-private-statistics','GET','/api/albums/statistics',200,undefined,a.accessToken)).body,{owned:1,shared:0,notShared:1});
 await request('album-removed-user-denied','GET',path,400,undefined,b.accessToken);
 await request('album-delete','DELETE',path,204,undefined,a.accessToken);
 await request('album-deleted-get','GET',path,400,undefined,a.accessToken);
 assert.equal(sql(`BEGIN READ ONLY; SELECT count(*) FROM album WHERE id=${uuid(id)}; COMMIT;`),'0');
 assert.equal(sql(`BEGIN READ ONLY; SELECT count(*) FROM album_user WHERE "albumId"=${uuid(id)}; COMMIT;`),'0');
 // 本子集只为相册集成测试直接建立 1970 年资产行，无媒体文件，不计作上传/处理验收。
 const fixtures={};
 for(const [name,owner,visibility,day] of [['timeline',a,'timeline',2],['archive',a,'archive',4],['hidden',a,'hidden',5],['locked',a,'locked',6],['foreign',d,'timeline',7],['partnerHidden',d,'hidden',8],['partnerArchive',d,'archive',9],['partnerLocked',d,'locked',10]]){
  const assetID=randomUUID();fixtureAssets.push({id:assetID,owner:owner.id});fixtures[name]=assetID;
  sql(`INSERT INTO asset (id,"ownerId",type,"originalPath","originalFileName","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm",visibility) VALUES (${uuid(assetID)},${uuid(owner.id)},'IMAGE','/data/upload/${runID}/${assetID}.jpg','${assetID}.jpg','1970-01-${String(day).padStart(2,'0')}T12:00:00Z','1970-01-${String(day).padStart(2,'0')}T12:00:00Z','1970-01-${String(day).padStart(2,'0')}T12:00:00Z',decode('${randomBytes(20).toString('hex')}','hex'),'sha1','${visibility}');`);
 }
 sql(`INSERT INTO asset_exif ("assetId",latitude,longitude,city) VALUES (${uuid(fixtures.timeline)},30.5,104.5,'fixture city'),(${uuid(fixtures.hidden)},31.5,105.5,NULL);`);
 const populated=(await request('album-positive-create','POST','/api/albums',201,{albumName:runID+' assets',assetIds:[fixtures.timeline,fixtures.archive,fixtures.hidden,fixtures.locked,fixtures.foreign]},a.accessToken)).body;
 const positive='/api/albums/'+populated.id;
 assert.equal(populated.assetCount,2);assert.equal(populated.startDate,'1970-01-02T00:00:00.000Z');assert.equal(populated.endDate,'1970-01-04T00:00:00.000Z');assert(populated.lastModifiedAssetTimestamp);
 assert.equal(sql(`BEGIN READ ONLY; SELECT count(*) FROM album_asset WHERE "albumId"=${uuid(populated.id)}; COMMIT;`),'3');
 const markers=(await request('album-positive-markers','GET',positive+'/map-markers',200,undefined,a.accessToken)).body;
 assert.deepEqual(markers,[{id:fixtures.hidden,lat:31.5,lon:105.5,city:null,state:null,country:null},{id:fixtures.timeline,lat:30.5,lon:104.5,city:'fixture city',state:null,country:null}]);
 await request('album-positive-share','PUT',positive+'/users',200,{albumUsers:[{userId:b.id}]},a.accessToken);
 const counts=(await request('album-positive-contributors','GET',positive,200,undefined,b.accessToken)).body;
 assert.deepEqual(counts.contributorCounts,[{userId:a.id,assetCount:3}]);
 assert.deepEqual((await request('album-positive-duplicates','PUT',positive+'/assets',200,{ids:[fixtures.timeline,fixtures.locked,fixtures.foreign]},a.accessToken)).body,[{id:fixtures.timeline,success:false,error:'duplicate'},{id:fixtures.locked,success:false,error:'no_permission'},{id:fixtures.foreign,success:false,error:'no_permission'}]);
 await request('album-positive-thumbnail','PATCH',positive,200,{albumThumbnailAssetId:fixtures.hidden},a.accessToken);
 assert.deepEqual((await request('album-positive-editor-removal','DELETE',positive+'/assets',200,{ids:[fixtures.hidden,fixtures.hidden]},b.accessToken)).body,[{id:fixtures.hidden,success:true},{id:fixtures.hidden,success:false,error:'not_found'}]);
 const repaired=(await request('album-positive-thumbnail-repair','GET',positive,200,undefined,a.accessToken)).body;
 assert.equal(repaired.albumThumbnailAssetId,fixtures.archive);assert.equal(repaired.assetCount,2);
 // 相册共享本身给予再次分享权限：editor 可将相册内他人资产加入自己的新相册。
 const reshared=(await request('album-positive-reshare','POST','/api/albums',201,{albumName:runID+' reshared',assetIds:[fixtures.timeline]},b.accessToken)).body;
 assert.equal(reshared.assetCount,1);
 const byAsset=(await request('album-positive-asset-filter-override','GET','/api/albums?assetId='+fixtures.timeline+'&name=ignored&isOwned=false',200,undefined,a.accessToken)).body;
 assert.equal(byAsset.length,1);assert.equal(byAsset[0].id,populated.id);
 await request('album-positive-asset-filter-validates-other-fields','GET','/api/albums?assetId='+fixtures.timeline+'&isOwned=invalid',400,undefined,a.accessToken);
 // 伙伴分享只允许 timeline/hidden，拒绝 archive/locked。
 sql(`INSERT INTO partner ("sharedById","sharedWithId") VALUES (${uuid(d.id)},${uuid(a.id)});`);
 const partner=(await request('album-positive-partner-create','POST','/api/albums',201,{albumName:runID+' partner',assetIds:[fixtures.foreign,fixtures.partnerHidden,fixtures.partnerArchive,fixtures.partnerLocked]},a.accessToken)).body;
 assert.equal(partner.assetCount,1);assert.equal(sql(`BEGIN READ ONLY; SELECT count(*) FROM album_asset WHERE "albumId"=${uuid(partner.id)}; COMMIT;`),'2');
 assert.deepEqual((await request('album-positive-bulk-add','PUT','/api/albums/assets',200,{albumIds:[populated.id],assetIds:[fixtures.foreign]},a.accessToken)).body,{success:true});
 assert.deepEqual((await request('album-positive-bulk-duplicate','PUT','/api/albums/assets',200,{albumIds:[populated.id],assetIds:[fixtures.foreign]},a.accessToken)).body,{success:false,error:'duplicate'});
 // 最初创建者可移除伙伴资产；删除相册仅级联引用，精确检查全部资产行仍存在。
 assert.deepEqual((await request('album-positive-owner-removes-foreign','DELETE',positive+'/assets',200,{ids:[fixtures.foreign]},a.accessToken)).body,[{id:fixtures.foreign,success:true}]);
 await request('album-positive-delete','DELETE',positive,204,undefined,a.accessToken);
 await request('album-positive-reshared-delete','DELETE','/api/albums/'+reshared.id,204,undefined,b.accessToken);
 await request('album-positive-partner-delete','DELETE','/api/albums/'+partner.id,204,undefined,a.accessToken);
 assert.equal(sql(`BEGIN READ ONLY; SELECT count(*) FROM asset WHERE id IN (${fixtureAssets.map(f=>uuid(f.id)).join(',')}); COMMIT;`),String(fixtureAssets.length));
 // API Key scope 只限定入口；创建相册内部读偏好不额外要求 user.read。
 const creator=(await request('album-create-only-key','POST','/api/api-keys',201,{permissions:['album.create']},a.accessToken)).body;
 const keyed=(await request('album-key-create','POST','/api/albums',201,{albumName:runID+' key'},undefined,{'x-api-key':creator.secret})).body;
 assert.equal(keyed.order,'asc');
 await request('album-key-created-delete','DELETE','/api/albums/'+keyed.id,204,undefined,a.accessToken);
}catch(error){failure={message:error.message};}
finally{
 try{
  // 仅清理本客户端插入、具有本轮路径前缀与账号归属的精确夹具行；不声称媒体删除 API 已实现。
  if(fixtureAssets.length){for(const asset of fixtureAssets){assert.equal(sql(`SELECT count(*) FROM asset WHERE id=${uuid(asset.id)} AND "ownerId"=${uuid(asset.owner)} AND "originalPath" LIKE '/data/upload/${runID}/%';`),'1');sql(`DELETE FROM asset WHERE id=${uuid(asset.id)} AND "ownerId"=${uuid(asset.owner)};`);}}
  if(users.length){
   const ids=users.map(u=>uuid(u.id)).join(',');
   // 只操作本客户端刚创建且无资产的账号，通过公开删除请求交由原 worker 清理。
   assert.equal(sql(`BEGIN READ ONLY; SELECT count(*) FROM asset WHERE "ownerId" IN (${ids}); COMMIT;`),'0');
   for(const user of users){const result=(await request('cleanup-user-worker','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken)).body;assert.equal(result.status,'removing');}
   const deadline=Date.now()+30000;let remaining;
   while(true){remaining=Number(sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id IN (${ids}); COMMIT;`));if(remaining===0)break;assert(Date.now()<deadline,'Original worker did not finish user deletion');await new Promise(resolve=>setTimeout(resolve,250));}
   cleanup={method:'HTTP user deletion -> original worker; exact SQL fixture teardown; read-only terminal check',remainingUsers:remaining};
   assert.equal(cleanup.remainingUsers,0);
  }
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'partial_album_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,fixtures:{assetRows:fixtureAssets.length,setup:'isolated SQL rows dated 1970; no media files; not upload acceptance'},scope:'album subset only; media upload/processing and full HTTP suite remain required',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
