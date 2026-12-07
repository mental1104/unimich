/** 通过独立 HTTP 客户端验证匿名相簿/地图、下载规划及真实 ZIP 范围；只接受归属明确的隔离栈。 */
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
const runID=`shareddl1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

/** unpack 验证 file 中每项名字、大小和 SHA-1；ZIP_STORED 可由中央目录逐项解析，包括同名条目。
 * 返回按中央目录顺序排列的条目，避免 unzip -p 同名输出拼接掩盖重复命名错误。
 */
function unpack(file){const bytes=readFileSync(file);const end=bytes.lastIndexOf(Buffer.from([0x50,0x4b,0x05,0x06]));assert(end>=0);const count=bytes.readUInt16LE(end+10);let position=bytes.readUInt32LE(end+16);const entries=[];for(let i=0;i<count;i++){assert.equal(bytes.readUInt32LE(position),0x02014b50);const method=bytes.readUInt16LE(position+10);assert.equal(method,0,'ZIP must use original store strategy');const size=bytes.readUInt32LE(position+24);const compressed=bytes.readUInt32LE(position+20);const nameLength=bytes.readUInt16LE(position+28),extraLength=bytes.readUInt16LE(position+30),commentLength=bytes.readUInt16LE(position+32);const name=bytes.subarray(position+46,position+46+nameLength).toString();const local=bytes.readUInt32LE(position+42);assert.equal(bytes.readUInt32LE(local),0x04034b50);const start=local+30+bytes.readUInt16LE(local+26)+bytes.readUInt16LE(local+28);const data=bytes.subarray(start,start+compressed);assert.equal(data.length,size);entries.push({name,size,hash:createHash('sha1').update(data).digest('hex')});position+=46+nameLength+extraLength+commentLength;}if(entries.length)execFileSync('unzip',['-t',file],{encoding:'utf8'});return entries;}
const editedRefs=[];
/** archiveShare 下载 key 授权的真实 ZIP，body 可为 JSON 或表单；证据只存脱敏路径、头和本轮媒体。 */
async function archiveShare(label,key,body,status=200,form=false,headers={}){const path='/api/download/archive';const response=await fetch(base+path+'?key='+encodeURIComponent(key),{method:'POST',headers:{'content-type':form?'application/x-www-form-urlencoded':'application/json',...headers},body:form?body.toString():JSON.stringify(body),signal:AbortSignal.timeout(20000)});const bytes=Buffer.from(await response.arrayBuffer());records.push({label,method:'POST',path:path+'?key=<redacted>',status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',bytes:bytes.length,disposition:response.headers.get('content-disposition')});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,status,label);if(status!==200)return null;const file=resolve(output,label+'.zip');writeFileSync(file,bytes);return {file,entries:unpack(file),headers:response.headers};}
/** fileShare 验证本轮 key 原片/缩略图下载，额外 query 只传已知 size/edited 字段，不保存密钥。 */
async function fileShare(label,id,key,expected,extra=''){const path='/api/assets/'+id+'/original';const response=await fetch(base+path+'?key='+encodeURIComponent(key)+extra,{signal:AbortSignal.timeout(10000)});const bytes=Buffer.from(await response.arrayBuffer());records.push({label,method:'GET',path:path+'?key=<redacted>'+extra,status:response.status,expectedStatus:200,result:response.status===200&&bytes.equals(expected)?'passed':'failed',bytes:bytes.length,sha1:createHash('sha1').update(bytes).digest('hex')});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,200);assert(bytes.equals(expected));}
/** removeEditedRefs 精确删除本客户端创建的引用夹具，禁止删除原片文件或宽泛清理 asset_file。 */
function removeEditedRefs(){for(const ref of editedRefs){const removed=sql(`DELETE FROM asset_file f WHERE f.id=${uuid(ref.id)} AND f."assetId"=${uuid(ref.assetID)} AND f."isEdited" AND EXISTS(SELECT 1 FROM asset a WHERE a.id=f."assetId" AND a."ownerId"=${uuid(ref.ownerID)}) RETURNING f.id;`);assert.equal(removed,ref.id);}editedRefs.length=0;}
try{
 const adminCredentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actors.push({...((await request('login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id});}const[a,b]=actors;
 const media=[];let index=0;for(const[name,actor]of[['first',a],['second',a],['outside',a],['other',b]]){const date=`1970-01-0${++index+1}T12:00:00Z`;const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="${date}"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="#2171b5"/><desc>${runID}-${name}</desc></svg>`);const created=await upload('share-dl-upload-'+name,actor.accessToken,bytes,name+'.svg',201,{fileCreatedAt:date,fileModifiedAt:date});assets.push(created.id);await metadata(created.id,actor.id);media.push({id:created.id,bytes,name});}const[first,second,outside,other]=media;assert.equal(sql(`SELECT count(*) FROM asset WHERE id IN (${media.map(x=>uuid(x.id)).join(',')}) AND "fileCreatedAt">='1970-01-01T00:00:00Z' AND "fileCreatedAt"<'1971-01-01T00:00:00Z';`),'4');
 const before=editState(first.id);await request('share-dl-gps-update','PUT','/api/assets/'+first.id,200,{latitude:51,longitude:7},a.accessToken);await afterSidecar(first.id,before,r=>r.latitude===51&&r.longitude===7);
 const tag=(await request('share-dl-album-tag','POST','/api/tags',201,{name:runID},a.accessToken)).body;const album=(await request('share-dl-album','POST','/api/albums',201,{albumName:runID,assetIds:[first.id,second.id],albumUsers:[{userId:b.id,role:'viewer'}]},a.accessToken)).body;await request('share-dl-album-tag-link','PATCH','/api/albums/'+album.id,200,{tagIds:[tag.id]},a.accessToken);const outsideAlbum=(await request('share-dl-outside-album','POST','/api/albums',201,{albumName:runID+'outside',assetIds:[outside.id]},a.accessToken)).body;
 const link=(await request('share-dl-link','POST','/api/shared-links',201,{type:'ALBUM',albumId:album.id,allowDownload:true},a.accessToken)).body;const q='?key='+encodeURIComponent(link.key),albumPath='/api/albums/'+album.id;
 const owner=(await request('share-dl-owner-album','GET',albumPath,200,undefined,a.accessToken)).body;const expected={...owner,albumUsers:[]};delete expected.tags;delete expected.contributorCounts;assert.deepEqual((await request('share-dl-anonymous-album','GET',albumPath+q,200)).body,expected);await request('share-dl-outside-album-denied','GET','/api/albums/'+outsideAlbum.id+q,400);await request('share-dl-album-id-case','GET','/api/albums/'+album.id.toUpperCase()+q,400);
 const ownerMarkers=(await request('share-dl-owner-markers','GET',albumPath+'/map-markers',200,undefined,a.accessToken)).body;assert.equal(ownerMarkers.length,1);assert.equal(ownerMarkers[0].id,first.id);assert.equal(ownerMarkers[0].lat,51);assert.equal(ownerMarkers[0].lon,7);assert.deepEqual((await request('share-dl-anonymous-markers','GET',albumPath+'/map-markers'+q,200)).body,ownerMarkers);await request('share-dl-outside-markers-denied','GET','/api/albums/'+outsideAlbum.id+'/map-markers'+q,400);
 const closed=(await request('share-dl-closed-link','POST','/api/shared-links',201,{type:'ALBUM',albumId:album.id,allowDownload:false,showMetadata:false},a.accessToken)).body;const cq='?key='+encodeURIComponent(closed.key);assert.deepEqual((await request('share-dl-hidden-markers','GET',albumPath+'/map-markers'+cq,200)).body,[]);await request('share-dl-hidden-outside-markers-denied','GET','/api/albums/'+outsideAlbum.id+'/map-markers'+cq,400);assert.equal((await request('share-dl-hidden-album-summary','GET',albumPath+cq,200)).body.assetCount,2);
 const plan=(await request('share-dl-plan-album','POST','/api/download/info'+q,201,{albumId:album.id})).body;assert.equal(plan.totalSize,first.bytes.length+second.bytes.length);assert.deepEqual(plan.archives.flatMap(x=>x.assetIds).sort(),[first.id,second.id].sort());assert.equal((await request('share-dl-plan-assets','POST','/api/download/info'+q,201,{assetIds:[first.id,second.id]})).body.totalSize,plan.totalSize);const groups=(await request('share-dl-plan-split','POST','/api/download/info'+q,201,{albumId:album.id,archiveSize:1})).body;assert.equal(groups.archives.length,2);assert(groups.archives.every(x=>x.assetIds.length===1));
 await request('share-dl-plan-mixed-denied','POST','/api/download/info'+q,400,{assetIds:[first.id,outside.id]});await request('share-dl-plan-owner-no-bypass','POST','/api/download/info'+q,400,{assetIds:[outside.id]},a.accessToken);await request('share-dl-plan-other-album-denied','POST','/api/download/info'+q,400,{albumId:outsideAlbum.id});await request('share-dl-plan-owner-timeline-denied','POST','/api/download/info'+q,400,{userId:a.id});await request('share-dl-closed-plan-album','POST','/api/download/info'+cq,400,{albumId:album.id});await request('share-dl-closed-plan-assets','POST','/api/download/info'+cq,400,{assetIds:[first.id]});assert.deepEqual((await request('share-dl-closed-empty-priority','POST','/api/download/info'+cq,201,{assetIds:[],albumId:outsideAlbum.id})).body,{totalSize:0,archives:[]});
 const zip=await archiveShare('share-dl-zip',link.key,{assetIds:[first.id,second.id,first.id],archiveName:'分享1970'});assert.deepEqual(zip.entries.map(x=>x.name),['first.svg','second.svg','first+1.svg']);assert.deepEqual(zip.entries.map(x=>x.hash),[first,second,first].map(x=>createHash('sha1').update(x.bytes).digest('hex')));assert.match(zip.headers.get('content-disposition'),/filename\*=UTF-8''/);const form=await archiveShare('share-dl-form',link.key,new URLSearchParams({assetIds:first.id+','+second.id,edited:'false'}),200,true);assert.equal(form.entries.length,2);await archiveShare('share-dl-zip-mixed-denied',link.key,{assetIds:[first.id,outside.id]},400);await archiveShare('share-dl-zip-closed',closed.key,{assetIds:[first.id]},400);await archiveShare('share-dl-zip-empty-source-error',closed.key,{assetIds:[]},500);
 const individual=(await request('share-dl-individual-link','POST','/api/shared-links',201,{type:'INDIVIDUAL',assetIds:[first.id]},a.accessToken)).body;const iq='?key='+encodeURIComponent(individual.key);await request('share-dl-individual-album-denied','GET',albumPath+iq,400);await request('share-dl-individual-plan-album-denied','POST','/api/download/info'+iq,400,{albumId:album.id});assert.equal((await request('share-dl-individual-plan-member','POST','/api/download/info'+iq,201,{assetIds:[first.id]})).body.totalSize,first.bytes.length);await archiveShare('share-dl-individual-outside-denied',individual.key,{assetIds:[second.id]},400);
 await request('share-dl-album-add','PUT',albumPath+'/assets',200,{ids:[outside.id]},a.accessToken);assert((await request('share-dl-added-plan','POST','/api/download/info'+q,201,{albumId:album.id})).body.archives.flatMap(x=>x.assetIds).includes(outside.id));const added=await archiveShare('share-dl-added-archive',link.key,{assetIds:[outside.id]});assert.equal(added.entries[0].hash,createHash('sha1').update(outside.bytes).digest('hex'));await request('share-dl-album-remove','DELETE',albumPath+'/assets',200,{ids:[outside.id]},a.accessToken);await archiveShare('share-dl-removed-archive-denied',link.key,{assetIds:[outside.id]},400);
 await request('share-dl-trash','DELETE','/api/assets',204,{ids:[first.id],force:false},a.accessToken);assert.deepEqual((await request('share-dl-trash-plan-filter','POST','/api/download/info'+q,201,{albumId:album.id})).body.archives.flatMap(x=>x.assetIds),[second.id]);await archiveShare('share-dl-trashed-archive-denied',link.key,{assetIds:[first.id]},400);await request('share-dl-restore','POST','/api/trash/restore/assets',200,{ids:[first.id]},a.accessToken);
 // 只为本轮两张 HTTP 图片添加一个编辑文件引用，指向同账号临时上传路径；不创建/覆盖文件，不计作编辑流程验收。
 const scoped=JSON.parse(sql(`SELECT json_agg(json_build_object('id',id,'owner',"ownerId",'path',"originalPath")) FROM asset WHERE id IN (${[first.id,second.id].map(uuid).join(',')});`));assert(scoped.length===2&&scoped.every(x=>x.owner===a.id&&x.path.startsWith('/data/upload/'+a.id+'/')));assert.equal(sql(`SELECT count(*) FROM asset_file WHERE "assetId"=${uuid(first.id)} AND "isEdited";`),'0');const fixtureID=randomUUID();const inserted=sql(`INSERT INTO asset_file (id,"assetId",type,path,"isEdited") SELECT ${uuid(fixtureID)},original.id,'fullsize',edited."originalPath",true FROM asset original CROSS JOIN asset edited WHERE original.id=${uuid(first.id)} AND edited.id=${uuid(second.id)} AND original."ownerId"=${uuid(a.id)} AND edited."ownerId"=${uuid(a.id)} RETURNING id;`);assert.equal(inserted,fixtureID);editedRefs.push({id:fixtureID,assetID:first.id,ownerID:a.id});
 await fileShare('share-dl-edited-default',first.id,link.key,second.bytes);await fileShare('share-dl-edited-false-cannot-bypass',first.id,link.key,second.bytes,'&edited=false');const editedZip=await archiveShare('share-dl-edited-zip',link.key,{assetIds:[first.id],edited:false});assert.equal(editedZip.entries[0].hash,createHash('sha1').update(second.bytes).digest('hex'));await originalUnchanged(first,a);removeEditedRefs();await fileShare('share-dl-edited-fallback-original',first.id,link.key,first.bytes,'&edited=false');
 await request('share-dl-close-download','PATCH','/api/shared-links/'+link.id,200,{allowDownload:false},a.accessToken);await archiveShare('share-dl-new-flag-effective',link.key,{assetIds:[first.id]},400);await request('share-dl-reopen-download','PATCH','/api/shared-links/'+link.id,200,{allowDownload:true},a.accessToken);await request('share-dl-revoke','DELETE','/api/shared-links/'+link.id,204,undefined,a.accessToken);await request('share-dl-revoked-album','GET',albumPath+q,401);await request('share-dl-revoked-plan','POST','/api/download/info'+q,401,{albumId:album.id});await archiveShare('share-dl-revoked-zip',link.key,{assetIds:[first.id]},401);
 await request('share-dl-delete-album','DELETE',albumPath,204,undefined,a.accessToken);await request('share-dl-deleted-album-link-invalid','GET',albumPath+cq,401);await request('share-dl-deleted-album-plan-invalid','POST','/api/download/info'+cq,401,{albumId:album.id});for(const image of media)await originalUnchanged(image,image.id===other.id?b:a);
 protocolEvidence.push({kind:'Anonymous album summary/map and real ZIP planning/stream with dynamic link/member scope',realHTTPMedia:4,fullAlbumAndMarkerBodiesCompared:true,archivesDecoded:true,originalBytesPreserved:true,fixtures:'All business resources HTTP-created; one exact owned SQL edited file reference aliases another temporary HTTP original, removed before account cleanup; not image-edit pipeline evidence',pending:'Anonymous search/upload, motion positives, concurrent revoke/stream semantics, external originals and storage faults remain unverified'});

}catch(error){failure={message:error.message};}
finally{
 try{removeEditedRefs();}catch(error){failure??={message:error.message};}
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
 const summary={kind:'partial_shared_download_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Shared album/download subset; anonymous search/upload, motion and concurrent faults remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
