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
const runID=`geodata1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

const actors={},media=[],observations=[];const geodataIDs=Array.from({length:25},(_,i)=>1900000000+i);let geodataCreated=false;
/** waitFor 等待原 worker 的真实清理条件，超时保留失败，不替代任务执行。 */
async function waitFor(predicate){const deadline=Date.now()+60000;while(!predicate()){assert(Date.now()<deadline,'Original worker cleanup timed out');await new Promise(resolve=>setTimeout(resolve,250));}}
/** jsonSQL 将本轮公开地名夹具编码为 SQL JSON 常量，不插入请求原文或用户凭据。 */
function jsonSQL(value){return `convert_from(decode('${Buffer.from(JSON.stringify(value)).toString('hex')}','hex'),'UTF8')::jsonb`;}
/** markerIDs 为 label 请求真实地图标记，expectedNames 限定本轮资产标签，验证顺序和全部定位字段。 */
async function markerIDs(label,query,expectedNames,token=actors.owner.token,headers={}){const rows=(await request(label,'GET','/api/map/markers'+query,200,undefined,token,headers)).body;assert.deepEqual(rows.map(r=>r.id),expectedNames.map(name=>media.find(m=>m.name===name).id));for(const row of rows){const item=media.find(m=>m.id===row.id);assert.deepEqual(row,{id:item.id,lat:10+item.index,lon:20+item.index,city:'SyntheticMap1970 '+item.index,state:item.index%2?'Synthetic State':null,country:'Synthetic Country'});}return rows;}
try{
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 for(const label of ['owner','partner','shared','outsider']){const credentials={email:runID+'-'+label+'@example.invalid',password:'SyntheticGeodata1970!',avatarColor:'blue',name:'Geodata 1970 '+label};const user=(await request('create-'+label,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const token=(await request('login-'+label,'POST','/api/auth/login',201,credentials)).body.accessToken;actors[label]={...user,token};}
 const specs=[['own-timeline','owner','timeline'],['own-archive','owner','archive'],['own-hidden','owner','hidden'],['own-locked','owner','locked'],['own-trash','owner','timeline'],['own-no-gps','owner','timeline'],['partner-timeline','partner','timeline'],['partner-archive','partner','archive'],['shared-timeline','shared','timeline'],['shared-archive','shared','archive'],['outsider-timeline','outsider','timeline']];
 for(const[index,[name,who,visibility]]of specs.entries()){
  const bytes=execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e',`require('sharp')({create:{width:48,height:32,channels:3,background:{r:${20+index*20},g:90,b:140}}}).png().toBuffer().then(bytes=>process.stdout.write(bytes));`]);
  const row=await upload('upload-'+name,actors[who].token,bytes,name+'.png',201,{visibility,fileCreatedAt:'1970-01-'+String(index+1).padStart(2,'0')+'T12:00:00.000Z'});assets.push(row.id);await metadata(row.id,actors[who].id);
  const originalPath=sql(`SELECT "originalPath" FROM asset WHERE id=${uuid(row.id)} AND "ownerId"=${uuid(actors[who].id)};`);media.push({id:row.id,name,index,bytes,originalPath,ownerID:actors[who].id});
  // 资产真实上传并完成 metadata 后，设置可辨识的定位/日期夹具；不声称元数据提取或日期修改已验收。
  sql(`UPDATE asset SET "fileCreatedAt"='1970-01-${String(index+1).padStart(2,'0')}T12:00:00Z'::timestamptz WHERE id=${uuid(row.id)} AND "ownerId"=${uuid(actors[who].id)};`);
  if(name!=='own-no-gps')sql(`UPDATE asset_exif SET latitude=${10+index},longitude=${20+index},city='SyntheticMap1970 ${index}',state=${index%2?"'Synthetic State'":'NULL'},country='Synthetic Country' WHERE "assetId"=${uuid(row.id)};`);
 }
 await request('trash-own','DELETE','/api/assets',204,{ids:[media.find(m=>m.name==='own-trash').id]},actors.owner.token);
 await request('partner-shares-to-owner','POST','/api/partners',201,{sharedWithId:actors.owner.id},actors.partner.token);await request('partner-timeline-disabled','PUT','/api/partners/'+actors.partner.id,200,{inTimeline:false},actors.owner.token);
 const sharedAlbum=(await request('shared-album','POST','/api/albums',201,{albumName:runID+' shared',assetIds:media.filter(m=>m.name.startsWith('shared-')).map(m=>m.id),albumUsers:[{userId:actors.owner.id,role:'viewer'}]},actors.shared.token)).body;
 await markerIDs('markers-own-default','',['own-timeline']);await markerIDs('markers-archived-inclusive','?isArchived=true',['own-archive','own-timeline']);await markerIDs('markers-partner-with-disabled-timeline','?withPartners=true',['partner-timeline','own-timeline']);await markerIDs('markers-shared','?withSharedAlbums=true',['shared-timeline','own-timeline']);await markerIDs('markers-all-shared-archive','?withPartners=true&withSharedAlbums=true&isArchived=true',['shared-timeline','partner-timeline','own-archive','own-timeline']);
 await request('favorite-own','PUT','/api/assets/'+media[0].id,200,{isFavorite:true},actors.owner.token);await request('favorite-partner','PUT','/api/assets/'+media[6].id,200,{isFavorite:true},actors.partner.token);
 await markerIDs('markers-favorite-shared','?withPartners=true&withSharedAlbums=true&isFavorite=true',['partner-timeline','own-timeline']);await markerIDs('markers-not-favorite','?withPartners=true&withSharedAlbums=true&isFavorite=false',['shared-timeline']);
 await markerIDs('markers-date-inclusive','?withPartners=true&withSharedAlbums=true&fileCreatedAfter=1970-01-07T12:00:00Z&fileCreatedBefore=1970-01-09T12:00:00Z',['shared-timeline','partner-timeline']);await markerIDs('markers-empty-dates','?fileCreatedAfter=1970-02-01T00:00:00Z',[]);
 await request('remove-album-access','DELETE','/api/albums/'+sharedAlbum.id+'/user/'+actors.owner.id,204,undefined,actors.shared.token);await markerIDs('markers-shared-access-revoked','?withSharedAlbums=true',['own-timeline']);await request('remove-partner-access','DELETE','/api/partners/'+actors.owner.id,204,undefined,actors.partner.token);await markerIDs('markers-partner-access-revoked','?withPartners=true',['own-timeline']);
 // 合成地点 ID 在真实目录之外；存在碰撞时停止，不覆盖任何已有地理记录。
 assert.equal(sql(`SELECT count(*) FROM geodata_places WHERE id IN (${geodataIDs.join(',')});`),'0');assert.equal(sql(`SELECT count(*) FROM fork_geodata_name WHERE "geonameId" IN (${geodataIDs.join(',')});`),'0');
 const geo=geodataIDs.map((id,i)=>({id,name:'SyntheticGeo1970 '+String(i).padStart(2,'0'),latitude:i===24?80:84+i*.001,longitude:i===24?175:170+i*.001,countryCode:i===24?'ZZ':'CN',admin1Name:i%2?'Synthetic Admin':null,admin2Name:i%3?'Synthetic District':null,alternateNames:'SyntheticGeo1970Alias'+i,localizedName:'合成地点'+i,aliases:['合成地点','SyntheticGeo1970Alias'+i,i===2?'ExactGeoAlias':'syntheticGeoAlias']}));
 sql(`BEGIN;INSERT INTO geodata_places(id,name,latitude,longitude,"countryCode","modificationDate","admin1Name","admin2Name","alternateNames")SELECT (x->>'id')::int,x->>'name',(x->>'latitude')::float8,(x->>'longitude')::float8,x->>'countryCode','1970-01-01',x->>'admin1Name',x->>'admin2Name',x->>'alternateNames' FROM jsonb_array_elements(${jsonSQL(geo)})x;INSERT INTO fork_geodata_name("geonameId",kind,scope,name,country,state,"localizedName",aliases) SELECT (x->>'id')::int,'city','country',x->>'name','China',x->>'admin1Name',x->>'localizedName',ARRAY(SELECT jsonb_array_elements_text(x->'aliases')) FROM jsonb_array_elements(${jsonSQL(geo)})x;COMMIT;`);geodataCreated=true;
 const names=await request('localized-catalog','GET','/api/map/fork/localized-names',200,undefined,actors.owner.token);assert.equal(names.headers.get('cache-control'),'private, no-cache');assert.equal(names.body.length,Number(sql('SELECT count(*) FROM fork_geodata_name;')));assert.deepEqual(names.body.filter(r=>geodataIDs.includes(r.geonameId)).map(r=>r.geonameId),geodataIDs);assert(names.body.every((r,i,all)=>i===0||all[i-1].kind<r.kind||all[i-1].kind===r.kind&&all[i-1].geonameId<r.geonameId));
 for(const name of ['SyntheticGeo1970Alias0','syntheticgeo1970alias0','ExactGeoAlias','exactgeoalias','合成地点','SyntheticGeo1970 00','zzqNoGeodata1970zzq',''])for(const localized of [false,true]){const path=localized?'/api/map/fork/search-places':'/api/search/places';const rows=(await request((localized?'localized-':'original-')+name,'GET',path+'?name='+encodeURIComponent(name),200,undefined,actors.owner.token)).body;assert(rows.length<=20);assert.equal(new Set(rows.map(r=>r.name)).size,rows.length);if(localized&&name==='合成地点')assert.deepEqual(rows.map(r=>r.name),geo.slice(0,20).map(r=>r.name));if(localized&&name==='ExactGeoAlias')assert.equal(rows[0].name,geo[2].name);}
 for(const[label,query,expected]of [['nearest-known','lat=84&lon=170',{city:geo[0].name,state:null,country:'China'}],['nearest-unknown-country','lat=80&lon=175',{city:geo[24].name,state:null,country:null}],['country-fallback','lat=-25&lon=134',{city:null,state:null,country:'Australia'}],['ocean','lat=-50&lon=-150',{city:null,state:null,country:null}]]){assert.deepEqual((await request('reverse-'+label,'GET','/api/map/reverse-geocode?'+query,200,undefined,actors.owner.token)).body,[expected]);}
 for(const query of ['lat=&lon=','lat=0x54&lon=0xaa','lat=90&lon=180','lat=-90&lon=-180','lat=1e1&lon=2e1'])await request('reverse-coerce-'+query,'GET','/api/map/reverse-geocode?'+query,200,undefined,actors.owner.token);
 for(const query of ['', 'lat=NaN&lon=bad','lat=91&lon=-181','lat=-91&lon=181','lat=Infinity&lon=-Infinity','lat=1&lat=2&lon=3'])await request('reverse-invalid-'+query,'GET','/api/map/reverse-geocode'+(query?'?'+query:''),400,undefined,actors.owner.token);
 for(const query of ['isArchived=TRUE','isFavorite=1','withPartners=yes','withSharedAlbums=','isArchived=true&isArchived=false','fileCreatedAfter=bad','fileCreatedBefore=1970-02-30T00:00:00Z','fileCreatedAfter=x&fileCreatedAfter=y'])await request('markers-invalid-'+query,'GET','/api/map/markers?'+query,400,undefined,actors.owner.token);
 for(const path of ['/api/map/fork/search-places','/api/search/places'])for(const query of ['', '?name=a&name=b'])await request('place-invalid-'+path+query,'GET',path+query,400,undefined,actors.owner.token);
 const endpoints=[['/api/map/fork/localized-names','map.search'],['/api/map/fork/search-places?name=合成地点','map.search'],['/api/map/markers','map.read'],['/api/map/reverse-geocode?lat=84&lon=170','map.search'],['/api/search/places?name=SyntheticGeo1970','asset.read']];const keys={};for(const scope of ['map.search','map.read','asset.read','user.read'])keys[scope]=(await request('key-'+scope,'POST','/api/api-keys',201,{name:runID+' '+scope,permissions:[scope]},actors.owner.token)).body.secret;
 for(const[path,scope]of endpoints){await request('anonymous-'+path,'GET',path,401);await request('wrong-scope-'+path,'GET',path,403,undefined,undefined,{'x-api-key':keys['user.read']});await request('exact-scope-'+path,'GET',path,200,undefined,undefined,{'x-api-key':keys[scope]});}
 const share=(await request('share-link','POST','/api/shared-links',201,{type:'INDIVIDUAL',assetIds:[media[0].id]},actors.owner.token)).body;const shareKey=share.key.replaceAll('+','-').replaceAll('/','_').replace(/=+$/,'');for(const[path]of endpoints)await request('share-denied-'+path,'GET',path+(path.includes('?')?'&':'?')+'key='+shareKey,403);
 for(const item of media){const actual=execFileSync('docker',['exec',identity.project+'-worker-1','cat',item.originalPath]);assert.deepEqual(actual,item.bytes);}
 observations.push({label:'map-permissions-and-files',actualHTTPMedia:11,ownerAndSharedArchiveRules:true,partnerInTimelineFalseStillIncluded:true,revokedRelationshipsDisappear:true,hiddenLockedTrashAndNoGPSExcluded:true,inclusiveDatesAndFavoriteVerified:true,originalBytesUnchanged:true});observations.push({label:'geodata',controlledPlaces:25,localizedLimitAndExactAliasVerified:true,nearestKnownAndUnknownCountryVerified:true,actualCountryBoundaryAndOceanVerified:true,actualCountryResource:true});
}catch(error){failure={message:error.message};}
finally{
 try{if(geodataCreated){assert.equal(sql(`SELECT count(*) FROM geodata_places WHERE id IN (${geodataIDs.join(',')}) AND name LIKE 'SyntheticGeo1970 %';`),'25');sql(`BEGIN;DELETE FROM fork_geodata_name WHERE "geonameId" IN (${geodataIDs.join(',')});DELETE FROM geodata_places WHERE id IN (${geodataIDs.join(',')}) AND name LIKE 'SyntheticGeo1970 %';COMMIT;`);}for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor(()=>sql(`SELECT count(*) FROM "user" WHERE id=${uuid(user.id)};`)==='0');}if(users.length){const ids=users.map(u=>uuid(u.id)).join(',');assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM api_key WHERE "userId" IN (${ids});`),'0');}for(const item of media){try{execFileSync('docker',['exec',identity.project+'-worker-1','test','-e',item.originalPath],{stdio:'pipe'});throw Error('Original fixture remains');}catch(error){assert.equal(error.status,1);}}assert.equal(sql(`SELECT count(*) FROM geodata_places WHERE id IN (${geodataIDs.join(',')});`),'0');cleanup={remainingUsers:0,remainingAssets:0,remainingKeys:0,remainingGeodata:0,remainingOriginalFiles:0};}catch(error){failure??={message:error.message};cleanup={error:error.message};}
 writeFileSync(resolve(output,'observations.json'),JSON.stringify(observations,null,2));const summary={kind:'geodata_http_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Map and place subset; controlled SQL EXIF/geodata fixtures are not geodata import or GPS extraction acceptance'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
