/** 通过独立 HTTP 客户端验证重复分组读取/解除/处置、原 worker 旁车与跨用户边界；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {createRequire} from 'node:module';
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
const runID=`resolve1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let cleanup;let adminToken;let restoreConfig;const sockets=[];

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
 * 此入口只读核验本轮持久化及清理终态，不作为业务写 API 的替代。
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
async function metadata(id,ownerID){const deadline=Date.now()+60000;while(true){const rows=JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('id',a.id,'width',a.width,'height',a.height,'state',t.status,'attempts',t.attempts,'thumbnail',f.path,'size',e."fileSizeInByte")),'[]'::json) FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='thumbnail' AND NOT f."isEdited" WHERE a.id=${uuid(id)} AND a."ownerId"=${uuid(ownerID)}; COMMIT;`));const row=rows[0];assert(row?.state!=='failed',JSON.stringify(row));if(row?.state==='completed'){assert.equal(sql("SELECT count(*) FROM asset WHERE id="+uuid(id)+" AND \"fileCreatedAt\">='1970-01-01T00:00:00Z' AND \"fileCreatedAt\"<'1971-01-01T00:00:00Z';"),'1','Worker media timestamp must remain in 1970');return row};assert(Date.now()<deadline,'Original worker did not complete actual metadata');await new Promise(resolve=>setTimeout(resolve,300));}}


/** setGroup 通过 actor 的真实批量修改接口将 ids 关联至 group，不以 SQL 伪造分组。 */
/** editState 独立读取 id 的本轮元数据/任务状态，不代替资产更新 HTTP；所有 ID 来自本轮上传。 */
function editState(id){return JSON.parse(sql(`SELECT row_to_json(x) FROM (SELECT a.id,a.visibility,a."isFavorite",a."duplicateId",a."originalPath",a."fileCreatedAt",a."localDateTime",e.tags,e.description,e.rating,e.latitude,e.longitude,e."dateTimeOriginal",e."timeZone",e."lockedProperties",t.status,t."completedAt",(SELECT f.path FROM asset_file f WHERE f."assetId"=a.id AND f.type='sidecar' AND NOT f."isEdited") AS sidecar FROM asset a LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' WHERE a.id=${uuid(id)}) x;`));}
/** afterSidecar 等待 id 在原 worker 完成新一轮提取及相关任务终态且有实际旁车，before 为写入前记录，predicate 检查期望业务值。 */
async function afterSidecar(id,before,predicate){const deadline=Date.now()+60000;while(true){const row=editState(id);writeFileSync(resolve(output,'terminal-'+id+'.json'),JSON.stringify(row,null,2));assert(row.status!=='failed','Original metadata worker failed');if(row.sidecar&&row.status==='completed'&&row.completedAt!==before.completedAt&&predicate(row)&&sql('SELECT count(*) FROM fork_asset_task_status WHERE "assetId"='+uuid(id)+' AND status IN (\'queued\',\'running\');')==='0'){assert(row.sidecar.startsWith('/data/upload/'));return row;}assert(Date.now()<deadline,'Sidecar/metadata terminal assertion did not become true');await new Promise(resolve=>setTimeout(resolve,250));}}
/** sidecarTags 只读取本轮 id 已登记且归属 owner 的旁车，由独立 ExifTool 解码，返回所需字段。 */
function sidecarTags(id,owner){const row=editState(id);assert(row.sidecar.startsWith('/data/upload/'+owner+'/'));return JSON.parse(execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e','const {exiftool}=require("exiftool-vendored");exiftool.read(process.argv[1]).then(t=>process.stdout.write(JSON.stringify({TagsList:t.TagsList,Description:t.Description,Rating:t.Rating,DateTimeOriginal:t.DateTimeOriginal?.toString(),GPSLatitude:t.GPSLatitude,GPSLongitude:t.GPSLongitude}))).finally(()=>exiftool.end());',row.sidecar],{encoding:'utf8'}));}

/** setGroup 通过 HTTP 给本轮 actor 的 ids 设置 group；不以 SQL 写入业务数据。 */
async function setGroup(label,actor,ids,group){await request(label,'PUT','/api/assets',204,{ids,duplicateId:group},actor.accessToken);}
try{
 const creds=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,creds)).body.accessToken;const actors=[];for(const name of ['a','b']){const credentials={email:runID+'-'+name+'@example.invalid',password:randomBytes(20).toString('hex'),name,avatarColor:'blue',shouldChangePassword:false};const u=(await request('create-'+name,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:u.id});actors.push({...((await request('login-'+name,'POST','/api/auth/login',201,credentials)).body),id:u.id});}const [a,b]=actors;
 assert.deepEqual((await request('initial-list','GET','/api/duplicates',200,undefined,a.accessToken)).body,[]);
 const media=[];for(const [i,name,actor,visibility]of [[0,'a1',a,'timeline'],[1,'a2',a,'timeline'],[2,'a3',a,'archive'],[3,'a4',a,'hidden'],[4,'a5',a,'timeline'],[5,'b1',b,'timeline'],[6,'b2',b,'timeline']]){const date='1970-01-'+String(i+2).padStart(2,'0');const bytes=Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="'+date+'T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="blue"/><desc>duplicate-'+name+'</desc></svg>');const v=await upload('upload-'+name,actor.accessToken,bytes,name+'.svg',201,{visibility});assets.push(v.id);await metadata(v.id,actor.id);media.push({id:v.id,bytes,actor,name});}const [a1,a2,a3,a4,a5,b1,b2]=media;
 const g1=randomUUID(),g2=randomUUID(),single=randomUUID(),gb=randomUUID();await setGroup('group-main',a,[a1.id,a2.id],g1);await setGroup('group-hidden',a,[a3.id,a4.id],g2);await setGroup('group-singleton',a,[a5.id],single);await setGroup('group-other',b,[b1.id,b2.id],gb);
 const listed=(await request('list-visible-group','GET','/api/duplicates',200,undefined,a.accessToken)).body;assert.equal(listed.length,1);assert.equal(listed[0].duplicateId,g1);assert.deepEqual(listed[0].assets.map(x=>x.id),[a1.id,a2.id]);assert.deepEqual(listed[0].suggestedKeepAssetIds,[a2.id]);assert(listed[0].assets.every(x=>Array.isArray(x.tags)&&x.exifInfo&&!('owner'in x)&&!('stack'in x)));assert.equal(sql('SELECT count(*) FROM asset WHERE id='+uuid(a5.id)+' AND "duplicateId" IS NULL;'),'1');assert.equal(sql('SELECT count(*) FROM asset WHERE "ownerId"='+uuid(a.id)+' AND "duplicateId"='+uuid(g2)+';'),'2');
 const beforeRicher=editState(a1.id);await request('richer-exif','PUT','/api/assets/'+a1.id,200,{description:'Richer EXIF'},a.accessToken);await afterSidecar(a1.id,beforeRicher,r=>r.description==='Richer EXIF'&&!r.lockedProperties?.length);const tag=(await request('tag-create','POST','/api/tags',201,{name:'Duplicate tag'},a.accessToken)).body;const beforeFirstTag=editState(a1.id);await request('tag-associate','PUT','/api/tags/'+tag.id+'/assets',200,{ids:[a1.id]},a.accessToken);await afterSidecar(a1.id,beforeFirstTag,r=>r.tags?.includes(tag.value)&&!r.lockedProperties?.length);const richer=(await request('list-richer-suggestion','GET','/api/duplicates',200,undefined,a.accessToken)).body;assert.deepEqual(richer[0].suggestedKeepAssetIds,[a1.id]);assert.equal(richer[0].assets[0].tags[0].id,tag.id);
 await request('other-cannot-dismiss','DELETE','/api/duplicates/'+g1,400,undefined,b.accessToken);await request('mixed-bulk-denied','DELETE','/api/duplicates',400,{ids:[g1,gb]},a.accessToken);assert.equal(sql('SELECT count(*) FROM asset WHERE "ownerId"='+uuid(a.id)+' AND "duplicateId"='+uuid(g1)+';'),'2');await request('dismiss-main','DELETE','/api/duplicates/'+g1,204,undefined,a.accessToken);await request('dismiss-repeat-denied','DELETE','/api/duplicates/'+g1,400,undefined,a.accessToken);await request('dismiss-empty','DELETE','/api/duplicates',204,{ids:[]},a.accessToken);await request('dismiss-hidden-bulk','DELETE','/api/duplicates',204,{ids:[g2,g2]},a.accessToken);assert.deepEqual((await request('list-after-dismiss','GET','/api/duplicates',200,undefined,a.accessToken)).body,[]);assert.equal(sql('SELECT count(*) FROM asset WHERE "ownerId"='+uuid(a.id)+' AND "duplicateId" IS NOT NULL;'),'0');assert.equal((await request('other-group-preserved','GET','/api/duplicates',200,undefined,b.accessToken)).body[0].duplicateId,gb);
 const key=(await request('key-create','POST','/api/api-keys',201,{name:runID,permissions:['duplicate.read']},a.accessToken)).body;await request('key-read','GET','/api/duplicates',200,undefined,undefined,{'x-api-key':key.secret});await request('key-dismiss-denied','DELETE','/api/duplicates/'+gb,403,undefined,undefined,{'x-api-key':key.secret});await request('anonymous-list','GET','/api/duplicates',401);await request('anonymous-dismiss','DELETE','/api/duplicates/'+gb,401);await request('anonymous-bulk','DELETE','/api/duplicates',401,{ids:[gb]});await request('invalid-id','DELETE','/api/duplicates/not-a-uuid',400,undefined,a.accessToken);await request('invalid-body','DELETE','/api/duplicates',400,{},a.accessToken);
 // 只使用本轮新建账号与图片复现原跨账号 UUID 清理副作用；候选明确采用 owner 限定，该差异不宣称基线等价。
 const collision=randomUUID();await setGroup('collision-singleton-a',a,[a1.id],collision);await setGroup('collision-pair-b',b,[b1.id,b2.id],collision);await request('collision-trigger-cleanup','GET','/api/duplicates',200,undefined,a.accessToken);const otherRemaining=Number(sql('SELECT count(*) FROM asset WHERE "ownerId"='+uuid(b.id)+' AND "duplicateId"='+uuid(collision)+';'));const reference=identity.api==='sha256:ef5e7436f168ec59ea40a5d682bd57d4982b2398373bafacaa38280154870166';assert.equal(otherRemaining,reference?0:2,'Explicit singleton owner-scope compatibility difference');protocolEvidence.push({kind:'intentional_reference_side_effect_difference',sourceExpectedOtherOwnerGroupRows:0,sourceGroupMemberCountBefore:2,observedOtherOwnerGroupRows:otherRemaining,ownerScopedCandidateRequired:!reference,scope:'Same duplicate UUID assigned by HTTP to two owned temporary accounts. Candidate fixes original cleanup UPDATE owner omission; this is recorded divergence, not full equivalence acceptance.'});

 // resolve 的全部资源均属于本轮；先验证失败请求不改状态，再验证合并/恢复与强制删除。
 const resolveGroup=randomUUID();await setGroup('resolve-group',a,[a1.id,a2.id,a3.id],resolveGroup);
 const resolvePath='/api/duplicates/resolve';
 /** resolveRequest 对 groups 发起带 actor 的实际处置请求，返回原逐组正文。 */
 async function resolveRequest(label,groups,actor=a,status=200){return (await request(label,'POST',resolvePath,status,{groups},actor.accessToken)).body;}
 const complete={duplicateId:resolveGroup,keepAssetIds:[a1.id],trashAssetIds:[a2.id,a3.id]};
 await resolveRequest('resolve-cross-owner',[complete],b,400);
 await resolveRequest('resolve-mixed-owner',[complete,{duplicateId:collision,keepAssetIds:[b1.id,b2.id],trashAssetIds:[]}],a,400);
 assert.equal(sql('SELECT count(*) FROM asset WHERE "duplicateId"='+uuid(resolveGroup)+' AND "deletedAt" IS NULL;'),'3');
 assert.deepEqual(await resolveRequest('resolve-overlap',[{...complete,keepAssetIds:[a1.id,a2.id]}]),[{id:resolveGroup,success:false,error:'validation',errorMessage:'An asset cannot be in both keepAssetIds and trashAssetIds'}]);
 assert.deepEqual(await resolveRequest('resolve-uncovered',[{...complete,trashAssetIds:[a2.id]}]),[{id:resolveGroup,success:false,error:'validation',errorMessage:'Every asset must be in either keepAssetIds or trashAssetIds'}]);
 assert.deepEqual(await resolveRequest('resolve-duplicate-trash',[{...complete,trashAssetIds:[a2.id,a2.id,a3.id]}]),[{id:resolveGroup,success:false,error:'no_permission',errorMessage:'No permission to delete assets'}]);
 assert.equal(sql('SELECT count(*) FROM asset WHERE "duplicateId"='+uuid(resolveGroup)+' AND "deletedAt" IS NULL;'),'3');
 const hiddenGroup=randomUUID();await setGroup('resolve-hidden-group',a,[a4.id],hiddenGroup);
 assert.deepEqual(await resolveRequest('resolve-hidden-not-found',[{duplicateId:hiddenGroup,keepAssetIds:[a4.id],trashAssetIds:[]}]),[{id:hiddenGroup,success:false,error:'not_found'}]);
 const multiGroup=randomUUID();await setGroup('resolve-multi-group',a,[a1.id,a2.id],multiGroup);const untouched=editState(a1.id);
 const allKeep={duplicateId:multiGroup,keepAssetIds:[a1.id,a2.id,b1.id],trashAssetIds:[]};
 assert.deepEqual(await resolveRequest('resolve-repeat-groups',[allKeep,allKeep]),[{id:multiGroup,success:true},{id:multiGroup,success:false,error:'not_found'}]);
 assert.equal(editState(a1.id).description,untouched.description);assert.equal(editState(a1.id).completedAt,untouched.completedAt);
 await setGroup('resolve-merge-group',a,[a1.id,a2.id,a3.id],resolveGroup);
 for(const [m,description,rating] of [[a1,' Alpha\r\nShared ',1],[a2,'Shared\nBeta',4],[a3,'Beta\nGamma',2]]){const before=editState(m.id);await request('merge-exif-'+m.name,'PUT','/api/assets/'+m.id,200,{description,rating,latitude:35.5,longitude:108.25},a.accessToken);await afterSidecar(m.id,before,r=>r.rating===rating&&!r.lockedProperties?.length);}
 await request('merge-favorite','PUT','/api/assets',204,{ids:[a2.id],isFavorite:true},a.accessToken);
 const secondTag=(await request('merge-tag-create','POST','/api/tags',201,{name:'Second duplicate tag'},a.accessToken)).body;let beforeTag=editState(a2.id);await request('merge-tag-associate','PUT','/api/tags/'+secondTag.id+'/assets',200,{ids:[a2.id]},a.accessToken);await afterSidecar(a2.id,beforeTag,r=>r.tags?.includes(secondTag.value)&&!r.lockedProperties?.length);
 const album1=(await request('merge-album-one','POST','/api/albums',201,{albumName:'Duplicate first',assetIds:[a2.id]},a.accessToken)).body;
 const album2=(await request('merge-album-two','POST','/api/albums',201,{albumName:'Duplicate second',assetIds:[a3.id],albumUsers:[{userId:b.id,role:'editor'}]},a.accessToken)).body;
 const viewerAlbum=(await request('merge-viewer-album','POST','/api/albums',201,{albumName:'Duplicate read only',assetIds:[a3.id],albumUsers:[{userId:a.id,role:'viewer'}]},b.accessToken)).body;
 const require=createRequire(resolve(repository,'e2e/package.json'));const {io}=require('socket.io-client');const frames=[];
 for(const [role,actor]of [['owner',a],['other',b]]){const socket=io(base,{path:'/api/socket.io',transports:['websocket'],forceNew:true,reconnection:false,autoConnect:false,extraHeaders:{Authorization:'Bearer '+actor.accessToken}});sockets.push(socket);socket.on('on_asset_trash',ids=>frames.push({role,ids}));await new Promise((ok,no)=>{const timer=setTimeout(()=>no(new Error('Socket connection timed out')),10000);socket.once('connect',()=>{clearTimeout(timer);ok();});socket.once('connect_error',no);socket.connect();});}
 const beforeMerge=editState(a1.id);const initialConfig=(await request('merge-config-read','GET','/api/system-config',200,undefined,adminToken)).body;assert.equal(initialConfig.trash.enabled,true);
 assert.deepEqual(await resolveRequest('resolve-merge-success',[{...complete,keepAssetIds:[a1.id,b1.id],trashAssetIds:[a2.id,a3.id,b2.id]}]),[{id:resolveGroup,success:true}]);
 const terminal=await afterSidecar(a1.id,beforeMerge,r=>r.description==='Alpha\nShared\nBeta\nGamma'&&r.rating===4&&r.tags?.length===2&&!r.lockedProperties?.length);assert.equal(terminal.isFavorite,true);assert.equal(terminal.visibility,'archive');assert.equal(terminal.latitude,35.5);assert.equal(terminal.longitude,108.25);assert.equal(terminal.duplicateId,null);
 const decoded=sidecarTags(a1.id,a.id);assert.equal(decoded.Description,'Alpha\nShared\nBeta\nGamma');assert.equal(decoded.Rating,4);assert.deepEqual(decoded.TagsList.sort(),['Duplicate tag','Second duplicate tag']);assert.equal(decoded.GPSLatitude,35.5);assert.equal(decoded.GPSLongitude,108.25);
 const detail=(await request('resolve-keeper-detail','GET','/api/assets/'+a1.id,200,undefined,a.accessToken)).body;assert.equal(detail.isFavorite,true);assert.equal(detail.visibility,'archive');assert.equal(detail.duplicateId,null);assert.deepEqual(detail.tags.map(x=>x.id).sort(),[tag.id,secondTag.id].sort());
 for(const [album,actor,expected]of [[album1,a,true],[album2,a,true],[viewerAlbum,b,false]]){const body=(await request('resolve-album-'+album.albumName,'GET','/api/albums/'+album.id,200,undefined,actor.accessToken)).body;assert.equal(body.id,album.id);assert.equal(sql('SELECT count(*) FROM album_asset WHERE "albumId"='+uuid(album.id)+' AND "assetId"='+uuid(a1.id)+';'),expected?'1':'0');}
 assert.equal(sql('SELECT count(*) FROM asset WHERE id IN ('+[a2.id,a3.id].map(uuid).join(',')+') AND status=\'trashed\' AND "deletedAt" IS NOT NULL AND "duplicateId" IS NULL;'),'2');
 const eventDeadline=Date.now()+10000;while(!frames.some(x=>x.role==='owner')){assert(Date.now()<eventDeadline,'Owner trash event missing');await new Promise(ok=>setTimeout(ok,50));}assert.deepEqual(frames.find(x=>x.role==='owner').ids,[a2.id,a3.id]);await new Promise(ok=>setTimeout(ok,200));assert(!frames.some(x=>x.role==='other'));
 writeFileSync(resolve(output,'resolve-socket-frames.json'),JSON.stringify(frames,null,2));
 await request('resolve-restore-trash','POST','/api/trash/restore/assets',200,{ids:[a2.id,a3.id]},a.accessToken);
 const resolveKey=(await request('resolve-key-create','POST','/api/api-keys',201,{name:'Duplicate resolve only',permissions:['duplicate.delete']},a.accessToken)).body;const keyGroup=randomUUID();await setGroup('resolve-key-group',a,[a5.id],keyGroup);
 assert.deepEqual((await request('resolve-key-only-scope','POST',resolvePath,200,{groups:[{duplicateId:keyGroup,keepAssetIds:[a5.id],trashAssetIds:[]}]},undefined,{'x-api-key':resolveKey.secret})).body,[{id:keyGroup,success:true}]);
 await request('resolve-read-key-denied','POST',resolvePath,403,{groups:[complete]},undefined,{'x-api-key':key.secret});await request('resolve-anonymous','POST',resolvePath,401,{groups:[complete]});
 await request('invalid-resolve-empty','POST',resolvePath,400,{groups:[]},a.accessToken);await request('invalid-resolve-array','POST',resolvePath,400,{groups:[{duplicateId:keyGroup,keepAssetIds:[],trashAssetIds:null}]},a.accessToken);
 protocolEvidence.push({kind:'Duplicate resolution merge, worker sidecar, per-group validation and scoped Socket.IO',mergeAlbumsChecked:3,viewerAlbumUnchanged:true,tagUnionPreserved:true,uniqueCoordinatesPreserved:true,sidecarIndependentlyDecoded:true,validationBeforeWrites:true,workerMediaRestored:true});

 for(const m of media){const response=await fetch(base+'/api/assets/'+m.id+'/original',{headers:{Authorization:'Bearer '+m.actor.accessToken},signal:AbortSignal.timeout(10000)});const bytes=Buffer.from(await response.arrayBuffer());records.push({label:'original-unchanged-'+m.name,method:'GET',path:'/api/assets/'+m.id+'/original',status:response.status,expectedStatus:200,result:response.status===200&&bytes.equals(m.bytes)?'passed':'failed'});assert.equal(response.status,200);assert(bytes.equals(m.bytes));}writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));protocolEvidence.push({kind:'HTTP duplicate list/dismiss with real EXIF/tag suggestion, mixed-owner authorization, singleton and hidden filtering',realHTTPMedia:7,originalBytesPreserved:true,fixtures:'HTTP XMP 1970 media and read-only SQL checks',pending:'Full DTO errors, stack/concurrency/fault boundaries and full parity remain open'});

 const forceGroup=randomUUID();await setGroup('resolve-force-group',a,[a5.id],forceGroup);restoreConfig=initialConfig;const forceConfig=structuredClone(initialConfig);forceConfig.trash.enabled=false;await request('resolve-disable-trash','PUT','/api/system-config',200,forceConfig,adminToken);
 assert.deepEqual(await resolveRequest('resolve-trash-disabled',[{duplicateId:forceGroup,keepAssetIds:[],trashAssetIds:[a5.id]}]),[{id:forceGroup,success:true}]);const forceDeadline=Date.now()+30000;while(sql('SELECT count(*) FROM asset WHERE id='+uuid(a5.id)+';')!=='0'){assert(Date.now()<forceDeadline,'Original worker did not delete resolved asset');await new Promise(ok=>setTimeout(ok,100));}
 await request('resolve-restore-config','PUT','/api/system-config',200,initialConfig,adminToken);restoreConfig=undefined;protocolEvidence.push({kind:'Trash disabled -> native AssetEmptyTrash -> original worker permanent deletion',asset:a5.id,removed:true,configurationRestored:true});

}catch(error){failure={message:error.message};}
finally{
 for(const socket of sockets)socket.disconnect();
 if(restoreConfig){try{await request("restore-config-finally","PUT","/api/system-config",200,restoreConfig,adminToken);}catch(error){failure??={message:error.message};}}
 try{

  if(users.length){
   const ids=users.map(u=>uuid(u.id)).join(',');
   // 只操作本客户端通过 HTTP 新建的账号与媒体，通过公开删除请求交由原 worker 清理。
   // 账号与全部媒体均为本轮 HTTP 创建，原 worker 负责实际文件和资产清理。
   let remaining=0;
   // 共享相簿两端同时删除会触发原 worker 的 FK 死锁；逐账号等待终态，避免夹具清理互相争用。
   for(const user of users){const result=(await request('cleanup-user-worker','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken)).body;assert.equal(result.status,'removing');const deadline=Date.now()+30000;while(sql('SELECT count(*) FROM "user" WHERE id='+uuid(user.id)+';')!=='0'){assert(Date.now()<deadline,'Original worker did not finish user deletion');await new Promise(resolve=>setTimeout(resolve,250));}}
   cleanup={method:'HTTP deletion -> BullMQ -> original TypeScript worker; read-only database terminal check',remainingUsers:remaining};
   assert.equal(cleanup.remainingUsers,0);assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');for(const user of users){const result=execFileSync('docker',['exec',`${identity.project}-worker-1`,'sh','-c','test ! -d "$1" || find "$1" -type f','fixture-check','/data/upload/'+user.id],{encoding:'utf8'}).trim();assert.equal(result,'');}cleanup.remainingAssets=0;cleanup.remainingOriginalFiles=[];
  }
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'partial_duplicate_resolve_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Duplicate list/dismiss/resolve success and validation subset. Intentional owner-scoped singleton cleanup difference recorded; full contracts remain open',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
