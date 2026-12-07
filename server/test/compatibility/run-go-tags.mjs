/** 通过独立 HTTP 客户端验证标签树、媒体引用及真实旁车闭环；只接受归属明确的隔离栈。 */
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
const runID=`tags1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
function editState(id){return JSON.parse(sql(`SELECT row_to_json(x) FROM (SELECT a.id,a.visibility,a."isFavorite",a."duplicateId",a."originalPath",a."fileCreatedAt",a."localDateTime",e.tags,e.description,e.rating,e.latitude,e.longitude,e."dateTimeOriginal",e."timeZone",e."lockedProperties",t.status,t."completedAt",(SELECT f.path FROM asset_file f WHERE f."assetId"=a.id AND f.type='sidecar' AND NOT f."isEdited") AS sidecar FROM asset a LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' WHERE a.id=${uuid(id)}) x;`));}
/** afterSidecar 等待 id 在原 worker 完成新一轮提取且有实际旁车，before 为写入前记录，predicate 检查期望业务值。 */
async function afterSidecar(id,before,predicate){const deadline=Date.now()+60000;while(true){const row=editState(id);writeFileSync(resolve(output,'terminal-'+id+'.json'),JSON.stringify(row,null,2));assert(row.status!=='failed','Original metadata worker failed');if(row.sidecar&&row.status==='completed'&&row.completedAt!==before.completedAt&&predicate(row)){assert(row.sidecar.startsWith('/data/upload/'));return row;}assert(Date.now()<deadline,'Sidecar/metadata terminal assertion did not become true');await new Promise(resolve=>setTimeout(resolve,250));}}
/** sidecarTags 只读取本轮 id 已登记且归属 owner 的旁车，由独立 ExifTool 解码，返回所需字段。 */
function sidecarTags(id,owner){const row=editState(id);assert(row.sidecar.startsWith('/data/upload/'+owner+'/'));return JSON.parse(execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e','const {exiftool}=require("exiftool-vendored");exiftool.read(process.argv[1]).then(t=>process.stdout.write(JSON.stringify({TagsList:t.TagsList,Description:t.Description,Rating:t.Rating,DateTimeOriginal:t.DateTimeOriginal?.toString(),GPSLatitude:t.GPSLatitude,GPSLongitude:t.GPSLongitude}))).finally(()=>exiftool.end());',row.sidecar],{encoding:'utf8'}));}
/** originalUnchanged 按 actor 权限下载本轮 media 原片，逐字节验证编辑没有重写它。 */
async function originalUnchanged(media,actor){const path='/api/assets/'+media.id+'/original';const response=await fetch(base+path,{headers:{Authorization:`Bearer ${actor.accessToken}`},signal:AbortSignal.timeout(10000)});const bytes=Buffer.from(await response.arrayBuffer());const actual=createHash('sha1').update(bytes).digest('hex'),expected=createHash('sha1').update(media.bytes).digest('hex');records.push({label:'update-original-unchanged-'+(media.name??'motion'),method:'GET',path,status:response.status,expectedStatus:200,result:response.status===200&&bytes.equals(media.bytes)?'passed':'failed',bytes:bytes.length,sha1:actual,expectedSHA1:expected});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,200);assert(bytes.equals(media.bytes),'Editing changed original media bytes');}

try{
 const adminCredentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actors.push({...((await request('login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id});}const[a,b]=actors;
 const media=[];for(const[name,actor,visibility]of[['first',a,'timeline'],['second',a,'timeline'],['locked',a,'locked'],['other',b,'timeline']]){const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="#2171b5"/><desc>${runID}-${name}</desc></svg>`);const created=await upload('tags-upload-'+name,actor.accessToken,bytes,name+'.svg',201,{visibility});assets.push(created.id);await metadata(created.id,actor.id);media.push({id:created.id,bytes,name});}const[first,second,locked,other]=media;
 assert.equal(sql(`SELECT count(*) FROM asset WHERE id IN (${media.map(x=>uuid(x.id)).join(',')}) AND "fileCreatedAt">='1970-01-01T00:00:00Z' AND "fileCreatedAt"<'1971-01-01T00:00:00Z';`),'4');
 assert.deepEqual((await request('tags-initial-list','GET','/api/tags',200,undefined,a.accessToken)).body,[]);
 const root=(await request('tags-root-create','POST','/api/tags',201,{name:'树1970',color:'AbC'},a.accessToken)).body;assert.equal(root.value,'树1970');assert.equal(root.color,'#AbC');assert(!('parentId'in root));assert.deepEqual(Object.keys(root).sort(),['color','createdAt','id','name','updatedAt','value']);
 await request('tags-uppercase-resource-get','GET','/api/tags/'+root.id.toUpperCase(),400,undefined,a.accessToken);await request('tags-uppercase-resource-update','PATCH','/api/tags/'+root.id.toUpperCase(),400,{color:'#fff'},a.accessToken);await request('tags-uppercase-parent','POST','/api/tags',400,{name:'case',parentId:root.id.toUpperCase()},a.accessToken);
 const child=(await request('tags-child-create','POST','/api/tags',201,{name:'子',parentId:root.id},a.accessToken)).body;const leaf=(await request('tags-leaf-create','POST','/api/tags',201,{name:'叶',parentId:child.id,color:null},a.accessToken)).body;assert.equal(leaf.value,'树1970/子/叶');assert.equal(leaf.parentId,child.id);assert(!('color'in leaf));assert.equal(sql(`SELECT count(*) FROM tag_closure WHERE id_descendant=${uuid(leaf.id)} AND id_ancestor IN (${[root.id,child.id,leaf.id].map(uuid).join(',')});`),'3');
 const duplicate=(await request('tags-duplicate-create','POST','/api/tags',400,{name:'树1970'},a.accessToken)).body;assert.equal(duplicate.message,'A tag with that name already exists');await request('tags-parent-foreign','POST','/api/tags',400,{name:'foreign',parentId:root.id},b.accessToken);await request('tags-read-other','GET','/api/tags/'+root.id,400,undefined,b.accessToken);await request('tags-admin-no-bypass','PATCH','/api/tags/'+root.id,400,{name:'bad'},adminToken);await request('tags-missing-id','GET','/api/tags/00000000-0000-4000-8000-000000000001',400,undefined,a.accessToken);await request('tags-invalid-id','GET','/api/tags/bad',400,undefined,a.accessToken);
 for(const body of [{},{name:null},{name:1},{name:'a/b'},{name:'x',color:'xx'},{name:'x',color:'#12345'},{name:'x',parentId:'bad'}])await request('tags-invalid-create-'+records.length,'POST','/api/tags',400,body,a.accessToken);
 for(const color of ['ABCD','abcdef','ABCDEF12'])assert.equal((await request('tags-color-'+color,'PUT','/api/tags/'+root.id,200,{color},a.accessToken)).body.color,'#'+color);
 assert(!('color'in (await request('tags-color-clear','PATCH','/api/tags/'+root.id,200,{color:null,parentId:'ignored'},a.accessToken)).body));assert.equal((await request('tags-empty-name-ignored','PATCH','/api/tags/'+root.id,200,{name:''},a.accessToken)).body.name,'树1970');for(const body of [{name:null},{name:'a/b'},{color:1},{color:false}])await request('tags-invalid-update-'+records.length,'PUT','/api/tags/'+root.id,400,body,a.accessToken);
 const empty=(await request('tags-empty-name-create','POST','/api/tags',201,{name:'',parentId:null},a.accessToken)).body;assert.equal(empty.value,'');await request('tags-empty-delete','DELETE','/api/tags/'+empty.id,204,undefined,a.accessToken);
 const upsert=(await request('tags-upsert-paths','PUT','/api/tags',200,{tags:['/路径//子/','路径/子','路径/子','','///','路径/子/孙']},a.accessToken)).body;assert.equal(upsert.length,3);assert.equal(upsert[0].id,upsert[1].id);assert.equal(upsert[2].value,'路径/子/孙');assert.deepEqual((await request('tags-upsert-empty','PUT','/api/tags',200,{tags:[]},a.accessToken)).body,[]);await request('tags-upsert-null-entry','PUT','/api/tags',400,{tags:[null]},a.accessToken);
 const before=editState(first.id);const linked=(await request('tags-add-mixed','PUT','/api/tags/'+leaf.id+'/assets',200,{ids:[first.id,first.id,other.id,locked.id]},a.accessToken)).body;assert.deepEqual(linked,[{id:first.id,success:true},{id:first.id,success:false,error:'duplicate'},{id:other.id,success:false,error:'no_permission'},{id:locked.id,success:false,error:'no_permission'}]);await afterSidecar(first.id,before,r=>r.tags?.includes(leaf.value)&&!r.lockedProperties?.includes('tags'));assert.deepEqual(sidecarTags(first.id,a.id).TagsList,[leaf.value]);assert.equal((await request('tags-detail-relation','GET','/api/assets/'+first.id,200,undefined,a.accessToken)).body.tags[0].id,leaf.id);
 const searched=(await request('tags-leaf-search','POST','/api/search/metadata',200,{tagIds:[leaf.id]},a.accessToken)).body;assert.deepEqual(searched.assets.items.map(x=>x.id),[first.id]);
 for(const ancestor of [root.id,child.id])assert.deepEqual((await request('tags-ancestor-search-'+ancestor,'POST','/api/search/metadata',200,{tagIds:[ancestor]},a.accessToken)).body.assets.items.map(x=>x.id),[first.id]);
 const renameBefore=editState(first.id);const renamed=(await request('tags-root-rename','PATCH','/api/tags/'+root.id,200,{name:'新树'},a.accessToken)).body;assert.equal(renamed.value,'新树');assert.equal((await request('tags-renamed-leaf','GET','/api/tags/'+leaf.id,200,undefined,a.accessToken)).body.value,'新树/子/叶');await afterSidecar(first.id,renameBefore,r=>r.tags?.includes('新树/子/叶')&&!r.lockedProperties?.includes('tags'));assert.deepEqual(sidecarTags(first.id,a.id).TagsList,['新树/子/叶']);
 await request('tags-collision-root','POST','/api/tags',201,{name:'冲突'},a.accessToken);await request('tags-rename-collision-source-error','PUT','/api/tags/'+root.id,500,{name:'冲突'},a.accessToken);assert.equal((await request('tags-rename-rollback','GET','/api/tags/'+leaf.id,200,undefined,a.accessToken)).body.value,'新树/子/叶');
 const noOp=editState(first.id);assert.deepEqual((await request('tags-duplicate-add','PUT','/api/tags/'+leaf.id+'/assets',200,{ids:[first.id]},a.accessToken)).body,[{id:first.id,success:false,error:'duplicate'}]);await new Promise(resolve=>setTimeout(resolve,100));assert.equal(editState(first.id).completedAt,noOp.completedAt);
 // 原 worker 将空 TagsList 读回为 ['']；标签关系仍为空，不能将 EXIF [] 当作源行为。
 const deleteBefore=editState(first.id);await request('tags-delete-parent','DELETE','/api/tags/'+root.id,204,undefined,a.accessToken);await afterSidecar(first.id,deleteBefore,r=>Array.isArray(r.tags)&&r.tags.length===1&&r.tags[0]===''&&!r.lockedProperties?.includes('tags'));assert.deepEqual(sidecarTags(first.id,a.id).TagsList,['']);assert.equal(sql(`SELECT count(*) FROM tag WHERE id IN (${[root.id,child.id,leaf.id].map(uuid).join(',')});`),'0');await request('tags-deleted-child-denied','GET','/api/tags/'+leaf.id,400,undefined,a.accessToken);
 const t1=(await request('tags-bulk-one','POST','/api/tags',201,{name:'bulk1'},a.accessToken)).body;const t2=(await request('tags-bulk-two','POST','/api/tags',201,{name:'bulk2'},a.accessToken)).body;const foreign=(await request('tags-foreign-tag','POST','/api/tags',201,{name:'foreign'},b.accessToken)).body;
 let f=editState(first.id),s=editState(second.id);assert.equal((await request('tags-bulk-cartesian','PUT','/api/tags/assets',200,{tagIds:[t1.id,t2.id,t1.id,foreign.id],assetIds:[first.id,second.id,first.id,other.id]},a.accessToken)).body.count,4);await afterSidecar(first.id,f,r=>r.tags?.length===2&&!r.lockedProperties?.includes('tags'));await afterSidecar(second.id,s,r=>r.tags?.length===2&&!r.lockedProperties?.includes('tags'));assert.deepEqual(sidecarTags(first.id,a.id).TagsList.sort(),['bulk1','bulk2']);assert.equal((await request('tags-bulk-repeat','PUT','/api/tags/assets',200,{tagIds:[t1.id,t2.id],assetIds:[first.id,second.id]},a.accessToken)).body.count,0);assert.equal((await request('tags-bulk-empty','PUT','/api/tags/assets',200,{tagIds:[],assetIds:[]},a.accessToken)).body.count,0);assert.equal((await request('tags-bulk-foreign-filter','PUT','/api/tags/assets',200,{tagIds:[foreign.id],assetIds:[first.id]},a.accessToken)).body.count,0);
 f=editState(first.id);assert.deepEqual((await request('tags-remove-duplicates','DELETE','/api/tags/'+t1.id+'/assets',200,{ids:[first.id,first.id,other.id]},a.accessToken)).body,[{id:first.id,success:true},{id:first.id,success:false,error:'not_found'},{id:other.id,success:false,error:'not_found'}]);await afterSidecar(first.id,f,r=>r.tags?.length===1&&r.tags[0]==='bulk2');
 await request('tags-album','POST','/api/albums',201,{albumName:runID,assetIds:[first.id],albumUsers:[{userId:b.id,role:'editor'}]},a.accessToken);await request('tags-editor-tag-denied','PUT','/api/tags/'+t2.id+'/assets',400,{ids:[first.id]},b.accessToken);await request('tags-invalid-assets','PUT','/api/tags/'+t2.id+'/assets',400,{ids:[null]},a.accessToken);await request('tags-missing-assets','PUT','/api/tags/'+t2.id+'/assets',400,{},a.accessToken);
 const key=(await request('tags-key-create','POST','/api/api-keys',201,{name:runID,permissions:['tag.asset']},a.accessToken)).body;const old=editState(first.id);assert.deepEqual((await request('tags-key-only-associate','PUT','/api/tags/'+t1.id+'/assets',200,{ids:[first.id]},undefined,{'x-api-key':key.secret})).body,[{id:first.id,success:true}]);await afterSidecar(first.id,old,r=>r.tags?.length===2);await request('tags-key-read-denied','GET','/api/tags',403,undefined,undefined,{'x-api-key':key.secret});
 await request('tags-pin-set','POST','/api/auth/pin-code',204,{pinCode:'246810'},a.accessToken);await request('tags-pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'246810'},a.accessToken);f=editState(locked.id);assert.deepEqual((await request('tags-locked-add-unlocked','PUT','/api/tags/'+t1.id+'/assets',200,{ids:[locked.id]},a.accessToken)).body,[{id:locked.id,success:true}]);await afterSidecar(locked.id,f,r=>r.tags?.includes('bulk1'));await request('tags-pin-lock','POST','/api/auth/session/lock',204,undefined,a.accessToken);f=editState(locked.id);assert.deepEqual((await request('tags-owner-remove-locked','DELETE','/api/tags/'+t1.id+'/assets',200,{ids:[locked.id]},a.accessToken)).body,[{id:locked.id,success:true}]);await afterSidecar(locked.id,f,r=>Array.isArray(r.tags)&&r.tags.length===1&&r.tags[0]==='');await request('tags-pin-unlock-final','POST','/api/auth/session/unlock',204,{pinCode:'246810'},a.accessToken);
 for(const image of media)await originalUnchanged(image,image.id===other.id?b:a);
 const all=(await request('tags-final-list','GET','/api/tags',200,undefined,a.accessToken)).body;const ids=JSON.parse(sql(`SELECT coalesce(json_agg(id ORDER BY value),'[]') FROM tag WHERE "userId"=${uuid(a.id)};`));assert.deepEqual(all.map(x=>x.id),ids);
 protocolEvidence.push({kind:'HTTP tag tree and associations -> real SidecarWrite -> original metadata worker',realHTTPMedia:4,sidecarDecodedIndependently:true,originalBytesPreserved:true,fixtures:'All resources HTTP-created; SQL read-only',pending:'Workflow AssetTagged triggers, Socket.IO, metadata/sync entities, concurrent writers and injected failures remain unverified'});

}catch(error){failure={message:error.message};}
finally{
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
 const summary={kind:'partial_tags_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Tag subset; workflow triggers, notifications, sync, concurrency and failures remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
