/** 通过独立 HTTP 客户端验证堆叠创建/主图/合并/解散与原片保持；只接受归属明确的隔离栈。 */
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
const runID=`stacks1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
function sidecarTags(id,owner){const row=editState(id);assert(row.sidecar.startsWith('/data/upload/'+owner+'/'));return JSON.parse(execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e','const {exiftool}=require("exiftool-vendored");exiftool.read(process.argv[1]).then(t=>process.stdout.write(JSON.stringify({Description:t.Description,Rating:t.Rating,DateTimeOriginal:t.DateTimeOriginal?.toString(),GPSLatitude:t.GPSLatitude,GPSLongitude:t.GPSLongitude}))).finally(()=>exiftool.end());',row.sidecar],{encoding:'utf8'}));}
/** originalUnchanged 按 actor 权限下载本轮 media 原片，逐字节验证编辑没有重写它。 */
async function originalUnchanged(media,actor){const path='/api/assets/'+media.id+'/original';const response=await fetch(base+path,{headers:{Authorization:`Bearer ${actor.accessToken}`},signal:AbortSignal.timeout(10000)});const bytes=Buffer.from(await response.arrayBuffer());const actual=createHash('sha1').update(bytes).digest('hex'),expected=createHash('sha1').update(media.bytes).digest('hex');records.push({label:'update-original-unchanged-'+(media.name??'motion'),method:'GET',path,status:response.status,expectedStatus:200,result:response.status===200&&bytes.equals(media.bytes)?'passed':'failed',bytes:bytes.length,sha1:actual,expectedSHA1:expected});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,200);assert(bytes.equals(media.bytes),'Editing changed original media bytes');}

/** assertView 比较 view 的全部嵌套资源与独立详情和只读数据库日期；ids 指定期望顺序，tagsLoaded 指定原查询关联形状。 */
async function assertView(label,view,ids,tagsLoaded,actor){
 assert.deepEqual(Object.keys(view).sort(),['assets','id','primaryAssetId']);assert.deepEqual(view.assets.map(x=>x.id),ids);
 for(const item of view.assets){const detail=(await request(label+'-detail-'+item.id,'GET','/api/assets/'+item.id,200,undefined,actor.accessToken)).body;const expected={...detail};delete expected.owner;delete expected.stack;delete expected.taskStatuses;expected.people=[];
 const dates=JSON.parse(sql(`SELECT json_build_object('createdAt',"createdAt",'updatedAt',"updatedAt",'fileCreatedAt',"fileCreatedAt",'fileModifiedAt',"fileModifiedAt",'localDateTime',"localDateTime") FROM asset WHERE id=${uuid(item.id)};`));Object.assign(expected,dates);
 if(tagsLoaded){const times=JSON.parse(sql(`SELECT coalesce(json_object_agg(t.id,json_build_object('createdAt',t."createdAt",'updatedAt',t."updatedAt")),'{}') FROM tag t JOIN tag_asset ta ON ta."tagId"=t.id WHERE ta."assetId"=${uuid(item.id)};`));expected.tags=detail.tags.map(t=>({...t,...times[t.id]}));}else delete expected.tags;
 assert.deepEqual(item,expected,label+': nested asset DTO differs');
 }
}
/** membership 独立读取本轮 id 的 stackId，不修改业务字段。 */
function membership(id){return JSON.parse(sql(`SELECT to_json("stackId") FROM asset WHERE id=${uuid(id)};`)||'null');}
try{
 const adminCredentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actors.push({...((await request('login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id});}const[a,b]=actors;
 const media=[];let index=0;for(const[name,actor,visibility]of[['first',a,'timeline'],['second',a,'timeline'],['third',a,'timeline'],['fourth',a,'timeline'],['hidden',a,'hidden'],['locked',a,'locked'],['archive',a,'archive'],['other',b,'timeline']]){const date=`1970-01-${String(++index+1).padStart(2,'0')}T12:00:00Z`;const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="${date}"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="#2171b5"/><desc>${runID}-${name}</desc></svg>`);const created=await upload('stack-upload-'+name,actor.accessToken,bytes,name+'.svg',201,{visibility,fileCreatedAt:date,fileModifiedAt:date});assets.push(created.id);await metadata(created.id,actor.id);media.push({id:created.id,bytes,name});}const[first,second,third,fourth,hidden,locked,archive,other]=media;
 assert.equal(sql(`SELECT count(*) FROM asset WHERE id IN (${media.map(x=>uuid(x.id)).join(',')}) AND "fileCreatedAt">='1970-01-01T00:00:00Z' AND "fileCreatedAt"<'1971-01-01T00:00:00Z';`),'8');
 const tag=(await request('stack-tag-create','POST','/api/tags',201,{name:'stack1970'},a.accessToken)).body;const before=editState(first.id);await request('stack-tag-link','PUT','/api/tags/'+tag.id+'/assets',200,{ids:[first.id]},a.accessToken);await afterSidecar(first.id,before,r=>r.tags?.includes('stack1970')&&!r.lockedProperties?.includes('tags'));
 assert.deepEqual((await request('stack-initial-search','GET','/api/stacks',200,undefined,a.accessToken)).body,[]);
 for(const body of [{},{assetIds:null},{assetIds:[]},{assetIds:[first.id]},{assetIds:[null,first.id]},{assetIds:[first.id,'bad']}])await request('stack-invalid-create-'+records.length,'POST','/api/stacks',400,body,a.accessToken);
 await request('stack-mixed-create-denied','POST','/api/stacks',400,{assetIds:[first.id,other.id]},a.accessToken);assert.equal(membership(first.id),null);assert.equal(membership(other.id),null);
 const s1=(await request('stack-create-three','POST','/api/stacks',201,{assetIds:[third.id,first.id,second.id]},a.accessToken)).body;assert.equal(s1.primaryAssetId,third.id);await assertView('stack-create-view',s1,[third.id,first.id,second.id],false,a);
 const detail=(await request('stack-get','GET','/api/stacks/'+s1.id,200,undefined,a.accessToken)).body;await assertView('stack-get-view',detail,[third.id,first.id,second.id],true,a);assert.equal(detail.assets.find(x=>x.id===first.id).tags[0].id,tag.id);
 const search=(await request('stack-search-primary','GET','/api/stacks?primaryAssetId='+third.id.toUpperCase(),200,undefined,a.accessToken)).body;assert.equal(search.length,1);await assertView('stack-search-view',search[0],[third.id,first.id,second.id],false,a);assert.deepEqual((await request('stack-search-foreign-empty','GET','/api/stacks?primaryAssetId='+third.id,200,undefined,b.accessToken)).body,[]);
 await request('stack-other-read-denied','GET','/api/stacks/'+s1.id,400,undefined,b.accessToken);await request('stack-admin-no-bypass','DELETE','/api/stacks/'+s1.id,400,undefined,adminToken);await request('stack-uppercase-resource-denied','GET','/api/stacks/'+s1.id.toUpperCase(),400,undefined,a.accessToken);await request('stack-invalid-path','GET','/api/stacks/bad',400,undefined,a.accessToken);await request('stack-invalid-search','GET','/api/stacks?primaryAssetId=bad',400,undefined,a.accessToken);await request('stack-repeated-search-key','GET','/api/stacks?primaryAssetId='+third.id+'&primaryAssetId='+first.id,400,undefined,a.accessToken);
 await request('stack-primary-null','PUT','/api/stacks/'+s1.id,400,{primaryAssetId:null},a.accessToken);await request('stack-primary-outside','PUT','/api/stacks/'+s1.id,400,{primaryAssetId:fourth.id},a.accessToken);await request('stack-primary-case-mismatch','PUT','/api/stacks/'+s1.id,400,{primaryAssetId:first.id.toUpperCase()},a.accessToken);
 let changed=(await request('stack-primary-put','PUT','/api/stacks/'+s1.id,200,{primaryAssetId:first.id},a.accessToken)).body;await assertView('stack-primary-put-view',changed,[first.id,second.id,third.id],true,a);changed=(await request('stack-primary-patch','PATCH','/api/stacks/'+s1.id,200,{primaryAssetId:third.id},a.accessToken)).body;assert.equal(changed.primaryAssetId,third.id);assert.equal((await request('stack-empty-update','PATCH','/api/stacks/'+s1.id,200,{},a.accessToken)).body.primaryAssetId,third.id);
 assert.equal((await request('stack-remove-primary','DELETE','/api/stacks/'+s1.id+'/assets/'+third.id,400,undefined,a.accessToken)).body.message,"Cannot remove stack's primary asset");await request('stack-remove-other-group','DELETE','/api/stacks/'+s1.id+'/assets/'+other.id,400,undefined,a.accessToken);await request('stack-remove-member','DELETE','/api/stacks/'+s1.id+'/assets/'+second.id,204,undefined,a.accessToken);assert.equal(membership(second.id),null);await request('stack-remove-repeat','DELETE','/api/stacks/'+s1.id+'/assets/'+second.id,400,undefined,a.accessToken);
 const s2=(await request('stack-create-second-group','POST','/api/stacks',201,{assetIds:[fourth.id,second.id]},a.accessToken)).body;const merged=(await request('stack-merge-primaries','POST','/api/stacks',201,{assetIds:[third.id,fourth.id]},a.accessToken)).body;await assertView('stack-merged-view',merged,[third.id,first.id,second.id,fourth.id],false,a);assert.equal(sql(`SELECT count(*) FROM stack WHERE id IN (${[s1.id,s2.id].map(uuid).join(',')});`),'0');assert(media.slice(0,4).every(x=>membership(x.id)===merged.id));
 const moved=(await request('stack-move-non-primary','POST','/api/stacks',201,{assetIds:[first.id,archive.id]},a.accessToken)).body;assert.equal((await request('stack-old-group-kept','GET','/api/stacks/'+merged.id,200,undefined,a.accessToken)).body.assets.length,3);assert.equal(membership(first.id),moved.id);assert.equal(membership(third.id),merged.id);
 const filtered=(await request('stack-hidden-primary','POST','/api/stacks',201,{assetIds:[hidden.id,archive.id]},a.accessToken)).body;assert.equal(filtered.primaryAssetId,hidden.id);await assertView('stack-hidden-view',filtered,[archive.id],false,a);await request('stack-hidden-primary-reselect-denied','PUT','/api/stacks/'+filtered.id,400,{primaryAssetId:hidden.id},a.accessToken);
 await request('stack-locked-create-denied','POST','/api/stacks',400,{assetIds:[locked.id,archive.id]},a.accessToken);await request('stack-pin-set','POST','/api/auth/pin-code',204,{pinCode:'246810'},a.accessToken);await request('stack-pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'246810'},a.accessToken);
 const lockGroup=(await request('stack-locked-create-unlocked','POST','/api/stacks',201,{assetIds:[locked.id,archive.id]},a.accessToken)).body;assert.equal(lockGroup.primaryAssetId,locked.id);assert.deepEqual(lockGroup.assets.map(x=>x.id),[archive.id]);await request('stack-locked-primary-select-visible','PUT','/api/stacks/'+lockGroup.id,200,{primaryAssetId:archive.id},a.accessToken);await request('stack-pin-lock','POST','/api/auth/session/lock',204,undefined,a.accessToken);await request('stack-remove-locked-with-stack-owner','DELETE','/api/stacks/'+lockGroup.id+'/assets/'+locked.id,204,undefined,a.accessToken);assert.equal(membership(locked.id),null);
 await request('stack-trash-primary','DELETE','/api/assets',204,{ids:[third.id],force:false},a.accessToken);const trashView=(await request('stack-trash-filtered','GET','/api/stacks/'+merged.id,200,undefined,a.accessToken)).body;assert.equal(trashView.primaryAssetId,third.id);assert.deepEqual(trashView.assets.map(x=>x.id),[second.id,fourth.id]);await request('stack-trash-primary-select-denied','PATCH','/api/stacks/'+merged.id,400,{primaryAssetId:third.id},a.accessToken);await request('stack-restore-primary','POST','/api/trash/restore/assets',200,{ids:[third.id]},a.accessToken);
 const duplicate=(await request('stack-duplicate-inputs','POST','/api/stacks',201,{assetIds:[first.id,first.id]},a.accessToken)).body;assert.equal(duplicate.assets.length,1);await request('stack-single-member-kept','GET','/api/stacks/'+duplicate.id,200,undefined,a.accessToken);
 const foreign=(await request('stack-foreign-group','POST','/api/stacks',201,{assetIds:[other.id,other.id]},b.accessToken)).body;await request('stack-bulk-mixed-denied','DELETE','/api/stacks',400,{ids:[duplicate.id,foreign.id]},a.accessToken);assert.equal(membership(first.id),duplicate.id);assert.equal(membership(other.id),foreign.id);await request('stack-empty-bulk-source-error','DELETE','/api/stacks',500,{ids:[]},a.accessToken);
 await request('stack-album-editor','POST','/api/albums',201,{albumName:runID,assetIds:[first.id],albumUsers:[{userId:b.id,role:'editor'}]},a.accessToken);await request('stack-editor-group-denied','GET','/api/stacks/'+duplicate.id,400,undefined,b.accessToken);
 const createKey=(await request('stack-key-create','POST','/api/api-keys',201,{name:runID,permissions:['stack.create']},a.accessToken)).body;const scoped=(await request('stack-create-scope-only','POST','/api/stacks',201,{assetIds:[first.id,second.id]},undefined,{'x-api-key':createKey.secret})).body;await request('stack-create-key-read-denied','GET','/api/stacks/'+scoped.id,403,undefined,undefined,{'x-api-key':createKey.secret});const readKey=(await request('stack-key-read','POST','/api/api-keys',201,{name:runID+'read',permissions:['stack.read']},a.accessToken)).body;await request('stack-read-key-only','GET','/api/stacks/'+scoped.id,200,undefined,undefined,{'x-api-key':readKey.secret});await request('stack-read-key-delete-denied','DELETE','/api/stacks/'+scoped.id,403,undefined,undefined,{'x-api-key':readKey.secret});
 await request('stack-delete-one','DELETE','/api/stacks/'+scoped.id,204,undefined,a.accessToken);assert.equal(membership(first.id),null);assert.equal(membership(second.id),null);const own=(await request('stack-search-final-groups','GET','/api/stacks',200,undefined,a.accessToken)).body;await request('stack-delete-all-own','DELETE','/api/stacks',204,{ids:own.map(x=>x.id)},a.accessToken);assert.deepEqual((await request('stack-search-empty','GET','/api/stacks',200,undefined,a.accessToken)).body,[]);assert.equal(membership(other.id),foreign.id);
 // 原主图合并会带入非回收站的 hidden/locked 子项，且不会重新检查这些隐含成员的 PIN。
 await request('stack-carry-unlock','POST','/api/auth/session/unlock',204,{pinCode:'246810'},a.accessToken);const carry=(await request('stack-carry-create','POST','/api/stacks',201,{assetIds:[first.id,hidden.id,locked.id,third.id]},a.accessToken)).body;await request('stack-carry-trash','DELETE','/api/assets',204,{ids:[third.id],force:false},a.accessToken);await request('stack-carry-lock','POST','/api/auth/session/lock',204,undefined,a.accessToken);const carryMerged=(await request('stack-carry-merge-locked','POST','/api/stacks',201,{assetIds:[first.id,second.id]},a.accessToken)).body;assert.deepEqual(carryMerged.assets.map(x=>x.id),[first.id,second.id]);assert.equal(membership(hidden.id),carryMerged.id);assert.equal(membership(locked.id),carryMerged.id);assert.equal(membership(third.id),null);assert.equal(sql(`SELECT count(*) FROM stack WHERE id=${uuid(carry.id)};`),'0');await request('stack-carry-restore','POST','/api/trash/restore/assets',200,{ids:[third.id]},a.accessToken);await request('stack-carry-dissolve','DELETE','/api/stacks/'+carryMerged.id,204,undefined,a.accessToken);
 await request('stack-pin-unlock-final','POST','/api/auth/session/unlock',204,{pinCode:'246810'},a.accessToken);for(const image of media)await originalUnchanged(image,image.id===other.id?b:a);
 protocolEvidence.push({kind:'HTTP stack CRUD/primary merges/non-primary moves with complete nested DTO and read-only DB verification',realHTTPMedia:8,originalBytesPreserved:true,fixtures:'All users, media, tags, albums, keys and stacks HTTP-created; SQL read-only',pending:'Stack Socket.IO events, stack sync entities, concurrent snapshot consistency, automatic RAW pairing and fault injection remain unverified'});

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
 const summary={kind:'partial_stacks_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Stack subset; events, sync, automatic RAW pairing, concurrency and faults remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
