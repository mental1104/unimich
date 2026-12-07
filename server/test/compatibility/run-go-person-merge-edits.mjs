/** 通过独立 HTTP 客户端验证人物合并和图片非破坏性编辑；只接受归属明确的隔离栈。 */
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
const runID=`mergeedit1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

const editedFiles=[],pixelReceipts=[];
/** waitFor 在 timeout 内反复独立检查 predicate，超时以 label 解释未达到的真实终态。 */
async function waitFor(label,predicate,timeout=60000){const deadline=Date.now()+timeout;while(!predicate()){assert(Date.now()<deadline,label);await new Promise(resolve=>setTimeout(resolve,150));}}
/** createPerson 通过 actor 的 HTTP 创建 name 标签的 fields，返回实际人物收据，不插入 SQL 业务夹具。 */
async function createPerson(name,actor,fields){return (await request(name,'POST','/api/people',201,fields,actor.accessToken)).body;}
/** derivative 等待 actor/asset 的 width/height 真实编辑终态，HTTP 字节必须等于持久化 JPEG 并独立解码。 */
async function derivative(label,actor,asset,width,height){
 let path;await waitFor('Edited derivative not ready',()=>{path=sql(`SELECT f.path FROM asset_file f JOIN asset a ON a.id=f."assetId" WHERE a.id=${uuid(asset.id)} AND a.width=${width} AND a.height=${height} AND f."isEdited" AND f.type='fullsize';`);return !!path});
 assert(path.startsWith('/data/thumbs/'+actor.id+'/'));editedFiles.push(path);
 const response=await fetch(base+'/api/assets/'+asset.id+'/thumbnail?size=fullsize&edited=true',{headers:{Authorization:'Bearer '+actor.accessToken},signal:AbortSignal.timeout(10000)});const bytes=Buffer.from(await response.arrayBuffer());assert.equal(response.status,200);
 const decoded=JSON.parse(execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e','const fs=require("fs"),sharp=require("sharp"),crypto=require("crypto");const bytes=fs.readFileSync(process.argv[1]);sharp(bytes).raw().toBuffer({resolveWithObject:true}).then(({data,info})=>process.stdout.write(JSON.stringify({width:info.width,height:info.height,channels:info.channels,hash:crypto.createHash("sha256").update(bytes).digest("hex"),pixels:crypto.createHash("sha256").update(data).digest("hex")})));',path],{encoding:'utf8'}));assert.equal(decoded.width,width);assert.equal(decoded.height,height);assert.equal(createHash('sha256').update(bytes).digest('hex'),decoded.hash);
 pixelReceipts.push({label,...decoded});writeFileSync(resolve(output,'edited-images.json'),JSON.stringify(pixelReceipts,null,2));return decoded;
}

try{
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b','c']){const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('user-create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actors.push({...((await request('user-login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id,cluster:user.clusterGroupId});}const[a,b,c]=actors;
 for(const actor of actors)await request('avatar-'+actor.id,'PUT','/api/users/me',200,{avatarColor:'blue'},actor.accessToken);
 for(const actor of [b,c]){const invite=(await request('invite-'+actor.id,'PUT','/api/cluster-groups/'+a.cluster+'/requests',201,{userId:actor.id},a.accessToken)).body;await request('join-'+actor.id,'POST','/api/cluster-groups/requests/'+invite.id+'/accept',204,undefined,actor.accessToken);}
 const target=await createPerson('person-target',a,{}),source=await createPerson('person-source',a,{name:'1970-first',birthDate:'1970-01-02'}),third=await createPerson('person-third',a,{name:'1970-third',birthDate:'1971-02-03'}),foreign=await createPerson('person-foreign',b,{name:'1970-foreign'});
 await request('share-b-both','PUT','/api/people/users',200,{personIds:[target.id,source.id],sharedWithIds:[b.id],role:'read'},a.accessToken);
 await request('share-c-source-only','PUT','/api/people/users',200,{personIds:[source.id],sharedWithIds:[c.id],role:'read'},a.accessToken);
 await request('b-conflicting-target','PUT','/api/people/'+target.id,200,{name:'1970-b-target'},b.accessToken);
 await request('b-conflicting-source','PUT','/api/people/'+source.id,200,{name:'1970-b-source'},b.accessToken);
 // 原 worker 内 Sharp 仅用于生成公开协议输入的合成 JPEG，带 1970 EXIF；不读取任何用户媒体。
 const media=[];for(const actor of actors){const bytes=execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e','const sharp=require("sharp");const svg=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="80"><rect width="120" height="80" fill="#2474c4"/><rect width="60" height="40" fill="#c42724"/><rect x="60" y="40" width="60" height="40" fill="#31b638"/></svg>`);sharp(svg).withExif({IFD2:{DateTimeOriginal:"1970:01:02 12:00:00",OffsetTimeOriginal:"+00:00"}}).jpeg({quality:95}).toBuffer().then(bytes=>process.stdout.write(bytes));']);const asset=await upload('media-'+actor.id,actor.accessToken,bytes,'1970.jpg',201);assets.push(asset.id);await metadata(asset.id,actor.id);const path=sql(`SELECT "originalPath" FROM asset WHERE id=${uuid(asset.id)};`);originalFiles.push(path);media.push({...asset,path,bytes,owner:actor});}
 assert.equal(sql(`SELECT count(*) FROM asset WHERE id IN (${assets.map(uuid).join(',')}) AND "fileCreatedAt">='1970-01-01T00:00:00Z' AND "fileCreatedAt"<'1971-01-01T00:00:00Z';`),'3');
 for(const asset of media)await waitFor('Initial thumbnail missing',()=>sql(`SELECT count(*) FROM asset_file WHERE "assetId"=${uuid(asset.id)} AND type='thumbnail' AND NOT "isEdited";`)==='1');
 const faceA=await createFace('face-a-source',a,source,media[0],10,10),faceB=await createFace('face-b-source',b,source,media[1],10,10),faceC=await createFace('face-c-source',c,source,media[2],10,10);
 const thumbA=await waitThumbnail(source,a),thumbB=await waitThumbnail(source,b),thumbC=await waitThumbnail(source,c);
 const absent=randomUUID();
 assert.deepEqual((await request('merge-ordered','POST','/api/people/merge',200,{ids:[foreign.id,target.id,source.id,third.id,absent]},a.accessToken)).body,[{id:foreign.id,success:false,error:'no_permission'},{id:target.id,success:true},{id:source.id,success:true},{id:third.id,success:true},{id:absent,success:false,error:'no_permission'}]);
 const merged=(await request('merged-target','GET','/api/people/'+target.id,200,undefined,a.accessToken)).body;assert.equal(merged.name,'1970-first');assert.equal(merged.birthDate,'1970-01-02');assert.equal(merged.thumbnailPath,'');
 await request('merged-source-missing','GET','/api/people/'+source.id,400,undefined,a.accessToken);
 assert.equal((await request('conflicting-b-source','GET','/api/people/'+source.id,200,undefined,b.accessToken)).body.name,'1970-b-source');
 assert.equal((await request('conflicting-b-target','GET','/api/people/'+target.id,200,undefined,b.accessToken)).body.name,'1970-b-target');
 assert.equal((await request('moved-c-target','GET','/api/people/'+target.id,200,undefined,c.accessToken)).body.thumbnailPath,thumbC.path);
 await request('moved-c-source-missing','GET','/api/people/'+source.id,400,undefined,c.accessToken);
 for(const[id,expected]of [[faceA.id,target.id],[faceB.id,source.id],[faceC.id,target.id]])assert.equal(sql(`SELECT "personGroupId" FROM asset_face WHERE id=${uuid(id)};`),expected);
 execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -f "$1" && test -f "$2" && test -f "$3"','merge-files-check',thumbA.path,thumbB.path,thumbC.path]);
 assert.equal(sql(`SELECT count(*) FROM person WHERE "personGroupId"=${uuid(third.id)};`),'0');assert.equal(sql(`SELECT count(*) FROM person_group WHERE id=${uuid(third.id)};`),'0');
 const oldTarget=await createPerson('person-legacy-target',a,{name:'1970-legacy'}),oldSource=await createPerson('person-legacy-source',a,{birthDate:'1970-03-04'});
 assert.deepEqual((await request('merge-legacy','POST','/api/people/'+oldTarget.id+'/merge',200,{ids:[oldSource.id]},a.accessToken)).body,[{id:oldTarget.id,success:true},{id:oldSource.id,success:true}]);
 assert.equal((await request('legacy-birth-filled','GET','/api/people/'+oldTarget.id,200,undefined,a.accessToken)).body.birthDate,'1970-03-04');
 for(const ids of [[],[target.id],[target.id,target.id]])await request('merge-invalid-'+records.length,'POST','/api/people/merge',400,{ids},a.accessToken);
 await request('merge-all-denied','POST','/api/people/merge',200,{ids:[randomUUID(),foreign.id]},a.accessToken);
 assert.deepEqual((await request('edits-empty','GET','/api/assets/'+media[0].id+'/edits',200,undefined,a.accessToken)).body,{assetId:media[0].id,edits:[]});
 const edits=[{action:'crop',parameters:{x:5,y:5,width:80,height:50}},{action:'rotate',parameters:{angle:90}},{action:'mirror',parameters:{axis:'horizontal'}}];
 const applied=(await request('edits-apply','PUT','/api/assets/'+media[0].id+'/edits',200,{edits},a.accessToken)).body;assert.equal(applied.assetId,media[0].id);assert.deepEqual(applied.edits.map(({id,...value})=>value),edits);assert.equal(new Set(applied.edits.map(e=>e.id)).size,3);
 assert.deepEqual((await request('edits-get','GET','/api/assets/'+media[0].id+'/edits',200,undefined,a.accessToken)).body,applied);
 await derivative('crop-rotate-horizontal',a,media[0],50,80);
 const displayed=(await request('edited-face-forward','GET','/api/faces?id='+media[0].id,200,undefined,a.accessToken)).body.find(f=>f.id===faceA.id);assert(displayed);assert.equal(displayed.boundingBoxX1,5);assert.equal(displayed.boundingBoxY1,5);assert.equal(displayed.boundingBoxX2,21);assert.equal(displayed.boundingBoxY2,25);
 // crop+90deg+horizontal 的独立数学映射为 display=(originalY-5,originalX-5)。
 const created=await createFace('edited-face-inverse',a,target,media[0],10,15,12,8,{imageWidth:50,imageHeight:80});assert.equal(sql(`SELECT "boundingBoxX1"||','||"boundingBoxY1"||','||"boundingBoxX2"||','||"boundingBoxY2" FROM asset_face WHERE id=${uuid(created.id)};`),'20,15,28,27');
 for(const token of [b.accessToken,adminToken]){await request('edit-foreign-write-'+records.length,'PUT','/api/assets/'+media[0].id+'/edits',400,{edits},token);await request('edit-foreign-delete-'+records.length,'DELETE','/api/assets/'+media[0].id+'/edits',400,undefined,token);}
 await request('edit-uppercase-denied','GET','/api/assets/'+media[0].id.toUpperCase()+'/edits',400,undefined,a.accessToken);
 for(const invalid of [[],[{action:'crop',parameters:{x:0,y:0,width:121,height:10}}],[edits[1],edits[0]],[edits[1],edits[1]],[edits[2],edits[2]],[{action:'rotate',parameters:{angle:45}}],[{action:'crop',parameters:{x:-1,y:0,width:1,height:1}}],[{action:'mirror',parameters:{axis:'x'}}],[{action:'rotate',parameters:{x:0,y:0,width:2,height:2,angle:90}}]])await request('edits-invalid-'+records.length,'PUT','/api/assets/'+media[0].id+'/edits',400,{edits:invalid},a.accessToken);
 assert.deepEqual((await request('edits-invalid-preserved','GET','/api/assets/'+media[0].id+'/edits',200,undefined,a.accessToken)).body,applied);
 const replaced=(await request('edits-replace','PUT','/api/assets/'+media[0].id+'/edits',200,{edits:[{action:'rotate',parameters:{angle:180,ignored:true},ignored:true}]},a.accessToken)).body;assert.equal(replaced.edits.length,1);assert.deepEqual(replaced.edits[0].parameters,{angle:180});assert(!applied.edits.some(x=>x.id===replaced.edits[0].id));await derivative('rotate180',a,media[0],120,80);
 // 相簿成员只能读编辑；编辑 scope 不能把 viewer/editor 提升为资产 owner。
 const album=(await request('album','POST','/api/albums',201,{albumName:runID,albumUsers:[{userId:b.id,role:'editor'}]},a.accessToken)).body;await request('album-asset','PUT','/api/albums/'+album.id+'/assets',200,{ids:[media[0].id]},a.accessToken);
 assert.deepEqual((await request('album-editor-read-edits','GET','/api/assets/'+media[0].id+'/edits',200,undefined,b.accessToken)).body,replaced);
 await request('album-editor-write-denied','PUT','/api/assets/'+media[0].id+'/edits',400,{edits},b.accessToken);
 for(const permissions of [['asset.edit.get'],['asset.edit.create'],['asset.edit.delete'],['person.merge']]){const key=(await request('key-create-'+permissions[0],'POST','/api/api-keys',201,{name:runID,permissions},a.accessToken)).body;keys.push({id:key.id,token:a.accessToken});const headers={'x-api-key':key.secret};await request('key-edit-read-'+permissions[0],'GET','/api/assets/'+media[0].id+'/edits',permissions[0]==='asset.edit.get'?200:403,undefined,undefined,headers);await request('key-merge-'+permissions[0],'POST','/api/people/merge',permissions[0]==='person.merge'?200:403,{ids:[target.id,oldTarget.id]},undefined,headers);if(permissions[0]==='asset.edit.create'){await request('key-edit-write-only','PUT','/api/assets/'+media[0].id+'/edits',200,{edits:[{action:'rotate',parameters:{angle:270}}]},undefined,headers);await derivative('key-rotate270',a,media[0],80,120);}if(permissions[0]==='asset.edit.delete'){await request('key-edit-delete-only','DELETE','/api/assets/'+media[0].id+'/edits',204,undefined,undefined,headers);await waitFor('Scoped deletion did not restore dimensions',()=>sql(`SELECT count(*) FROM asset a WHERE a.id=${uuid(media[0].id)} AND a.width=120 AND a.height=80 AND NOT EXISTS(SELECT 1 FROM asset_file f WHERE f."assetId"=a.id AND f."isEdited");`)==='1');}}
 await request('edits-delete','DELETE','/api/assets/'+media[0].id+'/edits',204,undefined,a.accessToken);
 await waitFor('Edited files not removed',()=>sql(`SELECT count(*) FROM asset_file WHERE "assetId"=${uuid(media[0].id)} AND "isEdited";`)==='0');
 assert.deepEqual((await request('edits-deleted','GET','/api/assets/'+media[0].id+'/edits',200,undefined,a.accessToken)).body,{assetId:media[0].id,edits:[]});
 assert.equal(sql(`SELECT width||','||height FROM asset WHERE id=${uuid(media[0].id)};`),'120,80');
 await request('edits-delete-repeat','DELETE','/api/assets/'+media[0].id+'/edits',204,undefined,a.accessToken);
 const normalFace=(await request('face-after-reset','GET','/api/faces?id='+media[0].id,200,undefined,a.accessToken)).body.find(f=>f.id===created.id);assert.equal(normalFace.boundingBoxX1,20);assert.equal(normalFace.boundingBoxY1,15);
 for(const item of media)assert.equal(execFileSync('docker',['exec',identity.project+'-worker-1','sha1sum',item.path],{encoding:'utf8'}).split(' ')[0],createHash('sha1').update(item.bytes).digest('hex'));
 await request('anonymous-merge','POST','/api/people/merge',401,{ids:[]});await request('anonymous-edits','GET','/api/assets/'+media[0].id+'/edits',401);
 protocolEvidence.push({routes:5,orderedMergeFirstAllowed:true,firstDefinedFields:true,otherOwnerNameConflictSkipped:true,otherOwnerMissingTargetMoved:true,onlyOwnerFacesMoved:true,legacyMerge:true,realHTTPMedia:3,editedJPEGDecodedAndDiskHashMatches:true,cropRotateMirrorForwardAndInverseHTTP:true,replaceGeneratesNewIDs:true,invalidEditsPreservePrevious:true,deleteRemovesEditedFilesAndRestoresDimensions:true,originalSHA1Unchanged:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{
 for(const key of keys)await request('cleanup-key','DELETE','/api/api-keys/'+key.id,204,undefined,key.token);
 // 原 worker 并发级联共享人物会产生 FK 锁环；逐个删除本轮账号并等待终态。
 for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor('Individual user cleanup timed out',()=>sql(`SELECT count(*) FROM "user" WHERE id=${uuid(user.id)};`)==='0');}
 if(users.length){const ids=users.map(u=>uuid(u.id)).join(',');await waitFor('User cleanup timed out',()=>sql(`SELECT count(*) FROM "user" WHERE id IN (${ids});`)==='0');for(const table of ['person','asset'])assert.equal(sql(`SELECT count(*) FROM ${table} WHERE "ownerId" IN (${ids});`),'0');}
 if(assets.length){const ids=assets.map(uuid).join(',');assert.equal(sql(`SELECT count(*) FROM asset_face WHERE "assetId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM asset_edit WHERE "assetId" IN (${ids});`),'0');}
 if(keys.length)assert.equal(sql(`SELECT count(*) FROM api_key WHERE id IN (${keys.map(k=>uuid(k.id)).join(',')});`),'0');
 for(const path of [...originalFiles,...thumbnails.map(t=>t.path),...editedFiles])execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -f "$1"','fixture-file-terminal-check',path]);
 cleanup={remainingUsers:0,remainingPeople:0,remainingAssets:0,remainingFaces:0,remainingEdits:0,remainingKeys:0,remainingCapturedFiles:0};
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));const summary={kind:'person_merge_asset_edits_http_worker_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Five merge/edit APIs, cross-owner conflict/move and real worker edited JPEG/face projection. Full validation errors, Live Photo/panorama/GIF/video/locked editing and fault/concurrency/client acceptance remain open',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}

