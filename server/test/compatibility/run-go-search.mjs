/** 通过独立 HTTP 客户端验证旧版元数据搜索条件、分页和权限；只接受归属明确的隔离栈。 */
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
const runID=`search1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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


const assets=[];const protocolEvidence=[];const fixtureGroups=[];const fixtureStacks=[];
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
try{
 const adminCredentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const registration={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,registration,adminToken)).body;users.push({id:user.id,cluster:user.clusterGroupId});actors.push({...((await request('login-'+suffix,'POST','/api/auth/login',201,registration)).body),id:user.id});}const [a,b]=actors;
 const media=[];for(const [name,actor,visibility] of [['École',a,'timeline'],['rain',a,'timeline'],['archive',a,'archive'],['hidden',a,'hidden'],['locked',a,'locked'],['other',b,'timeline']]){const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="#2171b5"/><desc>${runID}-${name}</desc></svg>`);const result=await upload('search-upload-'+name,actor.accessToken,bytes,name+'.svg',201,{visibility});assets.push(result.id);await metadata(result.id,actor.id);media.push({id:result.id,owner:actor.id,bytes,name});}const [first,second,archive,hidden,locked,other]=media;
 // 只向本轮 HTTP 上传资产写入精确 EXIF 夹具；这不是元数据写接口或 EXIF 提取完整性验收。
 sql(`UPDATE asset_exif SET city='Paris',country='France',make='Apple',model='iPhone',"lensModel"='wide',description='Café school',rating=5 WHERE "assetId"=${uuid(first.id)}; UPDATE asset SET "isFavorite"=true WHERE id=${uuid(first.id)}; UPDATE asset_exif SET city=NULL,rating=2 WHERE "assetId"=${uuid(second.id)};`);
 /** search 对 token 的 body 查询，expectedIDs 精确比较 UUID 集合，返回完整分页供额外协议断言。 */
 async function search(label,body,expectedIDs,token=a.accessToken){const result=(await request('search-'+label,'POST','/api/search/metadata',200,body,token)).body;assert.equal(result.assets.total,result.assets.items.length);assert.equal(result.assets.count,result.assets.items.length);assert.deepEqual(result.assets.items.map(i=>i.id).sort(),[...expectedIDs].sort(),label);assert.deepEqual(result.albums,{total:0,count:0,items:[],facets:[]});assert.deepEqual(result.assets.facets,[]);for(const item of result.assets.items){assert(!Object.hasOwn(item,'owner'));assert(!Object.hasOwn(item,'tags'));assert(!Object.hasOwn(item,'taskStatuses'));assert(Array.isArray(item.people));}return result;}
 const normal=[first.id,second.id,archive.id,hidden.id];
 const initial=await search('default',{},normal);assert.equal(initial.assets.nextPage,null);assert.equal(initial.assets.nextCursor,null);assert(initial.assets.items.every(i=>!Object.hasOwn(i,'exifInfo')));
 await search('other-owner',{},[other.id],b.accessToken);await search('admin-no-bypass',{},[],adminToken);
 await search('unknown-root-dropped',{something:'ignored',Size:0},normal);
 await search('id',{id:first.id},[first.id]);await search('no-id',{id:'00000000-0000-4000-8000-000000000001'},[]);
 await search('accent-name',{originalFileName:'  ecole  '},[first.id]);await search('accent-description',{description:'cafe'},[first.id]);await search('sql-looking-name',{originalFileName:"' OR true --"},[]);
 await search('favorite',{isFavorite:true},[first.id]);await search('not-favorite',{isFavorite:false},[second.id,archive.id,hidden.id]);await search('type',{type:'VIDEO'},[]);
 for(const visibility of ['timeline','archive','hidden'])await search('visibility-'+visibility,{visibility},media.filter(m=>m.owner===a.id&&(visibility==='timeline'?['École','rain'].includes(m.name):m.name===visibility)).map(m=>m.id));
 const page=await search('page-one',{size:1,order:'asc'},[[...normal].sort()[0]]);assert.equal(page.assets.nextPage,'2');const page2=await search('page-two',{size:1,page:2,order:'asc'},[[...normal].sort()[1]]);assert.equal(page2.assets.nextPage,'3');await search('page-beyond',{size:1,page:10},[]);
 const exif=await search('with-exif',{id:first.id,withExif:true},[first.id]);assert.equal(exif.assets.items[0].exifInfo.city,'Paris');assert.equal(exif.assets.items[0].exifInfo.rating,5);
 for(const [field,value] of [['city','Paris'],['country','France'],['make','Apple'],['model','iPhone'],['lensModel','wide'],['rating',5],['deviceModels',['iPhone']]])await search(field,{[field]:value},[first.id]);
 await search('null-city',{city:null},[second.id,archive.id,hidden.id]);await search('null-rating',{rating:null},[archive.id,hidden.id]);await search('library-null-ignored',{libraryId:null},normal);
 await search('taken-inclusive',{takenAfter:'1970-01-02T12:00:00.000Z',takenBefore:'1970-01-02T12:00:00.000Z'},normal);await search('taken-outside',{takenBefore:'1969-01-01T00:00:00Z'},[]);
 const hash=createHash('sha1').update(first.bytes).digest();await search('checksum-hex',{checksum:hash.toString('hex')},[first.id]);await search('checksum-base64',{checksum:hash.toString('base64')},[first.id]);await search('checksum-prefix',{checksum:hash.toString('hex')+'x'},[first.id]);
 await search('landscape',{orientation:'landscape'},normal);await search('portrait',{orientation:'portrait'},[]);await search('tag-null',{tagIds:null},normal);await search('empty-relations',{tagIds:[],personIds:[],albumIds:[]},normal);await search('no-people',{personIds:['00000000-0000-4000-8000-000000000001']},[]);
 for(const field of ['isEncoded','isMotion','isPanorama','isPhoneVideo','isScreenshot','isDeltaScreenshot','isSteamScreenshot','isSwitchScreenshot','isNintendo3dsScreenshot']){await search(field+'-true',{[field]:true},[]);await search(field+'-false',{[field]:false},normal);}
 await search('resolution',{resolution:'720p'},[]);await search('with-stacked-and-people',{withStacked:false,withPeople:true},normal);await search('preview-ignored',{previewPath:'nonexistent',thumbnailPath:'nonexistent'},normal);await search('encoded-path',{encodedVideoPath:'nonexistent'},[]);
 const album=(await request('search-create-album','POST','/api/albums',201,{albumName:runID,assetIds:[first.id,second.id],albumUsers:[{userId:b.id,role:'viewer'}]},a.accessToken)).body;
 await search('album-shared-scope',{albumIds:[album.id]},[first.id,second.id],b.accessToken);await search('album-duplicate-all',{albumIds:[album.id,album.id]},[]);await search('in-album',{isInAlbum:true},[first.id,second.id]);await search('not-in-album',{isNotInAlbum:true},[archive.id,hidden.id]);await search('explicit-album-ignores-not',{albumIds:[album.id],isNotInAlbum:true},[first.id,second.id]);
 const diverted=await search('album-text',{originalFileName:runID},[first.id,second.id]);const repeat=await search('album-text-repeat',{originalFileName:runID},[first.id,second.id]);assert.deepEqual(diverted.assets.items.map(i=>i.id),repeat.assets.items.map(i=>i.id));await search('album-text-keeps-rating',{originalFileName:runID,rating:5},[first.id]);
 await request('search-album-denied','POST','/api/search/metadata',400,{albumIds:['00000000-0000-4000-8000-000000000001']},a.accessToken);
 await request('search-locked-requires-pin','POST','/api/search/metadata',401,{visibility:'locked'},a.accessToken);await request('search-pin-create','POST','/api/auth/pin-code',204,{pinCode:'123456'},a.accessToken);await request('search-pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'123456'},a.accessToken);await search('locked-own',{visibility:'locked'},[locked.id]);await search('elevated-default',{},[...normal,locked.id]);await request('search-pin-lock','POST','/api/auth/session/lock',204,undefined,a.accessToken);
 await request('search-trash','DELETE','/api/assets',204,{ids:[second.id]},a.accessToken);await search('default-excludes-trashed',{},[first.id,archive.id,hidden.id]);await search('include-deleted',{withDeleted:true},normal);await search('trash-date-implies-deleted',{trashedAfter:'1970-01-01T00:00:00Z'},[second.id]);await search('offline-false',{isOffline:false},[first.id,archive.id,hidden.id]);
 // 分享关系仅用精确 SQL 夹具建立；本轮尚未验收 partner 写接口。
 sql(`INSERT INTO partner ("sharedById","sharedWithId","inTimeline") VALUES (${uuid(a.id)},${uuid(b.id)},true);`);
 await search('partner-timeline',{},[other.id,first.id,archive.id,hidden.id],b.accessToken);
 sql(`UPDATE partner SET "inTimeline"=false WHERE "sharedById"=${uuid(a.id)} AND "sharedWithId"=${uuid(b.id)};`);await search('partner-disabled',{},[other.id],b.accessToken);
 for(const body of [{size:0},{size:'1'},{page:0},{rating:6},{isFavorite:null},{id:'bad'},{albumIds:null},{tagIds:[null]},{deviceModels:[]},{createdAfter:'bad'},{type:'image'}])await request('search-invalid-'+records.length,'POST','/api/search/metadata',400,body,a.accessToken);
 await request('search-no-auth','POST','/api/search/metadata',401,{});
 const readKey=(await request('search-read-key','POST','/api/api-keys',201,{permissions:['asset.read']},a.accessToken)).body;const response=await request('search-read-only-key-album','POST','/api/search/metadata',200,{albumIds:[album.id]},undefined,{'x-api-key':readKey.secret});assert.deepEqual(response.body.assets.items.map(i=>i.id),[first.id]);
 // 真实已上传媒体的只读关系夹具，覆盖非空标签祖先、人物命名、叠放计数和 OCR。
 const tagRoot=randomUUID(),tagChild=randomUUID(),personID=randomUUID(),stackID=randomUUID();fixtureGroups.push(personID);fixtureStacks.push({id:stackID,owner:a.id});
 sql(`INSERT INTO tag (id,"userId",value) VALUES (${uuid(tagRoot)},${uuid(a.id)},'search-root'),(${uuid(tagChild)},${uuid(a.id)},'search-root/child');INSERT INTO tag_closure (id_ancestor,id_descendant) VALUES (${uuid(tagRoot)},${uuid(tagRoot)}),(${uuid(tagRoot)},${uuid(tagChild)}),(${uuid(tagChild)},${uuid(tagChild)});INSERT INTO tag_asset ("assetId","tagId") VALUES (${uuid(first.id)},${uuid(tagChild)});INSERT INTO person_group (id,"clusterGroupId") VALUES (${uuid(personID)},${uuid(users[0].cluster)});INSERT INTO person ("personGroupId","ownerId",name) VALUES (${uuid(personID)},${uuid(a.id)},'search person');INSERT INTO asset_face ("assetId","personGroupId","ownerId","assetVisibility") VALUES (${uuid(first.id)},${uuid(personID)},${uuid(a.id)},'timeline');INSERT INTO stack (id,"ownerId","primaryAssetId") VALUES (${uuid(stackID)},${uuid(a.id)},${uuid(first.id)});UPDATE asset SET "stackId"=${uuid(stackID)} WHERE id IN (${uuid(first.id)},${uuid(archive.id)});INSERT INTO ocr_search ("assetId",text) VALUES (${uuid(first.id)},'成都 都旅 旅游 cafe school');`);
 await search('tag-parent',{tagIds:[tagRoot]},[first.id]);await search('tag-child',{tagIds:[tagChild]},[first.id]);await search('tag-both',{tagIds:[tagRoot,tagChild]},[first.id]);await search('tag-duplicates',{tagIds:[tagChild,tagChild]},[]);await search('tag-null-nonempty',{tagIds:null},[archive.id,hidden.id]);
 const named=await search('person-with-data',{personIds:[personID],withPeople:true},[first.id]);assert.equal(named.assets.items[0].people[0].name,'search person');assert.equal(named.assets.items[0].people[0].id,personID);await search('person-duplicates',{personIds:[personID,personID]},[]);assert.deepEqual((await search('person-hidden-response',{personIds:[personID]},[first.id])).assets.items[0].people,[]);
 const stacked=await search('stack-count-all-visibility',{id:first.id},[first.id]);assert.deepEqual(stacked.assets.items[0].stack,{id:stackID,primaryAssetId:first.id,assetCount:2});await search('stack-excluded',{withStacked:false},[hidden.id]);
 await search('ocr-cjk',{ocr:'成都旅游'},[first.id]);await search('ocr-latin',{ocr:'cafe school'},[first.id]);
 // HTTP 数值可用小数或指数写法表达整数；不能因 Go 的 int 解码规则误拒绝 Zod 接受的值。
 const decimal=await fetch(base+'/api/search/metadata',{method:'POST',headers:{Authorization:`Bearer ${a.accessToken}`,'content-type':'application/json'},body:'{"size":1.0,"page":1e0}',signal:AbortSignal.timeout(10000)});const decimalValue=await decimal.json();records.push({label:'search-integer-number-syntax',method:'POST',path:'/api/search/metadata',status:decimal.status,expectedStatus:200,result:decimal.status===200?'passed':'failed',response:redact(decimalValue)});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(decimal.status,200);assert.equal(decimalValue.assets.items.length,1);
 /** structured 验证 filter/extra 的真实搜索结果及新形状不加载 stack 的原行为，token 默认 actor A。 */
 async function structured(label,filter,expected,extra={},token=a.accessToken){const result=await search('v3-'+label,{filter,...extra},expected,token);assert(result.assets.items.every(i=>i.stack===null));return result;}
 const allA=[first.id,second.id,archive.id,hidden.id];const untagged=[second.id,archive.id,hidden.id];
 const permissiveHash='!'+hash.toString('base64').slice(0,-1);await structured('checksum-node-base64',{checksum:{eq:permissiveHash}},[first.id]);await search('legacy-checksum-node-base64',{checksum:permissiveHash},[first.id]);
 await structured('empty',{},allA);await structured('trash-null',{trashedAt:{eq:null}},[first.id,archive.id,hidden.id]);await structured('trash-not-null',{trashedAt:{ne:null}},[second.id]);await structured('trash-range',{trashedAt:{gte:'1970-01-01T00:00:00Z'}},[second.id]);
 await structured('id-eq',{id:{eq:first.id}},[first.id]);await structured('id-ne',{id:{ne:first.id}},[second.id,archive.id,hidden.id]);await structured('id-contradiction',{id:{eq:first.id,ne:first.id}},[]);
 await structured('library-null',{libraryId:{eq:null}},allA);await structured('library-not-null',{libraryId:{ne:null}},[]);
 await structured('type-in',{type:{in:['IMAGE','VIDEO'],notIn:['VIDEO']}},allA);await structured('type-ne',{type:{ne:'IMAGE'}},[]);
 await structured('null-city',{city:{eq:null}},untagged);await structured('non-null-city',{city:{ne:null}},[first.id]);await structured('city-equality',{city:{eq:'Paris',ne:'paris'}},[first.id]);await structured('city-in',{city:{in:['Paris','London']}},[first.id]);await structured('city-not-in-null-excluded',{city:{notIn:['London']}},[first.id]);
 for(const [operator,value] of [['like','par'],['notLike','london'],['startsWith','pa'],['endsWith','RIS']])await structured('city-'+operator,{city:{[operator]:value}},[first.id]);
 await structured('description-accent',{description:{like:'cafe'}},[first.id]);await structured('filename-exact',{originalFileName:{eq:'École.svg'}},[first.id]);await structured('filename-pattern',{originalFileName:{startsWith:'éco',endsWith:'.svg',notLike:'rain'}},[first.id]);await structured('filename-in',{originalFileName:{in:['École.svg','rain.svg']}},[first.id,second.id]);
 for(const [field,value] of [['make','Apple'],['model','iPhone'],['lensModel','wide'],['country','France']]){await structured(field+'-in',{[field]:{in:[value,'absent']}},[first.id]);await structured(field+'-null',{[field]:{eq:null}},untagged);}
 for(const [operator,value,expected] of [['eq',5,[first.id]],['ne',5,[second.id]],['lt',5,[second.id]],['lte',5,[first.id,second.id]],['gt',2,[first.id]],['gte',2,[first.id,second.id]],['in',[2,5],[first.id,second.id]],['notIn',[5],[second.id]]])await structured('rating-'+operator,{rating:{[operator]:value}},expected);
 await structured('rating-null',{rating:{eq:null}},[archive.id,hidden.id]);await structured('rating-combined',{rating:{gte:2,lte:5,ne:2}},[first.id]);
 sql(`UPDATE asset_exif SET iso=100,"fNumber"=2.8,"focalLength"=50,"exposureTime"='1/125' WHERE "assetId"=${uuid(first.id)};UPDATE asset_exif SET "exposureTime"='0.5' WHERE "assetId"=${uuid(second.id)};`);
 for(const [field,value] of [['iso',100],['fNumber',2.8],['focalLength',50]]){await structured(field+'-eq',{[field]:{eq:value}},[first.id]);await structured(field+'-range',{[field]:{gt:value/2,lt:value*2}},[first.id]);await structured(field+'-in',{[field]:{in:[value,value*3]}},[first.id]);}
 await structured('size-eq',{fileSizeInBytes:{eq:first.bytes.length}},media.filter(m=>allA.includes(m.id)&&m.bytes.length===first.bytes.length).map(m=>m.id));await structured('size-gte',{fileSizeInBytes:{gte:1}},allA);
 await structured('exposure-fraction',{exposureTime:{eq:0.008}},[first.id]);await structured('exposure-approx',{exposureTime:{eq:0.0080000001}},[first.id]);await structured('exposure-ne',{exposureTime:{ne:0.008}},[second.id]);await structured('exposure-range',{exposureTime:{gt:0.1,lte:0.5}},[second.id]);await structured('exposure-in-source-ignored',{exposureTime:{in:[0.008]}},allA);
 for(const field of ['takenAt','createdAt','updatedAt'])await structured(field+'-range',{[field]:{gte:'1970-01-01T00:00:00Z',lt:'2100-01-01T00:00:00Z'}},allA);
 await structured('taken-eq',{takenAt:{eq:'1970-01-02T12:00:00Z'}},allA);await structured('taken-ne',{takenAt:{ne:'1970-01-02T12:00:00Z'}},[]);await structured('checksum-in',{checksum:{in:[hash.toString('hex'),Buffer.alloc(20).toString('base64')]}},[first.id]);await structured('checksum-not-in',{checksum:{notIn:[hash.toString('base64')]}},untagged);
 await structured('favorite',{isFavorite:{eq:true}},[first.id]);await structured('offline',{isOffline:{eq:false}},allA);await structured('no-motion',{isMotion:{eq:false}},allA);await structured('no-encoding',{isEncoded:{eq:false}},allA);await structured('no-encoded-path',{encodedVideoPath:{ne:'absent'}},[]);
 await structured('has-albums',{hasAlbums:{eq:true}},[first.id,second.id]);await structured('no-albums',{hasAlbums:{eq:false}},[archive.id,hidden.id]);await structured('has-tags',{hasTags:{eq:true}},[first.id]);await structured('no-tags',{hasTags:{eq:false}},untagged);await structured('has-people',{hasPeople:{eq:true}},[first.id]);
 for(const field of ['tagIds','personIds','albumIds']){const ids=field==='tagIds'?[tagRoot,tagChild]:field==='personIds'?[personID]:[album.id];await structured(field+'-any',{[field]:{any:ids}},field==='albumIds'?[first.id,second.id]:[first.id]);await structured(field+'-all-dedup',{[field]:{all:[...ids,...ids]}},field==='albumIds'?[first.id,second.id]:[first.id]);await structured(field+'-none',{[field]:{none:ids}},field==='albumIds'?[archive.id,hidden.id]:untagged);}
 await structured('relations-combined',{tagIds:{any:[tagRoot],none:['00000000-0000-4000-8000-000000000001']},personIds:{all:[personID]}},[first.id]);
 const peopleResult=await structured('with-people',{id:{eq:first.id}},[first.id],{withPeople:true,withExif:true});assert.equal(peopleResult.assets.items[0].people[0].name,'search person');assert.equal(peopleResult.assets.items[0].exifInfo.iso,100);await structured('with-stacked-false',{},[second.id,hidden.id],{withStacked:false});
 await structured('ocr-cjk',{ocr:{matches:'成都旅游'}},[first.id]);await structured('orientation',{orientation:{eq:'landscape'}},allA);
 // 分类正例只修改本轮真实资产的派生字段，不当作实际截图识别或视频编码任务验收。
 for(const [field,width,height] of [['isScreenshot',1179,2556],['isDeltaScreenshot',1680,1120],['isSteamScreenshot',2560,1440],['isNintendo3dsScreenshot',400,240]]){sql(`UPDATE asset SET width=${width},height=${height} WHERE id=${uuid(first.id)};`);await structured(field+'-positive',{[field]:{eq:true}},[first.id]);}
 sql(`UPDATE asset SET width=1280,height=720 WHERE id=${uuid(first.id)};UPDATE asset_exif SET make='Nintendo co., ltd' WHERE "assetId"=${uuid(first.id)};`);await structured('switch-positive',{isSwitchScreenshot:{eq:true}},[first.id]);await structured('resolution-positive',{resolution:{eq:'720p'}},[first.id]);
 sql(`UPDATE asset SET type='VIDEO' WHERE id=${uuid(first.id)};UPDATE asset_exif SET make='Apple' WHERE "assetId"=${uuid(first.id)};`);await structured('phone-positive',{isPhoneVideo:{eq:true}},[first.id]);
 sql(`UPDATE asset SET type='IMAGE',width=96,height=64 WHERE id=${uuid(first.id)};UPDATE asset_exif SET "projectionType"='EQUIRECTANGULAR' WHERE "assetId"=${uuid(first.id)};`);await structured('panorama-positive',{isPanorama:{eq:true}},[first.id]);sql(`UPDATE asset_exif SET "projectionType"=NULL WHERE "assetId"=${uuid(first.id)};`);
 const sorted=[...allA].sort();const cursorPage=await structured('cursor-one',{},[sorted[0]],{size:1,orderBy:{direction:'asc'}});assert.equal(cursorPage.assets.nextPage,null);assert.equal(Buffer.from(cursorPage.assets.nextCursor,'base64url').toString(),'{"offset":1}');const cursorPage2=await structured('cursor-two',{},[sorted[1]],{size:1,orderBy:{direction:'asc'},cursor:cursorPage.assets.nextCursor});assert.equal(Buffer.from(cursorPage2.assets.nextCursor,'base64url').toString(),'{"offset":2}');
 const numericPage=await structured('numeric-page',{},[sorted[1]],{size:1,page:2,orderBy:{direction:'asc'},cursor:'ignored-invalid-cursor'});assert.equal(numericPage.assets.nextPage,'3');assert.equal(numericPage.assets.nextCursor,null);await structured('cursor-beyond',{},[],{cursor:Buffer.from('{"offset":100,"unknown":true}').toString('base64url')});await structured('cursor-permissive',{},[sorted[1]],{size:1,orderBy:{direction:'asc'},cursor:'! '+Buffer.from('{"offset":1.0}').toString('base64')+' !'});
 const ratingAsc=await structured('rating-sort-asc',{},allA,{orderBy:{field:'rating',direction:'asc'}});assert.deepEqual(ratingAsc.assets.items.map(i=>i.id),[second.id,first.id,...[archive.id,hidden.id].sort()]);const ratingDesc=await structured('rating-sort-desc',{},allA,{orderBy:{field:'rating'}});assert.deepEqual(ratingDesc.assets.items.map(i=>i.id),[first.id,second.id,...[archive.id,hidden.id].sort().reverse()]);
 const bySize=await structured('size-sort',{},allA,{orderBy:{field:'fileSizeInBytes',direction:'asc'}});const sizes=new Map(media.map(m=>[m.id,m.bytes.length]));assert.deepEqual(bySize.assets.items.map(i=>i.id),[...allA].sort((x,y)=>sizes.get(x)-sizes.get(y)||x.localeCompare(y)));await structured('local-date-sort',{},allA,{orderBy:{field:'localDateTime'}});
 const v3diversion=await structured('directory-text',{originalFileName:{like:runID}},[first.id,second.id]);const v3diversion2=await structured('directory-text-repeat',{originalFileName:{like:runID}},[first.id,second.id]);assert.deepEqual(v3diversion.assets.items.map(i=>i.id),v3diversion2.assets.items.map(i=>i.id));await structured('directory-keeps-operators',{originalFileName:{like:runID,ne:'rain.svg'},rating:{eq:5}},[first.id]);await structured('explicit-album-prevents-text-diversion',{albumIds:{any:[album.id]},originalFileName:{like:runID}},[]);
 // 新建 B 的未分享资产证明：OR 中可读相簿分支不能放开普通分支的 owner/partner 限制。
 const privateBytes=Buffer.from(first.bytes.toString().replace(runID,runID+'-private'));const privateAsset=await upload('v3-private-other',b.accessToken,privateBytes,'private.svg',201);assets.push(privateAsset.id);await metadata(privateAsset.id,b.id);media.push({id:privateAsset.id,owner:b.id,bytes:privateBytes,name:'private'});sql(`UPDATE asset_exif SET city='Paris' WHERE "assetId" IN (${uuid(other.id)},${uuid(privateAsset.id)});`);
 const outsideAlbum=(await request('v3-shared-outside-album','POST','/api/albums',201,{albumName:runID+'outside',assetIds:[other.id],albumUsers:[{userId:a.id,role:'viewer'}]},b.accessToken)).body;
 await structured('mixed-or-scope',{or:[{albumIds:{any:[outsideAlbum.id]}},{city:{eq:'Paris'}}]},[other.id,first.id]);await structured('unconfined-or-cannot-leak',{or:[{city:{eq:'Paris'}},{isFavorite:{eq:true}}]},[first.id]);await structured('all-confined-or',{or:[{albumIds:{any:[outsideAlbum.id]}},{albumIds:{all:[album.id]}}]},[other.id,first.id,second.id]);await structured('top-confinement',{albumIds:{any:[outsideAlbum.id]},or:[{city:{eq:'Paris'}},{isFavorite:{eq:false}}]},[other.id]);await structured('none-not-confinement',{albumIds:{none:[outsideAlbum.id]}},allA);
 await structured('top-visibility-decision',{visibility:{eq:'timeline'},or:[{visibility:{eq:'locked'}}]},[]);await structured('contradictory-visibility',{visibility:{eq:'locked',ne:'locked'}},[]);
 for(const filter of [{visibility:{ne:'hidden'}},{visibility:{in:['timeline','locked']}},{or:[{visibility:{ne:'archive'}},{city:{eq:'Paris'}}]}])await request('search-v3-pin-required','POST','/api/search/metadata',401,{filter},a.accessToken);
 await request('v3-unlock-a','POST','/api/auth/session/unlock',204,{pinCode:'123456'},a.accessToken);await structured('elevated-locked',{visibility:{eq:'locked'}},[locked.id]);await structured('elevated-default',{},[...allA,locked.id]);await request('v3-lock-a','POST','/api/auth/session/lock',204,undefined,a.accessToken);
 sql(`INSERT INTO album_asset ("albumId","assetId") VALUES (${uuid(album.id)},${uuid(locked.id)});`);await request('v3-pin-b','POST','/api/auth/pin-code',204,{pinCode:'123456'},b.accessToken);await request('v3-unlock-b','POST','/api/auth/session/unlock',204,{pinCode:'123456'},b.accessToken);await structured('foreign-locked-never',{albumIds:{any:[album.id]},visibility:{eq:'locked'}},[],{},b.accessToken);await request('v3-lock-b','POST','/api/auth/session/lock',204,undefined,b.accessToken);
 await structured('unknown-operator-dropped',{city:{eq:'Paris',unknown:'ignored'}},[first.id]);await structured('unknown-root-dropped',{},allA,{unknownRoot:true});
 for(const body of [{filter:null},{filter:{unknown:{eq:1}}},{filter:{city:{}}},{filter:{city:{unknown:'only'}}},{filter:{or:[]}},{filter:{or:[{}]}},{filter:{or:[{or:[{id:{eq:first.id}}]}]}},{filter:{id:{eq:null}}},{filter:{city:{in:[]}}},{filter:{rating:{in:[null]}}},{filter:{isFavorite:{ne:true}}},{filter:{albumIds:{all:[]}}},{filter:{visibility:{eq:'bad'}}},{filter:{},visibility:'timeline'},{filter:{},withDeleted:false},{filter:{},order:'asc'},{filter:{},page:null},{orderBy:{},page:1},{filter:{},orderBy:{field:'bad'}},{filter:{},orderBy:null},{filter:{},cursor:null}])await request('search-v3-invalid-'+records.length,'POST','/api/search/metadata',400,body,a.accessToken);
 for(const raw of ['bad','',Buffer.from('{"offset":-1}').toString('base64url'),Buffer.from('{"offset":0.5}').toString('base64url'),Buffer.from('{"offset":"1"}').toString('base64url'),Buffer.from('{}').toString('base64url')]){const invalid=(await request('search-v3-invalid-cursor','POST','/api/search/metadata',400,{filter:{},cursor:raw},a.accessToken)).body;if(raw!=='')assert.equal(invalid.message,'Invalid cursor');}
 const permissionFirst=(await request('search-v3-permission-before-cursor','POST','/api/search/metadata',400,{filter:{albumIds:{none:['00000000-0000-4000-8000-000000000001']}},cursor:'bad'},a.accessToken)).body;assert.match(permissionFirst.message,/album.read/);
 await structured('minute-date',{takenAt:{gte:'1970-01-01T00:00Z'}},allA);await search('legacy-minute-date',{takenAfter:'1970-01-01T00:00Z'},[first.id,archive.id,hidden.id]);
 for(const date of ['1970-01-02T12:00:00,0Z','1970-01-02T12:00:00+24:00','1970-01-02T1:00:00Z'])await request('search-v3-invalid-date','POST','/api/search/metadata',400,{filter:{takenAt:{eq:date}}},a.accessToken);
 // withExif 在新形状是 LEFT JOIN，缺 EXIF 的资产仍返回；旧版 withExif 则排除该资产。
 sql(`DELETE FROM asset_exif WHERE "assetId"=${uuid(hidden.id)};`);const missingExif=await structured('left-join-exif',{},allA,{withExif:true});assert(!Object.hasOwn(missingExif.assets.items.find(i=>i.id===hidden.id),'exifInfo'));await structured('nullable-left-join',{rating:{eq:null}},[archive.id,hidden.id]);const missingSize=await structured('size-null-last',{},allA,{orderBy:{field:'fileSizeInBytes'}});assert.equal(missingSize.assets.items.at(-1).id,hidden.id);
 protocolEvidence.push({kind:'legacy metadata search positive/negative conditions, pagination, PIN, album and partner scope',createdAssets:media.length,fixtureSetup:'HTTP media/users/albums/PIN/key; SQL only precise EXIF, partner, tag/person/stack and OCR fixtures',structuredFilter:'typed conditions, OR scope, cursor/page, ordering and directory text subset exercised; complete contract not accepted',fullEndpointAccepted:false});
}catch(error){failure={message:error.message};}
finally{
 try{
  for(const stack of fixtureStacks)sql(`DELETE FROM stack WHERE id=${uuid(stack.id)} AND "ownerId"=${uuid(stack.owner)};`);
  for(const id of fixtureGroups)sql(`DELETE FROM person_group WHERE id=${uuid(id)};`);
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
 const summary={kind:'partial_search_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'legacy and structured metadata subset; shared-link, complete failure/association/concurrency and performance matrix unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
