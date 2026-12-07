/** 通过独立 HTTP 客户端验证面孔 CRUD、真实人物分页和缩略图闭环；只接受归属明确的隔离栈。 */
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
const runID=`faces1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
function sql(statement){return execFileSync('docker',['exec','-i','-e','PGOPTIONS=-c default_transaction_read_only=on',`${identity.project}-database-1`,'psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}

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

const keys=[];const thumbnails=[];const originalFiles=[];

/** waitThumbnail 等待本轮 actor/person 的真实派生 JPEG，HTTP 字节须匹配磁盘，Sharp 独立解码尺寸与格式。 */
async function waitThumbnail(person,actor,stage='ready'){
 const deadline=Date.now()+60000;let path;
 while(true){path=sql(`SELECT "thumbnailPath" FROM person WHERE "ownerId"=${uuid(actor.id)} AND "personGroupId"=${uuid(person.id)};`);if(path)break;assert(Date.now()<deadline,'Person thumbnail worker did not persist a file');await new Promise(resolve=>setTimeout(resolve,250));}
 assert(path.startsWith('/data/thumbs/'+actor.id+'/'));assert(path.endsWith('/'+person.id+'.jpeg'));
 const response=await fetch(base+'/api/people/'+person.id+'/thumbnail',{headers:{Authorization:`Bearer ${actor.accessToken}`},signal:AbortSignal.timeout(10000)});const bytes=Buffer.from(await response.arrayBuffer());records.push({label:'thumbnail-'+person.id,method:'GET',path:'/api/people/'+person.id+'/thumbnail',status:response.status,expectedStatus:200,result:response.status===200?'passed':'failed'});
 assert.equal(response.status,200);assert.equal(response.headers.get('content-type'),'image/jpeg');assert(response.headers.get('cache-control')?.includes('private'));
 const decoded=JSON.parse(execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e','const fs=require("fs"),sharp=require("sharp"),crypto=require("crypto");const bytes=fs.readFileSync(process.argv[1]);sharp(bytes).metadata().then(m=>process.stdout.write(JSON.stringify({format:m.format,width:m.width,height:m.height,hash:crypto.createHash("sha256").update(bytes).digest("hex")})));',path],{encoding:'utf8'}));
 assert.equal(decoded.format,'jpeg');assert(decoded.width>0&&decoded.height>0);assert.equal(createHash('sha256').update(bytes).digest('hex'),decoded.hash);
 const result={personID:person.id,stage,path,...decoded};thumbnails.push(result);writeFileSync(resolve(output,'thumbnails.json'),JSON.stringify(thumbnails,null,2));return result;
}

/** createFace 以 actor 的公开 HTTP 新增 asset/person 框，返回按 x 排序后匹配实际输入的面孔收据。 */
async function createFace(label,actor,person,asset,x,y,width=20,height=16,extra={}){
 await request(label,'POST','/api/faces',201,{personId:person.id,assetId:asset.id,imageWidth:120,imageHeight:80,x,y,width,height,...extra},actor.accessToken);
 const faces=(await request(label+'-get','GET','/api/faces?id='+asset.id,200,undefined,actor.accessToken)).body;
 const face=faces.find(f=>f.person?.id===person.id&&f.boundingBoxX1===x&&f.boundingBoxY1===y&&f.boundingBoxX2===x+width&&f.boundingBoxY2===y+height);assert(face,'Actual face does not match the posted box');assert.equal(face.sourceType,'manual');return face;
}

try{
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('user-create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actors.push({...((await request('user-login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id});}const[a,b]=actors;
 const media=[];for(const[name,actor,visibility,color]of[['one',a,'timeline','#c42724'],['two',a,'timeline','#2474c4'],['foreign',b,'timeline','#31b638'],['locked',a,'locked','#8a2be2']]){
  const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="80"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="120" height="80" fill="${color}"/><rect x="60" y="20" width="30" height="30" fill="#efbe12"/><desc>${runID}-${name}</desc></svg>`);
  const created=await upload('upload-'+name,actor.accessToken,bytes,name+'.svg',201,{visibility});assets.push(created.id);await metadata(created.id,actor.id);
  const originalPath=sql(`SELECT "originalPath" FROM asset WHERE id=${uuid(created.id)} AND "ownerId"=${uuid(actor.id)};`);assert(originalPath.startsWith('/data/upload/'+actor.id+'/'));originalFiles.push(originalPath);
  const deadline=Date.now()+60000;while(sql(`SELECT count(*) FROM asset_file WHERE "assetId"=${uuid(created.id)} AND type='thumbnail' AND NOT "isEdited";`)==='0'){assert(Date.now()<deadline,'Original asset thumbnail did not complete');await new Promise(resolve=>setTimeout(resolve,250));}
  media.push({id:created.id,bytes,ownerID:actor.id});
 }
 const[one,two,foreign,locked]=media;assert.equal(sql(`SELECT count(*) FROM asset WHERE id IN (${assets.map(uuid).join(',')}) AND "fileCreatedAt">='1970-01-01T00:00:00Z' AND "fileCreatedAt"<'1971-01-01T00:00:00Z';`),'4');
 const people=[];for(const[name,actor,extra]of[['Élodie',a,{isFavorite:true}],['Bob',a,{}],['Hidden',a,{isHidden:true}],['',a,{}],['Foreign',b,{}]])people.push((await request('person-create-'+people.length,'POST','/api/people',201,{name,...extra},actor.accessToken)).body);
 const[alpha,beta,hidden,unnamed,other]=people;
 assert.deepEqual((await request('faces-initial','GET','/api/faces?id='+one.id,200,undefined,a.accessToken)).body,[]);
 await request('face-query-uppercase-resource','GET','/api/faces?id='+one.id.toUpperCase(),400,undefined,a.accessToken);
 const f1=await createFace('face-first',a,alpha,one,10,10);const alphaThumbnail=await waitThumbnail(alpha,a);
 const f2=await createFace('face-second-same-asset',a,alpha,one,70,30);const f3=await createFace('face-second-asset',a,alpha,two,25,20);
 assert.deepEqual((await request('statistics-distinct-assets','GET','/api/people/'+alpha.id+'/statistics',200,undefined,a.accessToken)).body,{assets:2});
 await createFace('face-hidden-person',a,hidden,one,40,40);await createFace('face-unnamed-one',a,unnamed,one,1,1);
 let page=(await request('people-minimum-faces','GET','/api/people',200,undefined,a.accessToken)).body;assert.equal(page.total,2);assert.equal(page.hidden,1);assert.deepEqual(page.people.map(p=>p.id),[alpha.id]);
 await createFace('face-unnamed-two',a,unnamed,one,2,2);await createFace('face-unnamed-three',a,unnamed,one,3,3);
 page=(await request('people-visible-paging','GET','/api/people?size=1',200,undefined,a.accessToken)).body;assert.equal(page.total,3);assert.equal(page.hidden,1);assert.deepEqual(page.people.map(p=>p.id),[alpha.id]);assert.equal(page.hasNextPage,true);
 page=(await request('people-page-two','GET','/api/people?page=2&size=1',200,undefined,a.accessToken)).body;assert.deepEqual(page.people.map(p=>p.id),[unnamed.id]);assert.equal(page.hasNextPage,false);
 page=(await request('people-with-hidden','GET','/api/people?withHidden=true',200,undefined,a.accessToken)).body;assert.deepEqual(page.people.map(p=>p.id),[alpha.id,unnamed.id,hidden.id]);
 assert.deepEqual((await request('people-name-unaccent','GET','/api/people?name=Elodie',200,undefined,a.accessToken)).body.people.map(p=>p.id),[alpha.id]);
 assert.deepEqual((await request('people-hidden-filter','GET','/api/people?isHidden=true',200,undefined,a.accessToken)).body.people.map(p=>p.id),[hidden.id]);
 const album=(await request('album-shared-create','POST','/api/albums',201,{albumName:runID,assetIds:[one.id],albumUsers:[{userId:b.id,role:'editor'}]},a.accessToken)).body;
 assert((await request('album-shared-faces','GET','/api/faces?id='+one.id,200,undefined,b.accessToken)).body.every(f=>f.person===null));
 const input={personId:other.id,assetId:one.id,imageWidth:120,imageHeight:80,x:5,y:5,width:20,height:20};
 await request('album-editor-cannot-create','POST','/api/faces',400,input,b.accessToken);
 await request('cross-owner-person-create','POST','/api/faces',400,{...input,personId:other.id,assetId:one.id},a.accessToken);
 await request('locked-cannot-create','POST','/api/faces',400,{...input,personId:alpha.id,assetId:locked.id},a.accessToken);
 for(const actor of [b,{accessToken:adminToken}]){await request('foreign-delete-'+records.length,'DELETE','/api/faces/'+f1.id,400,{force:true},actor.accessToken);await request('foreign-reassign-'+records.length,'PUT','/api/faces/'+other.id,400,{id:f1.id},actor.accessToken);}
 await request('reassign-target-route-person','PUT','/api/faces/'+beta.id,200,{id:f1.id},a.accessToken);await waitThumbnail(beta,a);
 assert.equal(sql(`SELECT "personGroupId" FROM asset_face WHERE id=${uuid(f1.id)};`),beta.id);
 assert.equal(sql(`SELECT "faceAssetId" FROM person WHERE "ownerId"=${uuid(a.id)} AND "personGroupId"=${uuid(beta.id)};`),f1.id);
 assert.notEqual(sql(`SELECT "faceAssetId" FROM person WHERE "ownerId"=${uuid(a.id)} AND "personGroupId"=${uuid(alpha.id)};`),f1.id);
 assert.equal((await request('reassigned-face-person','GET','/api/faces?id='+one.id,200,undefined,a.accessToken)).body.find(f=>f.id===f1.id).person.id,beta.id);
 await request('feature-asset-update','PATCH','/api/people/'+alpha.id,200,{featureFaceAssetId:two.id},a.accessToken);
 assert.equal(sql(`SELECT "faceAssetId" FROM person WHERE "ownerId"=${uuid(a.id)} AND "personGroupId"=${uuid(alpha.id)};`),f3.id);
 // 第二份原片的框为蓝色，第一份框为红/黄；独立解码确认特征图实际更新，不能仅观察已有 path 非空。
 const featureDeadline=Date.now()+60000;
 while(true){const channels=JSON.parse(execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e','const sharp=require("sharp");sharp(process.argv[1]).stats().then(s=>process.stdout.write(JSON.stringify(s.channels.map(c=>c.mean))));',alphaThumbnail.path],{encoding:'utf8'}));if(channels[2]>channels[0]&&channels[2]>channels[1])break;assert(Date.now()<featureDeadline,'Feature thumbnail did not change to the second asset');await new Promise(resolve=>setTimeout(resolve,250));}
 await waitThumbnail(alpha,a,'feature-two');
 await createFace('face-negative-extent',a,beta,one,-10,-5,-4,0,{userId:b.id});
 for(const change of [{imageWidth:'120'},{x:1.5},{height:null},{personId:null},{userId:null}])await request('create-invalid-'+records.length,'POST','/api/faces',400,{...input,personId:alpha.id,assetId:one.id,...change},a.accessToken);
 for(const body of [{},{force:null},{force:'false'}])await request('delete-invalid-'+records.length,'DELETE','/api/faces/'+f2.id,400,body,a.accessToken);
 await request('uppercase-face-delete','DELETE','/api/faces/'+f2.id.toUpperCase(),400,{force:false},a.accessToken);
 for(const query of ['', '?id=bad','?id='+one.id+'&id='+two.id])await request('face-query-invalid-'+records.length,'GET','/api/faces'+query,400,undefined,a.accessToken);
 await request('soft-delete','DELETE','/api/faces/'+f2.id,204,{force:false},a.accessToken);assert.equal(sql(`SELECT count(*) FROM asset_face WHERE id=${uuid(f2.id)} AND "deletedAt" IS NOT NULL;`),'1');
 assert(!(await request('soft-delete-hidden','GET','/api/faces?id='+one.id,200,undefined,a.accessToken)).body.some(f=>f.id===f2.id));
 await request('soft-deleted-reassign-source-error','PUT','/api/faces/'+beta.id,500,{id:f2.id},a.accessToken);
 await request('force-after-soft','DELETE','/api/faces/'+f2.id,204,{force:true},a.accessToken);assert.equal(sql(`SELECT count(*) FROM asset_face WHERE id=${uuid(f2.id)};`),'0');
 await request('force-again-denied','DELETE','/api/faces/'+f2.id,400,{force:true},a.accessToken);
 for(const permission of ['face.create','face.read','face.update','face.delete']){
  const key=(await request('key-create-'+permission,'POST','/api/api-keys',201,{name:runID,permissions:[permission]},a.accessToken)).body;keys.push({id:key.id,token:a.accessToken});const headers={'x-api-key':key.secret};
  await request('key-read-'+permission,'GET','/api/faces?id='+one.id,permission==='face.read'?200:403,undefined,undefined,headers);
  if(permission==='face.create')await request('key-create-without-asset-person-scopes','POST','/api/faces',201,{...input,personId:beta.id,assetId:two.id},undefined,headers);
  if(permission==='face.update')await request('key-move-without-person-scopes','PUT','/api/faces/'+beta.id,200,{id:f1.id},undefined,headers);
  if(permission==='face.delete')await request('key-delete-without-asset-scopes','DELETE','/api/faces/'+f3.id,204,{force:true},undefined,headers);
 }
 const lockedFace=(await request('face-before-asset-lock','GET','/api/faces?id='+two.id,200,undefined,a.accessToken)).body.find(f=>f.person?.id===beta.id);
 assert(lockedFace);
 assert.deepEqual((await request('statistics-before-asset-lock','GET','/api/people/'+beta.id+'/statistics',200,undefined,a.accessToken)).body,{assets:2});
 // 原单项更新先提交锁定，再因响应详情的 asset.read 拒绝返回 400；必须独立回读确认已写入。
 await request('lock-owned-asset-readback-denied','PATCH','/api/assets/'+two.id,400,{visibility:'locked'},a.accessToken);
 assert.equal(sql(`SELECT visibility FROM asset WHERE id=${uuid(two.id)};`),'locked');
 await request('locked-asset-face-read-denied','GET','/api/faces?id='+two.id,400,undefined,a.accessToken);
 assert.deepEqual((await request('statistics-after-asset-lock','GET','/api/people/'+beta.id+'/statistics',200,undefined,a.accessToken)).body,{assets:1});
 // 原 face.delete 只检查资产 owner，与需要 PIN 的 asset.update/read 边界不同。
 await request('locked-asset-face-soft-delete','DELETE','/api/faces/'+lockedFace.id,204,{force:false},a.accessToken);
 await request('locked-asset-face-force-delete','DELETE','/api/faces/'+lockedFace.id,204,{force:true},a.accessToken);
 // 人物派生图删除不删除资产或面孔；组 FK 仅令仍存在的面孔 groupId 变为空。
 const betaFile=thumbnails.find(t=>t.personID===beta.id).path;
 await request('delete-person-with-thumbnail','DELETE','/api/people/'+beta.id,204,undefined,a.accessToken);
 execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -f "$1"','thumbnail-deletion-check',betaFile]);
 assert.equal(sql(`SELECT count(*) FROM asset_face WHERE id=${uuid(f1.id)} AND "personGroupId" IS NULL;`),'1');
 const firstUnassigned=(await request('deleted-person-face-retained','GET','/api/faces?id='+one.id,200,undefined,a.accessToken)).body.find(f=>f.id===f1.id);assert(firstUnassigned);assert.equal(firstUnassigned.person,null);
 for(const mediaItem of media){const path=sql(`SELECT "originalPath" FROM asset WHERE id=${uuid(mediaItem.id)} AND "ownerId"=${uuid(mediaItem.ownerID)};`);assert(path.startsWith('/data/upload/'+mediaItem.ownerID+'/'));const hash=execFileSync('docker',['exec',identity.project+'-worker-1','sha1sum',path],{encoding:'utf8'}).split(' ')[0];assert.equal(hash,createHash('sha1').update(mediaItem.bytes).digest('hex'));}
 await request('anonymous-face-list','GET','/api/faces?id='+one.id,401);await request('anonymous-face-create','POST','/api/faces',401,input);
 // 人物名称搜索不要求最小面孔数；建议只看本人 timeline EXIF，不能由共享相册扩大范围。
 const sd='/api/search/';assert.deepEqual((await request('discovery-person-accent','GET',sd+'person?name=Elodie',200,undefined,a.accessToken)).body.map(p=>p.id),[alpha.id]);assert.deepEqual((await request('discovery-person-hidden-excluded','GET',sd+'person?name=Hidden',200,undefined,a.accessToken)).body,[]);assert.deepEqual((await request('discovery-person-hidden-included','GET',sd+'person?name=Hidden&withHidden=true',200,undefined,a.accessToken)).body.map(p=>p.id),[hidden.id]);assert.deepEqual((await request('discovery-person-other-owner','GET',sd+'person?name=Elodie',200,undefined,b.accessToken)).body,[]);
 for(const query of['person','person?name=a&name=b','person?name=x&withHidden=TRUE','person?name=x&withHidden=true&withHidden=false'])await request('discovery-invalid-'+records.length,'GET',sd+query,400,undefined,a.accessToken);
 // 三条已完成元数据提取的合成资产，WHERE 同时限定原所有者和本轮 UUID；EXIF 修改仅作为独立查询夹具。
 for(const [asset,owner,country]of[[one,a,'China'],[locked,a,'HiddenCountry1970'],[foreign,b,'ForeignCountry1970']]){const statement=`UPDATE asset_exif SET country='${country}',state='Sichuan1970',city='Chengdu1970',make='SyntheticMake1970',model='SyntheticModel1970',"lensModel"='SyntheticLens1970' WHERE "assetId"=${uuid(asset.id)} AND EXISTS(SELECT 1 FROM asset WHERE id=${uuid(asset.id)} AND "ownerId"=${uuid(owner.id)});`;execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,stdio:['pipe','pipe','pipe']});}
 for(const[type,value]of[['country','China'],['state','Sichuan1970'],['city','Chengdu1970'],['camera-make','SyntheticMake1970'],['camera-model','SyntheticModel1970'],['camera-lens-model','SyntheticLens1970']])assert.deepEqual((await request('discovery-suggestion-'+type,'GET',sd+'suggestions?type='+type,200,undefined,a.accessToken)).body,[value]);
 assert.deepEqual((await request('discovery-no-album-scope','GET',sd+'suggestions?type=country',200,undefined,b.accessToken)).body,['ForeignCountry1970']);assert.deepEqual((await request('discovery-admin-no-bypass','GET',sd+'suggestions?type=country&includeNull=true',200,undefined,adminToken)).body,[null]);assert.deepEqual((await request('discovery-null-appended','GET',sd+'suggestions?type=city&country=China&state=Sichuan1970&includeNull=true',200,undefined,a.accessToken)).body,['Chengdu1970',null]);assert.deepEqual((await request('discovery-country-filter','GET',sd+'suggestions?type=city&country=Missing1970',200,undefined,a.accessToken)).body,[]);assert.deepEqual((await request('discovery-camera-filter','GET',sd+'suggestions?type=camera-model&make=Missing1970',200,undefined,a.accessToken)).body,[]);
 for(const query of['suggestions','suggestions?type=wrong','suggestions?type=city&country=a&country=b','suggestions?type=city&includeNull=TRUE','suggestions?type=city&includeNull=true&includeNull=false'])await request('discovery-invalid-'+records.length,'GET',sd+query,400,undefined,a.accessToken);
 await request('discovery-person-anonymous','GET',sd+'person?name=x',401);await request('discovery-suggestions-anonymous','GET',sd+'suggestions?type=country',401);
 for(const permission of['person.read','asset.read']){const key=(await request('discovery-key-create-'+permission,'POST','/api/api-keys',201,{name:runID,permissions:[permission]},a.accessToken)).body;keys.push({id:key.id,token:a.accessToken});await request('discovery-key-person-'+permission,'GET',sd+'person?name=Elodie',permission==='person.read'?200:403,undefined,undefined,{'x-api-key':key.secret});await request('discovery-key-suggestions-'+permission,'GET',sd+'suggestions?type=country',permission==='asset.read'?200:403,undefined,undefined,{'x-api-key':key.secret});await request('discovery-key-cities-'+permission,'GET','/api/search/cities',permission==='asset.read'?200:403,undefined,undefined,{'x-api-key':key.secret});for(const kind of['random','large-assets'])await request('discovery-key-'+kind+'-'+permission,'POST','/api/search/'+kind,permission==='asset.read'?200:403,{},undefined,{'x-api-key':key.secret});}
 // 统计不沿用列表的目录文字分流或分页；旧相册条件仍限本人/伙伴，新相册条件先授权再扩大分支范围。
 /** countResult 对 actor/body 执行真实统计，核对 count 全量值；status 用于明确授权失败。 */
 async function countResult(label,actor,body,total,status=200){const result=(await request('count-'+label,'POST','/api/search/statistics',status,body,actor.accessToken)).body;if(status===200)assert.deepEqual(result,{total});return result;}
 await countResult('legacy-owner',a,{},1);await countResult('structured-owner',a,{filter:{}},1);await countResult('legacy-other-owner',b,{},1);await countResult('admin-empty',{accessToken:adminToken},{},0);
 await countResult('ignored-result-fields',a,{size:null,page:'wrong',withDeleted:true,withExif:'wrong',withPeople:null,id:'wrong',orderBy:null,cursor:null},1);
 await countResult('legacy-country',a,{country:'China'},1);await countResult('structured-country',a,{filter:{country:{eq:'China'}}},1);await countResult('legacy-description-no-album-rewrite',a,{description:runID},0);await countResult('structured-description-no-album-rewrite',a,{filter:{description:{like:runID}}},0);
 await countResult('legacy-shared-album-stays-in-universe',b,{albumIds:[album.id]},0);await countResult('structured-shared-album',b,{filter:{albumIds:{any:[album.id]}}},1);await countResult('structured-universe-plus-album-or',b,{filter:{or:[{albumIds:{any:[album.id]}},{country:{eq:'ForeignCountry1970'}}]}},2);
 const missingAlbum=randomUUID();await countResult('legacy-missing-album-empty',a,{albumIds:[missingAlbum]},0);await countResult('structured-missing-album-denied',a,{filter:{albumIds:{any:[missingAlbum]}}},undefined,400);
 await countResult('legacy-locked-needs-pin',a,{visibility:'locked'},undefined,401);await countResult('structured-locked-needs-pin',a,{filter:{visibility:{eq:'locked'}}},undefined,401);
 await request('count-pin-setup','POST','/api/auth/pin-code',204,{pinCode:'123456'},a.accessToken);await request('count-pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'123456'},a.accessToken);await countResult('elevated-legacy-all',a,{},3);await countResult('elevated-structured-all',a,{filter:{}},3);await countResult('elevated-legacy-locked',a,{visibility:'locked'},2);await countResult('elevated-structured-locked',a,{filter:{visibility:{eq:'locked'}}},2);await request('count-pin-lock','POST','/api/auth/session/lock',204,undefined,a.accessToken);
 // 短暂 SQL 变更只指向第二份自建合成资产，恢复后才继续其他查询。
 execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:`UPDATE asset SET visibility='timeline',"deletedAt"=now() WHERE id=${uuid(two.id)} AND "ownerId"=${uuid(a.id)};`,stdio:['pipe','pipe','pipe']});await countResult('legacy-trash-default-excluded',a,{},1);await countResult('structured-trash-no-default',a,{filter:{}},2);await countResult('legacy-withDeleted-is-unknown',a,{withDeleted:true},1);await countResult('legacy-trashed-after',a,{trashedAfter:'1970-01-01T00:00:00.000Z'},1);await countResult('structured-trash-explicit-null',a,{filter:{trashedAt:{eq:null}}},1);execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:`UPDATE asset SET visibility='locked',"deletedAt"=NULL WHERE id=${uuid(two.id)} AND "ownerId"=${uuid(a.id)};`,stdio:['pipe','pipe','pipe']});
 await request('count-partner-create','POST','/api/partners',201,{sharedWithId:a.id},b.accessToken);await request('count-partner-timeline','PUT','/api/partners/'+b.id,200,{inTimeline:true},a.accessToken);await countResult('legacy-partner-enabled',a,{},2);await countResult('structured-partner-enabled',a,{filter:{}},2);await request('count-partner-remove','DELETE','/api/partners/'+a.id,204,undefined,b.accessToken);await countResult('partner-revoked',a,{},1);
 for(const body of[{filter:null},{filter:{unknown:{eq:'x'}}},{filter:{},country:'China'},{rating:0},{visibility:'wrong'},{personIds:[null]},[],null,{libraryId:'wrong',type:'wrong',country:12},{rating:1.5},{rating:6},{isFavorite:'true'},{deviceModels:[]},{deviceModels:['']},{country:[]},{takenAfter:'wrong'},{createdAfter:null},{filter:{city:{eq:12}}},{filter:{city:{like:''}}},{filter:{country:{extra:1}}},{filter:{isFavorite:{}}},{filter:{visibility:{in:[]}}},{filter:{rating:{in:[null]}}},{filter:{or:[]}},{filter:{or:[{}]}},{filter:{or:[{or:[]}]}},{filter:{second:{},first:{}}},{filter:{},country:null}])await countResult('invalid-'+records.length,a,body,undefined,400);
 await request('count-anonymous','POST','/api/search/statistics',401,{});
 for(const permission of['asset.read','asset.statistics']){const key=(await request('count-key-create-'+permission,'POST','/api/api-keys',201,{name:runID,permissions:[permission]},a.accessToken)).body;keys.push({id:key.id,token:a.accessToken});const result=(await request('count-key-'+permission,'POST','/api/search/statistics',permission==='asset.statistics'?200:403,{},undefined,{'x-api-key':key.secret})).body;if(permission==='asset.statistics')assert.deepEqual(result,{total:1});}
 // 城市接口与建议有不同的评级门禁；下面的短暂更新只用于本轮 UUID 对应的合成资产。
 const cityReceipts=[];
 /** cityResult 通过 HTTP 查询后，逐资产用独立 worker 核对原文件 SHA-1；不把任意未知路径归一化为通过。 */
 async function cityResult(label,actor){const rows=(await request('city-'+label,'GET','/api/search/cities',200,undefined,actor.accessToken)).body;for(const row of rows){assert(assets.includes(row.id));assert(users.some(u=>u.id===row.ownerId));assert(row.originalPath.startsWith('/data/upload/'+row.ownerId+'/'));const sha1=execFileSync('docker',['exec',identity.project+'-worker-1','sha1sum',row.originalPath],{encoding:'utf8'}).split(' ')[0];assert.equal(row.checksum,Buffer.from(sha1,'hex').toString('base64'));cityReceipts.push({id:row.id,ownerID:row.ownerId,originalPath:row.originalPath,checksum:row.checksum,sha1,verified:true});}writeFileSync(resolve(output,'cities-proof.json'),JSON.stringify(cityReceipts,null,2));return rows;}
 /** citySeed 仅更改本人合成图片的评级/城市/收藏状态，所有列名和值由测试固定提供；只服务查询夹具。 */
 function citySeed(set){execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:'UPDATE asset_exif SET '+set+' WHERE "assetId"='+uuid(one.id)+' AND EXISTS(SELECT 1 FROM asset WHERE id='+uuid(one.id)+' AND "ownerId"='+uuid(a.id)+');',stdio:['pipe','pipe','pipe']});}
 assert.deepEqual((await cityResult('owner',a)).map(v=>v.id),[one.id]);assert.deepEqual((await cityResult('album-does-not-expand',b)).map(v=>v.id),[foreign.id]);assert.deepEqual((await cityResult('admin-no-bypass',{accessToken:adminToken})),[]);
 assert.equal(sql('SELECT count(*)FROM asset_exif WHERE "assetId"='+uuid(two.id)+' AND city IS NULL;'),'1');
 /** secondCitySeed 只设置本轮第二份合成图片的城市和可见性，全部测试后恢复 locked/null。 */
 function secondCitySeed(city,timeline){const value=city===null?'NULL':"convert_from(decode('"+Buffer.from(city).toString('hex')+"','hex'),'UTF8')";execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:'UPDATE asset_exif SET city='+value+' WHERE "assetId"='+uuid(two.id)+';UPDATE asset SET visibility='+String.fromCharCode(39)+(timeline?'timeline':'locked')+String.fromCharCode(39)+' WHERE id='+uuid(two.id)+' AND "ownerId"='+uuid(a.id)+';',stdio:['pipe','pipe','pipe']});}
 secondCitySeed('Zurich1970',true);assert.deepEqual((await cityResult('two-cities',a)).map(v=>v.id),[one.id,two.id]);secondCitySeed('Chengdu1970',true);const duplicateCity=await cityResult('duplicate-choice',a);assert.equal(duplicateCity.length,1);assert([one.id,two.id].includes(duplicateCity[0].id));secondCitySeed(null,false);
 citySeed('rating=2');assert.deepEqual(await cityResult('low-rating',a),[]);assert.deepEqual((await request('city-low-rating-still-suggested','GET','/api/search/suggestions?type=city',200,undefined,a.accessToken)).body,['Chengdu1970']);citySeed('rating=3');assert.deepEqual((await cityResult('rated-three',a)).map(v=>v.id),[one.id]);citySeed('rating=NULL,city=NULL');assert.deepEqual((await cityResult('only-null-city',a)).map(v=>v.id),[one.id]);citySeed("city='Chengdu1970'");
 const originalFavorite=sql('SELECT "isFavorite" FROM asset WHERE id='+uuid(one.id)+';');assert(['t','f'].includes(originalFavorite));execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:'UPDATE asset SET "isFavorite"=true WHERE id='+uuid(one.id)+' AND "ownerId"='+uuid(a.id)+';',stdio:['pipe','pipe','pipe']});assert.equal((await cityResult('no-auth-mapping-favorite',a))[0].isFavorite,false);execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:'UPDATE asset SET "isFavorite"='+String(originalFavorite==='t')+' WHERE id='+uuid(one.id)+' AND "ownerId"='+uuid(a.id)+';',stdio:['pipe','pipe','pipe']});await request('city-anonymous','GET','/api/search/cities',401);
 // 随机搜索与大文件搜索走真实 SELECT；原片路径/校验和逐项独立核验后才可跨运行归一化。
 /** sampleResult 对 actor 调用 kind/input；expected 指定完整资产集合，null 仅用于独立验证随机上限的用例。 */
 async function sampleResult(label,actor,kind,input,expected,status=200){const path='/api/search/'+kind+(kind==='large-assets'&&input?'?'+input:'');const rows=(await request('sample-'+label,'POST',path,status,kind==='random'?input:undefined,actor.accessToken)).body;if(status!==200)return rows;assert(Array.isArray(rows));for(const row of rows){assert(assets.includes(row.id));assert(users.some(u=>u.id===row.ownerId));assert(row.originalPath.startsWith('/data/upload/'+row.ownerId+'/'));assert.equal('owner'in row,false);assert.equal('tags'in row,false);assert.equal('stack'in row,false);const sha1=execFileSync('docker',['exec',identity.project+'-worker-1','sha1sum',row.originalPath],{encoding:'utf8'}).split(' ')[0];assert.equal(row.checksum,Buffer.from(sha1,'hex').toString('base64'));cityReceipts.push({id:row.id,ownerID:row.ownerId,originalPath:row.originalPath,checksum:row.checksum,sha1,verified:true});}writeFileSync(resolve(output,'cities-proof.json'),JSON.stringify(cityReceipts,null,2));if(expected!==null)assert.deepEqual(rows.map(x=>x.id).sort(),[...expected].sort());return rows;}
 await sampleResult('random-owner',a,'random',{},[one.id]);await sampleResult('random-structured',a,'random',{filter:{}},[one.id]);await sampleResult('random-empty-admin',{accessToken:adminToken},'random',{},[]);await sampleResult('random-foreign',b,'random',{},[foreign.id]);await sampleResult('random-legacy-album-universe',b,'random',{albumIds:[album.id]},[]);await sampleResult('random-structured-album',b,'random',{filter:{albumIds:{any:[album.id]}},withPeople:true},[one.id]);
 const randomFull=await sampleResult('random-exif-people',a,'random',{withExif:true,withPeople:true},[one.id]);assert(randomFull[0].exifInfo);assert(randomFull[0].people.length>0);assert.equal('exifInfo'in(await sampleResult('random-no-exif',a,'random',{},[one.id]))[0],false);
 const oneSize=Number(sql('SELECT "fileSizeInByte" FROM asset_exif WHERE "assetId"='+uuid(one.id)+';'));assert(oneSize>1);assert((await sampleResult('large-owner',a,'large-assets','',[one.id]))[0].exifInfo);await sampleResult('large-min-equal-excluded',a,'large-assets','minFileSize='+oneSize,[]);await sampleResult('large-min-below-included',a,'large-assets','minFileSize='+(oneSize-1),[one.id]);await sampleResult('large-coerce-exponent-hex',a,'large-assets','size=1e0&minFileSize=0x0',[one.id]);await sampleResult('large-empty-min-zero',a,'large-assets','minFileSize=',[one.id]);await sampleResult('large-foreign',b,'large-assets','',[foreign.id]);await sampleResult('large-admin-empty',{accessToken:adminToken},'large-assets','',[]);await sampleResult('large-legacy-album-universe',b,'large-assets','albumIds='+album.id,undefined,400);
 citySeed('rating=2');await sampleResult('random-low-rating',a,'random',{},[]);await sampleResult('random-structured-low-rating',a,'random',{filter:{}},[]);await sampleResult('large-low-rating-kept',a,'large-assets','',[one.id]);citySeed('rating=5');await sampleResult('random-rated-five',a,'random',{},[one.id]);citySeed('rating=NULL');
 // 两张候选只核对抽样上限、去重及合规集合；不把不同数据库 random() 的结果强制设成同一个 UUID。
 secondCitySeed('Zurich1970',true);const limited=await sampleResult('random-limit-choice',a,'random',{size:1},null);assert.equal(limited.length,1);assert([one.id,two.id].includes(limited[0].id));const both=await sampleResult('random-all-two',a,'random',{size:1000},[one.id,two.id]);assert.equal(new Set(both.map(x=>x.id)).size,2);const descending=await sampleResult('large-two-sorted',a,'large-assets','',[one.id,two.id]);assert(descending[0].exifInfo.fileSizeInByte>=descending[1].exifInfo.fileSizeInByte);secondCitySeed(null,false);
 execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:`UPDATE asset SET visibility='hidden' WHERE id=${uuid(two.id)} AND "ownerId"=${uuid(a.id)};`,stdio:['pipe','pipe','pipe']});await sampleResult('random-hidden-kept',a,'random',{},[one.id,two.id]);await sampleResult('large-hidden-default-excluded',a,'large-assets','',[one.id]);await sampleResult('large-hidden-explicit',a,'large-assets','visibility=hidden',[two.id]);secondCitySeed(null,false);
 await sampleResult('random-locked-needs-pin',a,'random',{visibility:'locked'},undefined,401);await sampleResult('large-locked-needs-pin',a,'large-assets','visibility=locked',undefined,401);
 // 复用前面本轮账号刚设置的 PIN，真实解锁后查询 locked；结束立即锁回，后续探索仍走普通会话。
 await request('sample-pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'123456'},a.accessToken);await sampleResult('random-locked-elevated',a,'random',{visibility:'locked'},[two.id,locked.id]);await sampleResult('large-locked-elevated',a,'large-assets','visibility=locked',[two.id,locked.id]);await sampleResult('random-elevated-default',a,'random',{},[one.id,two.id,locked.id]);await request('sample-pin-lock','POST','/api/auth/session/lock',204,undefined,a.accessToken);
 await request('sample-partner-create','POST','/api/partners',201,{sharedWithId:a.id},b.accessToken);await request('sample-partner-enable','PUT','/api/partners/'+b.id,200,{inTimeline:true},a.accessToken);await sampleResult('random-partner-enabled',a,'random',{},[one.id,foreign.id]);await sampleResult('large-partner-enabled',a,'large-assets','',[one.id,foreign.id]);await request('sample-partner-remove','DELETE','/api/partners/'+a.id,204,undefined,b.accessToken);await sampleResult('random-partner-revoked',a,'random',{},[one.id]);await sampleResult('large-partner-revoked',a,'large-assets','',[one.id]);
 // 单个自建资产的回收站夹具不入删除队列；验证完成便恢复 locked 和空 deletedAt。
 execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:`UPDATE asset SET visibility='timeline',"deletedAt"=now() WHERE id=${uuid(two.id)} AND "ownerId"=${uuid(a.id)};`,stdio:['pipe','pipe','pipe']});await sampleResult('random-trash-default-excluded',a,'random',{},[one.id]);await sampleResult('random-structured-trash-kept',a,'random',{filter:{}},[one.id,two.id]);await sampleResult('large-trash-default-excluded',a,'large-assets','',[one.id]);await sampleResult('large-trashed-date-included',a,'large-assets','trashedAfter=1970-01-01T00%3A00%3A00.000Z',[two.id]);execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:`UPDATE asset SET visibility='locked',"deletedAt"=NULL WHERE id=${uuid(two.id)} AND "ownerId"=${uuid(a.id)};`,stdio:['pipe','pipe','pipe']});
 for(const body of[{size:0},{size:1001},{size:1.5},{size:'1'},{withPeople:'true'},{filter:null},{filter:{},withDeleted:true},{filter:{},visibility:'timeline'},{filter:null,withDeleted:'x',size:0,withPeople:'x',country:0},{filter:{},withDeleted:true,visibility:'timeline',isFavorite:true}])await sampleResult('random-invalid-'+records.length,a,'random',body,undefined,400);
 for(const query of['size=0','size=1001','size=1.5','size=wrong','size=1&size=2','minFileSize=-1','withExif=true','isFavorite=true','rating=3','visibility=wrong&withExif=true&size=0&minFileSize=-1'])await sampleResult('large-invalid-'+records.length,a,'large-assets',query,undefined,400);
 for(const kind of['random','large-assets'])await request('sample-anonymous-'+kind,'POST','/api/search/'+kind,401,{});
 // 探索页原城市门槛来自全库 EXIF；锁定及另一个用户的合成记录可以计数，但不能成为本人的代表。
 /** exploreResult 查询两个真实分组，逐资产复用原片 SHA-1 收据规则；actor 只决定公开请求身份。 */
 async function exploreResult(label,actor){const groups=(await request('explore-'+label,'GET','/api/search/explore',200,undefined,actor.accessToken)).body;assert.deepEqual(groups.map(g=>g.fieldName),['exifInfo.city','createdAt']);for(const g of groups)for(const {value,data:row}of g.items){assert(assets.includes(row.id));assert(users.some(u=>u.id===row.ownerId));assert(row.originalPath.startsWith('/data/upload/'+row.ownerId+'/'));assert.equal('owner'in row,false);assert.equal('stack'in row,false);assert(Array.isArray(row.tags));assert(Array.isArray(row.people));assert.equal(value,g.fieldName==='createdAt'?row.createdAt:row.exifInfo.city);const sha1=execFileSync('docker',['exec',identity.project+'-worker-1','sha1sum',row.originalPath],{encoding:'utf8'}).split(' ')[0];assert.equal(row.checksum,Buffer.from(sha1,'hex').toString('base64'));cityReceipts.push({id:row.id,ownerID:row.ownerId,originalPath:row.originalPath,checksum:row.checksum,sha1,verified:true});}writeFileSync(resolve(output,'cities-proof.json'),JSON.stringify(cityReceipts,null,2));return groups;}
 assert.equal((await exploreResult('below-three',a))[0].items.length,0);
 for(let i=0;i<2;i++){const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="80"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="120" height="80" fill="#449999"/><desc>${runID}-explore-${i}</desc></svg>`);const added=await upload('upload-explore-'+i,a.accessToken,bytes,'explore-'+i+'.svg',201,{visibility:'locked'});assets.push(added.id);await metadata(added.id,a.id);const path=sql('SELECT "originalPath" FROM asset WHERE id='+uuid(added.id)+' AND "ownerId"='+uuid(a.id)+';');assert(path.startsWith('/data/upload/'+a.id+'/'));originalFiles.push(path);execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:`UPDATE asset_exif SET city='Chengdu1970' WHERE "assetId"=${uuid(added.id)} AND EXISTS(SELECT 1 FROM asset WHERE id=${uuid(added.id)} AND "ownerId"=${uuid(a.id)});`,stdio:['pipe','pipe','pipe']});const groups=await exploreResult(i===0?'below-four':'threshold-five',a);assert.deepEqual(groups[0].items.map(x=>x.data.id),i===0?[]:[one.id]);assert.deepEqual(groups[1].items.map(x=>x.data.id),[one.id]);}
 assert.deepEqual((await exploreResult('other-owner',b))[0].items.map(x=>x.data.id),[foreign.id]);assert.deepEqual((await exploreResult('admin-empty',{accessToken:adminToken})).map(x=>x.items),[[],[]]);
 const exploreTag=(await request('explore-tag-create','POST','/api/tags',201,{name:'Explore1970',color:'#123456'},a.accessToken)).body;execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:'INSERT INTO tag_asset ("tagId","assetId") SELECT '+uuid(exploreTag.id)+','+uuid(one.id)+' WHERE EXISTS(SELECT 1 FROM tag WHERE id='+uuid(exploreTag.id)+' AND "userId"='+uuid(a.id)+') AND EXISTS(SELECT 1 FROM asset WHERE id='+uuid(one.id)+' AND "ownerId"='+uuid(a.id)+');',stdio:['pipe','pipe','pipe']});const tagged=await exploreResult('tags-and-people',a);assert.deepEqual(tagged[0].items[0].data.tags.map(t=>t.id),[exploreTag.id]);assert(tagged[0].items[0].data.people.length>0);
 citySeed('rating=2');assert.deepEqual((await exploreResult('low-rating',a)).map(x=>x.items),[[],[]]);citySeed('rating=5');assert.equal((await exploreResult('rated-five',a))[0].items.length,1);citySeed('rating=NULL');
 execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:'UPDATE asset SET "isFavorite"=true WHERE id='+uuid(one.id)+' AND "ownerId"='+uuid(a.id)+';',stdio:['pipe','pipe','pipe']});assert.equal((await exploreResult('favorite-owner',a))[0].items[0].data.isFavorite,true);execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:'UPDATE asset SET "isFavorite"='+String(originalFavorite==='t')+' WHERE id='+uuid(one.id)+' AND "ownerId"='+uuid(a.id)+';',stdio:['pipe','pipe','pipe']});
 // 额外上传 13 份真实合成媒体，独立核对创建时间前 12 项集合；原详情回读没有稳定展示顺序。
 for(let i=0;i<13;i++){const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="80"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="120" height="80" fill="#886644"/><desc>${runID}-recent-${i}</desc></svg>`);const added=await upload('upload-recent-'+i,a.accessToken,bytes,'recent-'+i+'.svg',201);assets.push(added.id);await metadata(added.id,a.id);const path=sql('SELECT "originalPath" FROM asset WHERE id='+uuid(added.id)+' AND "ownerId"='+uuid(a.id)+';');assert(path.startsWith('/data/upload/'+a.id+'/'));originalFiles.push(path);}
 const expectedRecent=JSON.parse(sql(`SELECT coalesce(json_agg(id),'[]'::json) FROM(SELECT id FROM asset WHERE "ownerId"=${uuid(a.id)} AND visibility='timeline' AND type='IMAGE' AND "deletedAt" IS NULL ORDER BY "createdAt" DESC LIMIT 12)t;`));const recentGroup=(await exploreResult('recent-limit',a))[1];assert.equal(recentGroup.items.length,12);assert.deepEqual(recentGroup.items.map(x=>x.data.id).sort(),expectedRecent.sort());assert(!expectedRecent.includes(one.id));
 await request('explore-anonymous','GET','/api/search/explore',401);
 for(const permission of['person.read','asset.read']){const key=(await request('explore-key-create-'+permission,'POST','/api/api-keys',201,{name:runID,permissions:[permission]},a.accessToken)).body;keys.push({id:key.id,token:a.accessToken});await request('explore-key-'+permission,'GET','/api/search/explore',permission==='asset.read'?200:403,undefined,undefined,{'x-api-key':key.secret});}
 // 批量重分配只操作本轮新增人物和合成面孔，先核对全部权限，失败不得发生前半批移动。
 const batchSource=(await request('batch-source-create','POST','/api/people',201,{name:'Batch source 1970'},a.accessToken)).body,batchTarget=(await request('batch-target-create','POST','/api/people',201,{name:'Batch target 1970'},a.accessToken)).body;
 const bf1=await createFace('batch-face-one',a,batchSource,one,55,5),bf2=await createFace('batch-face-two',a,batchSource,one,80,15);await waitThumbnail(batchSource,a,'batch-source');
 await request('batch-anonymous','PUT','/api/people/'+batchTarget.id+'/reassign',401,{data:[]});assert.deepEqual((await request('batch-empty','PUT','/api/people/'+batchTarget.id+'/reassign',200,{data:[]},a.accessToken)).body,[]);
 for(const body of [{},{data:null},{data:[null]},{data:[{}]},{data:[{personId:batchSource.id,assetId:one.id,userId:null}]}])await request('batch-invalid-'+records.length,'PUT','/api/people/'+batchTarget.id+'/reassign',400,body,a.accessToken);
 await request('batch-foreign-preflight','PUT','/api/people/'+batchTarget.id+'/reassign',400,{data:[{personId:batchSource.id,assetId:one.id},{personId:other.id,userId:b.id,assetId:foreign.id}]},a.accessToken);assert.equal(sql('SELECT count(*)FROM asset_face WHERE id IN('+uuid(bf1.id)+','+uuid(bf2.id)+')AND "personGroupId"='+uuid(batchSource.id)+';'),'2');
 const batchBefore=(await request('batch-target-before','GET','/api/people/'+batchTarget.id,200,undefined,a.accessToken)).body;
 const moved=(await request('batch-move-and-duplicate','PUT','/api/people/'+batchTarget.id+'/reassign',200,{data:[{personId:batchSource.id,assetId:one.id,ignored1970:true},{personId:batchSource.id,assetId:one.id}],ignored1970:true},a.accessToken)).body;assert.deepEqual(moved,[batchBefore,batchBefore]);assert.equal(sql('SELECT count(*)FROM asset_face WHERE id IN('+uuid(bf1.id)+','+uuid(bf2.id)+')AND "personGroupId"='+uuid(batchTarget.id)+';'),'2');await waitThumbnail(batchTarget,a,'batch-target');
 assert.equal((await request('batch-unmatched-still-result','PUT','/api/people/'+batchTarget.id+'/reassign',200,{data:[{personId:batchSource.id,assetId:one.id}]},a.accessToken)).body.length,1);
 const batchKey=(await request('batch-key-create','POST','/api/api-keys',201,{name:runID,permissions:['person.reassign']},a.accessToken)).body;keys.push({id:batchKey.id,token:a.accessToken});await request('batch-key-empty','PUT','/api/people/'+batchTarget.id+'/reassign',200,{data:[]},undefined,{'x-api-key':batchKey.secret});
 protocolEvidence.push({kind:'HTTP synthetic media -> manual face rows -> PersonGenerateThumbnail -> original worker JPEG',realHTTPMedia:4,workerJPEGDecoded:true,originalBytesPreserved:true,personDeletionRemovedThumbnail:true,faceRowsRetainedAfterPersonDeletion:true,editedCoordinates:'Native implementation present; edited-media HTTP setup not yet migrated, so crop/rotate/mirror acceptance remains open'});
}catch(error){failure={message:error.message};}
finally{
 try{
  if(failure)throw Error("Validation failed; owned fixtures retained for reconciliation");
  for(const key of keys)await request('cleanup-key','DELETE','/api/api-keys/'+key.id,204,undefined,key.token);
  for(const user of users)await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);
  if(users.length){const ids=users.map(u=>uuid(u.id)).join(',');const deadline=Date.now()+60000;while(sql(`SELECT count(*) FROM "user" WHERE id IN (${ids});`)!=='0'){assert(Date.now()<deadline,'User cleanup timed out');await new Promise(resolve=>setTimeout(resolve,250));}assert.equal(sql(`SELECT count(*) FROM person WHERE "ownerId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');}
  if(assets.length)assert.equal(sql(`SELECT count(*) FROM asset_face WHERE "assetId" IN (${assets.map(uuid).join(',')});`),'0');
  if(keys.length)assert.equal(sql(`SELECT count(*) FROM api_key WHERE id IN (${keys.map(k=>uuid(k.id)).join(',')});`),'0');
  for(const path of [...originalFiles,...thumbnails.map(t=>t.path)])execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -f "$1"','fixture-file-terminal-check',path]);
  cleanup={remainingUsers:0,remainingPeople:0,remainingAssets:0,remainingFaces:0,remainingKeys:0,remainingCapturedOriginalFiles:0,remainingCapturedPersonThumbnails:0};
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'faces_http_worker_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Manual faces, positive people pagination/minimum-faces/unaccent, scope and ownership, source worker JPEG and person deletion; edited-media coordinates, full sharing/merge/fault/concurrency/client contracts remain open',evidence:output};writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}

