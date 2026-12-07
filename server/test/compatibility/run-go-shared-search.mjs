/** 通过独立 HTTP 客户端验证匿名搜索相簿范围、OR、隐私与分页；只接受归属明确的隔离栈。 */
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
const runID=`sharesearch1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

const personFixtures=[];
/** removePeople 仅清理本客户端的人物/脸部 SQL 引用夹具，不操作媒体文件。 */
function removePeople(){for(const f of personFixtures){sql(`DELETE FROM asset_face WHERE id=${uuid(f.faceID)} AND "assetId"=${uuid(f.assetID)} AND "ownerId"=${uuid(f.ownerID)};DELETE FROM person_group WHERE id=${uuid(f.id)} AND "clusterGroupId"=${uuid(f.cluster)};`);}personFixtures.length=0;}
try{
 const adminCredentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id,cluster:user.clusterGroupId});actors.push({...((await request('login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id});}const[a,b]=actors;
 const media=[];let index=0;for(const[name,actor,visibility]of[['first',a,'timeline'],['second',a,'timeline'],['archive',a,'archive'],['hidden',a,'hidden'],['locked',a,'timeline'],['outside',a,'timeline'],['other',b,'timeline']]){const date=`1970-01-${String(++index+1).padStart(2,'0')}T12:00:00Z`;const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="${date}"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="#2171b5"/><desc>${runID}-${name}</desc></svg>`);const created=await upload('share-search-upload-'+name,actor.accessToken,bytes,name+'.svg',201,{visibility:'timeline',fileCreatedAt:date,fileModifiedAt:date});assets.push(created.id);await metadata(created.id,actor.id);media.push({id:created.id,bytes,name});}const[first,second,archive,hidden,locked,outside,other]=media;const ready=Date.now()+30000;while(Number(sql(`SELECT count(*) FROM asset_file WHERE "assetId" IN (${media.map(x=>uuid(x.id)).join(',')}) AND type='thumbnail' AND NOT "isEdited";`))!==7){assert(Date.now()<ready);await new Promise(resolve=>setTimeout(resolve,100));}assert.equal(sql(`SELECT count(*) FROM asset WHERE id IN (${media.map(x=>uuid(x.id)).join(',')}) AND "fileCreatedAt">='1970-01-01T00:00:00Z' AND "fileCreatedAt"<'1971-01-01T00:00:00Z';`),'7');
 // 隐藏资产的原 worker 会跳过部分媒体任务；先等待实际缩略图，再通过 HTTP 改可见性。
 await request('share-search-archive-visibility','PUT','/api/assets/'+archive.id,200,{visibility:'archive'},a.accessToken);await request('share-search-hidden-visibility','PUT','/api/assets/'+hidden.id,200,{visibility:'hidden'},a.accessToken);
 const before=editState(first.id);await request('share-search-update-first','PUT','/api/assets/'+first.id,200,{description:'scoped description',rating:5,isFavorite:true},a.accessToken);await afterSidecar(first.id,before,r=>r.description==='scoped description'&&r.rating===5);
 const album=(await request('share-search-album','POST','/api/albums',201,{albumName:runID,assetIds:[first.id,second.id,archive.id,hidden.id,locked.id]},a.accessToken)).body;const outsideAlbum=(await request('share-search-outside-album','POST','/api/albums',201,{albumName:runID+'outside',assetIds:[outside.id]},a.accessToken)).body;await request('share-search-lock-preserves-album','PUT','/api/assets/'+locked.id,200,{visibility:'locked'},a.accessToken);
 const link=(await request('share-search-link','POST','/api/shared-links',201,{type:'ALBUM',albumId:album.id},a.accessToken)).body;const closed=(await request('share-search-sanitized-link','POST','/api/shared-links',201,{type:'ALBUM',albumId:album.id,showMetadata:false},a.accessToken)).body;const individual=(await request('share-search-individual-link','POST','/api/shared-links',201,{type:'INDIVIDUAL',assetIds:[first.id]},a.accessToken)).body;const all=[first.id,second.id,archive.id,hidden.id];
 /** search 验证 body 的真实响应/隐私/精确资产集合；who 为本轮分享，ordered 控制是否同时校验数组顺序。 */
 async function search(label,body,expected,who=link,ordered=false){const result=(await request('share-search-'+label,'POST','/api/search/metadata?key='+encodeURIComponent(who.key),200,body)).body;assert.deepEqual(result.albums,{total:0,count:0,items:[],facets:[]});const ids=result.assets.items.map(x=>x.id);assert.deepEqual(ordered?ids:[...ids].sort(),ordered?expected:[...expected].sort());assert.equal(result.assets.count,expected.length);assert.equal(result.assets.total,expected.length);assert.deepEqual(result.assets.facets,[]);for(const item of result.assets.items){if(who.showMetadata){assert(!('owner'in item));assert(!('tags'in item));assert(!('taskStatuses'in item));assert.deepEqual(item.people,[]);}else{assert.deepEqual(Object.keys(item).sort(),['duration','hasMetadata','height','id','livePhotoVideoId','localDateTime','originalMimeType','thumbhash','type','width']);assert.equal(item.hasMetadata,false);}}return result;}
 const confined='Shared link access is only allowed in combination with an albumIds filter';for(const body of [{},{albumIds:[]},{originalFileName:runID}])assert.equal((await request('share-search-legacy-no-album-'+records.length,'POST','/api/search/metadata?key='+encodeURIComponent(link.key),400,body)).body.message,confined);
 await request('share-search-legacy-locked-before-scope','POST','/api/search/metadata?key='+encodeURIComponent(link.key),401,{visibility:'locked'});await request('share-search-legacy-outside-album','POST','/api/search/metadata?key='+encodeURIComponent(link.key),400,{albumIds:[outsideAlbum.id]});await request('share-search-legacy-mixed-albums','POST','/api/search/metadata?key='+encodeURIComponent(link.key),400,{albumIds:[album.id,outsideAlbum.id]});await request('share-search-individual-no-album-scope','POST','/api/search/metadata?key='+encodeURIComponent(individual.key),400,{albumIds:[album.id]});await request('share-search-legacy-uppercase-album','POST','/api/search/metadata?key='+encodeURIComponent(link.key),400,{albumIds:[album.id.toUpperCase()]});
 await search('legacy-basic',{albumIds:[album.id]},all);await search('legacy-exif',{albumIds:[album.id],withExif:true},all);await search('legacy-favorite',{albumIds:[album.id],isFavorite:true},[first.id]);await search('legacy-hidden',{albumIds:[album.id],visibility:'hidden'},[hidden.id]);await search('legacy-archive',{albumIds:[album.id],visibility:'archive'},[archive.id]);await search('legacy-description',{albumIds:[album.id],description:'scoped'},[first.id]);await search('legacy-outside-id',{albumIds:[album.id],id:outside.id},[]);await search('legacy-album-text-not-diverted',{albumIds:[album.id],originalFileName:runID},[]);const legacyPage=await search('legacy-page-one',{albumIds:[album.id],size:2,order:'asc'},[first.id,second.id],link,true);assert.equal(legacyPage.assets.nextPage,'2');await search('legacy-page-two',{albumIds:[album.id],size:2,page:2,order:'asc'},[archive.id,hidden.id],link,true);await search('legacy-sanitized',{albumIds:[album.id],withExif:true,withPeople:true},all,closed);
 for(const filter of [{},{albumIds:{none:[album.id]}},{or:[{albumIds:{any:[album.id]}},{id:{eq:first.id}}]}])assert.equal((await request('share-search-v3-unconfined-'+records.length,'POST','/api/search/metadata?key='+encodeURIComponent(link.key),400,{filter})).body.message,confined);await request('share-search-v3-locked-before-scope','POST','/api/search/metadata?key='+encodeURIComponent(link.key),401,{filter:{visibility:{eq:'locked'}}});await request('share-search-v3-outside','POST','/api/search/metadata?key='+encodeURIComponent(link.key),400,{filter:{albumIds:{any:[outsideAlbum.id]}}});await request('share-search-v3-outside-none','POST','/api/search/metadata?key='+encodeURIComponent(link.key),400,{filter:{albumIds:{any:[album.id],none:[outsideAlbum.id]}}});await request('share-search-v3-permission-before-cursor','POST','/api/search/metadata?key='+encodeURIComponent(link.key),400,{filter:{albumIds:{any:[outsideAlbum.id]}},cursor:'bad'});
 await search('v3-basic',{filter:{albumIds:{any:[album.id]}}},all);await search('v3-or-fully-confined',{filter:{or:[{albumIds:{any:[album.id]},id:{eq:first.id}},{albumIds:{all:[album.id]},id:{eq:second.id}}]}},[first.id,second.id]);await search('v3-root-confines-or',{filter:{albumIds:{any:[album.id]},or:[{id:{eq:first.id}},{id:{eq:outside.id}}]}},[first.id]);await search('v3-root-none-confined-or',{filter:{albumIds:{none:[album.id]},or:[{albumIds:{any:[album.id]}}]}},[]);await search('v3-text-with-or-no-diversion',{filter:{originalFileName:{like:runID},or:[{albumIds:{any:[album.id]}}]}},[]);await search('v3-hidden',{filter:{albumIds:{all:[album.id]},visibility:{eq:'hidden'}}},[hidden.id]);await search('v3-favorite',{filter:{albumIds:{any:[album.id]},isFavorite:{eq:true}}},[first.id]);await search('v3-sanitized',{filter:{albumIds:{any:[album.id]}},withExif:true,withPeople:true},all,closed);
 const page=await search('v3-cursor-one',{filter:{albumIds:{any:[album.id]}},size:2,orderBy:{field:'fileCreatedAt',direction:'asc'}},[first.id,second.id],link,true);assert(page.assets.nextCursor);assert.equal(page.assets.nextPage,null);const next=await search('v3-cursor-two',{filter:{albumIds:{any:[album.id]}},size:2,orderBy:{field:'fileCreatedAt',direction:'asc'},cursor:page.assets.nextCursor},[archive.id,hidden.id],link,true);assert.equal(next.assets.nextCursor,null);await search('v3-numeric-page',{filter:{albumIds:{any:[album.id]}},page:2,size:2,orderBy:{field:'fileCreatedAt',direction:'asc'},cursor:'ignored'},[archive.id,hidden.id],link,true);await request('share-search-v3-invalid-cursor','POST','/api/search/metadata?key='+encodeURIComponent(link.key),400,{filter:{albumIds:{any:[album.id]}},cursor:'bad'});
 // 人物仅用本轮账号/资产的精确关系夹具，验证匿名隐私；不计作识别任务或人物管理 API 验收。
 const personID=randomUUID(),faceID=randomUUID();personFixtures.push({id:personID,faceID,assetID:first.id,ownerID:a.id,cluster:users[0].cluster});sql(`INSERT INTO person_group (id,"clusterGroupId") VALUES (${uuid(personID)},${uuid(users[0].cluster)});INSERT INTO person ("personGroupId","ownerId",name) VALUES (${uuid(personID)},${uuid(a.id)},'fixture person');INSERT INTO asset_face (id,"assetId","personGroupId","ownerId","assetVisibility") VALUES (${uuid(faceID)},${uuid(first.id)},${uuid(personID)},${uuid(a.id)},'timeline');`);
 const personBody={filter:{albumIds:{any:[album.id]},personIds:{all:[personID]}},withPeople:true,withExif:true};const owner=(await request('share-search-owner-person-positive','POST','/api/search/metadata',200,personBody,a.accessToken)).body;assert.equal(owner.assets.items[0].people[0].id,personID);assert.equal(owner.assets.items[0].people[0].name,'fixture person');const anonymous=await search('v3-person-private',personBody,[first.id]);const expected=structuredClone(owner);for(const item of expected.assets.items)item.people=[];assert.deepEqual(anonymous,expected);await search('legacy-person-private',{albumIds:[album.id],personIds:[personID],withPeople:true},[first.id]);await search('v3-person-sanitized',personBody,[first.id],closed);
 const stack=(await request('share-search-stack','POST','/api/stacks',201,{assetIds:[first.id,second.id]},a.accessToken)).body;const stacked=await search('legacy-stack',{albumIds:[album.id],id:first.id},[first.id]);assert.deepEqual(stacked.assets.items[0].stack,{id:stack.id,primaryAssetId:first.id,assetCount:2});const structuredStack=await search('v3-stack-not-loaded',{filter:{albumIds:{any:[album.id]},id:{eq:first.id}}},[first.id]);assert.equal(structuredStack.assets.items[0].stack,null);await search('v3-stacked-filter',{filter:{albumIds:{any:[album.id]}},withStacked:false},[archive.id,hidden.id]);
 await request('share-search-pin-set','POST','/api/auth/pin-code',204,{pinCode:'246810'},a.accessToken);await request('share-search-pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'246810'},a.accessToken);await request('share-search-owner-session-not-inherited','POST','/api/search/metadata?key='+encodeURIComponent(link.key),401,{filter:{albumIds:{any:[album.id]},visibility:{eq:'locked'}}},a.accessToken);
 await request('share-search-trash-second','DELETE','/api/assets',204,{ids:[second.id],force:false},a.accessToken);await search('legacy-trash-default',{albumIds:[album.id]},[first.id,archive.id,hidden.id]);await search('legacy-trash-included',{albumIds:[album.id],withDeleted:true},all);await search('v3-trash-default-source',{filter:{albumIds:{any:[album.id]}}},all);await search('v3-trash-explicit-excluded',{filter:{albumIds:{any:[album.id]},trashedAt:{eq:null}}},[first.id,archive.id,hidden.id]);await request('share-search-restore-second','POST','/api/trash/restore/assets',200,{ids:[second.id]},a.accessToken);
 await request('share-search-add-outside','PUT','/api/albums/'+album.id+'/assets',200,{ids:[outside.id]},a.accessToken);await search('v3-member-added',{filter:{albumIds:{any:[album.id]}}},[...all,outside.id]);await request('share-search-remove-outside','DELETE','/api/albums/'+album.id+'/assets',200,{ids:[outside.id]},a.accessToken);await search('v3-member-removed',{filter:{albumIds:{any:[album.id]},id:{eq:outside.id}}},[]);await request('share-search-expire','PATCH','/api/shared-links/'+link.id,200,{expiresAt:'1970-01-01T00:00:00Z'},a.accessToken);await request('share-search-expired-key','POST','/api/search/metadata?key='+encodeURIComponent(link.key),401,{albumIds:[album.id]});await request('share-search-clear-expiry','PATCH','/api/shared-links/'+link.id,200,{expiresAt:null},a.accessToken);await request('share-search-revoke-link','DELETE','/api/shared-links/'+link.id,204,undefined,a.accessToken);await request('share-search-revoked-key','POST','/api/search/metadata?key='+encodeURIComponent(link.key),401,{filter:{albumIds:{any:[album.id]}}});for(const image of media)await originalUnchanged(image,image.id===other.id?b:a);
 protocolEvidence.push({kind:'Anonymous legacy/structured search confinement, privacy, pagination, changing membership and revocation',realHTTPMedia:7,originalBytesPreserved:true,ownerVsAnonymousFullBodyCompared:true,fixtures:'All business resources HTTP-created; one exact SQL person/group/face fixture proves nonempty named-person privacy, not recognition or person CRUD acceptance',pending:'Anonymous upload, full condition combinations, concurrent snapshots/revocation, negative error schema and storage faults remain unverified'});

}catch(error){failure={message:error.message};}
finally{
 try{removePeople();}catch(error){failure??={message:error.message};}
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
 const summary={kind:'partial_shared_search_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Shared search subset; anonymous upload, full filter combinations and concurrency remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
