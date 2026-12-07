/** 通过独立 HTTP 客户端验证聚类组、人物共享、迁组归属和原 worker 派生图；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {queuePauseFixture} from './queue-pause-fixture.mjs';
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
const runID=`relations1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

const require=createRequire(resolve(repository,'e2e/package.json'));const {io}=require('socket.io-client');
const sockets=[],frames=[];const control=queuePauseFixture(identity);let queueSnapshot;
/** connected 为本轮 actor 建立公开 Socket.IO 会话，收集公开通知帧；返回已收到版本事件的连接。 */
async function connected(role,actor){
 const socket=io(base,{path:'/api/socket.io',transports:['websocket'],forceNew:true,reconnection:false,autoConnect:false,extraHeaders:{Authorization:'Bearer '+actor.accessToken}});
 sockets.push(socket);socket.on('on_notification',value=>frames.push({role,value}));
 const ready=new Promise((resolve,reject)=>{const timer=setTimeout(()=>reject(new Error('Socket not ready')),10000);socket.once('on_server_version',()=>{clearTimeout(timer);resolve()});socket.once('connect_error',error=>{clearTimeout(timer);reject(error)})});socket.connect();await ready;return socket;
}
/** waitFor 在 timeout 内等待 predicate 的异步可见结果，超时保留 label 供诊断。 */
async function waitFor(label,predicate,timeout=15000){const deadline=Date.now()+timeout;while(!predicate()){assert(Date.now()<deadline,label);await new Promise(resolve=>setTimeout(resolve,100));}}

try{
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b','c']){const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('user-create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actors.push({...((await request('user-login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id,cluster:user.clusterGroupId});}const[a,b,c]=actors;
 for(const actor of actors)await request('avatar-'+actor.id,'PUT','/api/users/me',200,{avatarColor:'blue'},actor.accessToken);
 await connected('a',a);await connected('b',b);await connected('c',c);
 assert.deepEqual((await request('requests-empty','GET','/api/cluster-groups/requests',200,undefined,b.accessToken)).body,[]);
 assert.deepEqual((await request('cluster-own-users','GET','/api/cluster-groups/'+a.cluster+'/users',200,undefined,a.accessToken)).body.map(u=>u.id),[a.id]);
 await request('cluster-foreign-users','GET','/api/cluster-groups/'+a.cluster+'/users',400,undefined,b.accessToken);
 await request('cluster-admin-no-bypass','GET','/api/cluster-groups/'+a.cluster+'/users',400,undefined,adminToken);
 await request('cluster-last-member','POST','/api/cluster-groups/'+a.cluster+'/leave',400,undefined,a.accessToken);
 await request('invite-self','PUT','/api/cluster-groups/'+a.cluster+'/requests',400,{userId:a.id},a.accessToken);
 await request('invite-absent','PUT','/api/cluster-groups/'+a.cluster+'/requests',400,{userId:randomUUID()},a.accessToken);
 const exclusive=(await request('exclusive-person','POST','/api/people',201,{name:'1970-exclusive'},b.accessToken)).body;
 const invite=(await request('invite-new','PUT','/api/cluster-groups/'+a.cluster+'/requests',201,{userId:b.id},a.accessToken)).body;
 assert.equal(invite.clusterGroupId,a.cluster);assert.equal(invite.userId,b.id);
 await waitFor('Recipient notification missing',()=>frames.some(f=>f.role==='b'&&f.value.type==='ClusterGroupRequest'));
 const notification=frames.find(f=>f.role==='b'&&f.value.type==='ClusterGroupRequest').value;assert.equal(notification.data,JSON.stringify({clusterGroupId:a.cluster}));assert.equal(notification.title,'Cluster Group Request');assert.equal(notification.description,'a asked you to join their cluster group');assert.equal(notification.level,'info');
 assert.deepEqual((await request('invite-duplicate','PUT','/api/cluster-groups/'+a.cluster+'/requests',200,{userId:b.id},a.accessToken)).body,invite);
 assert.equal(sql(`SELECT count(*) FROM notification WHERE "userId"=${uuid(b.id)} AND type='ClusterGroupRequest';`),'1');
 assert.deepEqual((await request('recipient-requests','GET','/api/cluster-groups/requests',200,undefined,b.accessToken)).body,[invite]);
 assert.deepEqual((await request('group-requests','GET','/api/cluster-groups/'+a.cluster+'/requests',200,undefined,a.accessToken)).body,[invite]);
 assert.deepEqual((await request('invited-group-requests','GET','/api/cluster-groups/'+a.cluster+'/requests',200,undefined,b.accessToken)).body,[invite]);
 assert.deepEqual((await request('invited-users','GET','/api/cluster-groups/'+a.cluster+'/users',200,undefined,b.accessToken)).body.map(u=>u.id),[a.id]);
 await request('invited-cannot-invite','PUT','/api/cluster-groups/'+a.cluster+'/requests',400,{userId:c.id},b.accessToken);
 await request('sender-cannot-accept','POST','/api/cluster-groups/requests/'+invite.id+'/accept',400,undefined,a.accessToken);
 await request('foreign-cannot-decline','DELETE','/api/cluster-groups/requests/'+invite.id,400,undefined,c.accessToken);
 await request('uppercase-request-denied','POST','/api/cluster-groups/requests/'+invite.id.toUpperCase()+'/accept',400,undefined,b.accessToken);
 await request('accept','POST','/api/cluster-groups/requests/'+invite.id+'/accept',204,undefined,b.accessToken);
 await request('accept-repeat','POST','/api/cluster-groups/requests/'+invite.id+'/accept',400,undefined,b.accessToken);
 assert.equal((await request('joined-user','GET','/api/users/me',200,undefined,b.accessToken)).body.clusterGroupId,a.cluster);
 assert.equal(sql(`SELECT "clusterGroupId" FROM person_group WHERE id=${uuid(exclusive.id)};`),a.cluster);
 assert.deepEqual((await request('caller-first-users','GET','/api/cluster-groups/'+a.cluster+'/users',200,undefined,b.accessToken)).body.map(u=>u.id),[b.id,a.id]);
 const declined=(await request('invite-c-decline','PUT','/api/cluster-groups/'+a.cluster+'/requests',201,{userId:c.id},a.accessToken)).body;
 await request('recipient-decline','DELETE','/api/cluster-groups/requests/'+declined.id,204,undefined,c.accessToken);
 const revoked=(await request('invite-c-revoke','PUT','/api/cluster-groups/'+a.cluster+'/requests',201,{userId:c.id},a.accessToken)).body;
 await request('member-revoke','DELETE','/api/cluster-groups/requests/'+revoked.id,204,undefined,b.accessToken);
 await request('revoked-visibility','GET','/api/cluster-groups/'+a.cluster+'/users',400,undefined,c.accessToken);
 const person=(await request('shared-person','POST','/api/people',201,{name:'1970-Alice',birthDate:'1970-01-02'},a.accessToken)).body;
 const spare=(await request('spare-person','POST','/api/people',201,{name:'1970-Spare'},a.accessToken)).body;
 await request('share-cross-cluster-denied','PUT','/api/people/users',400,{personIds:[person.id],sharedWithIds:[c.id],role:'read'},a.accessToken);
 await request('share-self-denied','PUT','/api/people/users',400,{personIds:[],sharedWithIds:[a.id],role:'read'},a.accessToken);
 await request('share-foreign-person-denied','PUT','/api/people/users',400,{personIds:[exclusive.id],sharedWithIds:[b.id],role:'read'},a.accessToken);
 await request('share-read','PUT','/api/people/users',200,{personIds:[person.id],sharedWithIds:[b.id],role:'read'},a.accessToken);
 const recipient=(await request('recipient-version','GET','/api/people/'+person.id,200,undefined,b.accessToken)).body;
 assert.equal(recipient.name,'1970-Alice');assert.equal(recipient.birthDate,'1970-01-02');assert.equal(recipient.sharedBy[0].role,'read');assert.equal(recipient.otherPeople[0].sharedById,a.id);
 let shares=(await request('shares-outgoing','GET','/api/people/users?direction=shared-by',200,undefined,a.accessToken)).body;assert.equal(shares.length,1);assert.equal(shares[0].sharedBy.id,a.id);assert.equal(shares[0].sharedWith.id,b.id);assert(!('role' in shares[0].sharedBy));
 assert.deepEqual((await request('shares-incoming','GET','/api/people/users?direction=shared-with',200,undefined,b.accessToken)).body,shares);
 assert.deepEqual((await request('shares-unrelated-filter','GET','/api/people/users?sharedById='+a.id,200,undefined,c.accessToken)).body,[]);
 assert.deepEqual((await request('shares-filter-role','GET','/api/people/users?role=admin&personId='+person.id,200,undefined,a.accessToken)).body,[]);
 await request('read-cannot-update-sender','PUT','/api/people/'+person.id,400,{userId:a.id,name:'forbidden'},b.accessToken);
 await request('read-local-name','PUT','/api/people/'+person.id,200,{name:'1970-local'},b.accessToken);
 assert.equal((await request('read-sender-name-kept','GET','/api/people/'+person.id,200,undefined,a.accessToken)).body.name,'1970-Alice');
 await request('share-write-upgrade','PUT','/api/people/users',200,{personIds:[person.id],sharedWithIds:[b.id],role:'write'},a.accessToken);
 await request('write-propagate-name','PUT','/api/people/'+person.id,200,{name:'1970-propagated'},b.accessToken);
 assert.equal((await request('write-sender-name','GET','/api/people/'+person.id,200,undefined,a.accessToken)).body.name,'1970-propagated');
 await request('write-target-name','PUT','/api/people/'+person.id,200,{userId:a.id,name:'1970-owner-only'},b.accessToken);
 assert.equal((await request('write-local-kept','GET','/api/people/'+person.id,200,undefined,b.accessToken)).body.name,'1970-propagated');
 await request('write-personal-fields-denied','PUT','/api/people/'+person.id,400,{userId:a.id,isHidden:true},b.accessToken);
 await request('write-cannot-delete-owner','DELETE','/api/people/'+person.id,400,{userId:a.id},b.accessToken);
 await request('override-unshare-noop','DELETE','/api/people/users',200,[{personId:person.id,sharedById:a.id,sharedWithId:b.id}],b.accessToken);
 assert.equal((await request('override-unshare-preserved','GET','/api/people/users?personId='+person.id,200,undefined,a.accessToken)).body.length,1);
 await request('unshare-owner','DELETE','/api/people/users',200,[{personId:person.id,sharedWithId:b.id}],a.accessToken);
 assert.equal((await request('unshare-keeps-recipient','GET','/api/people/'+person.id,200,undefined,b.accessToken)).body.name,'1970-propagated');
 assert.deepEqual((await request('unshare-empty','GET','/api/people/users',200,undefined,a.accessToken)).body,[]);
 await request('everyone-explicit-empty-wins','PUT','/api/people/users',200,{type:'everyone',personIds:[],sharedWithIds:[b.id],role:'read'},a.accessToken);
 assert.deepEqual((await request('empty-wins-verify','GET','/api/people/users',200,undefined,a.accessToken)).body,[]);
 await request('everyone','PUT','/api/people/users',200,{type:'everyone',sharedWithIds:[b.id],role:'admin'},a.accessToken);
 shares=(await request('everyone-verify','GET','/api/people/users?direction=shared-by&role=admin',200,undefined,a.accessToken)).body;assert.deepEqual(shares.map(x=>x.personId).sort(),[person.id,spare.id].sort());
 // 用两个 owner 的真实上传面孔证明迁移边界，不用 SQL 插入面孔或共享版本。
 const media=[];for(const actor of [a,b]){const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="80"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="120" height="80" fill="#2474c4"/><desc>${runID}-${actor.id}</desc></svg>`);const uploaded=await upload('media-'+actor.id,actor.accessToken,bytes,'1970.svg',201);assets.push(uploaded.id);await metadata(uploaded.id,actor.id);const path=sql(`SELECT "originalPath" FROM asset WHERE id=${uuid(uploaded.id)};`);originalFiles.push(path);media.push({id:uploaded.id,bytes,path,owner:actor});}
 assert.equal(sql(`SELECT count(*) FROM asset WHERE id IN (${assets.map(uuid).join(',')}) AND "fileCreatedAt">='1970-01-01T00:00:00Z' AND "fileCreatedAt"<'1971-01-01T00:00:00Z';`),'2');
 const fA=await createFace('face-a',a,person,media[0],10,10);const fB=await createFace('face-b',b,person,media[1],25,20);
 await waitThumbnail(person,a);const thumbB=await waitThumbnail(person,b);
 queueSnapshot=control('snapshot','facialRecognition');assert.deepEqual(queueSnapshot.pendingIDs,[]);control('restore','facialRecognition',{...queueSnapshot,paused:true});
 await request('regenerate-foreign','POST','/api/cluster-groups/'+a.cluster+'/regenerate-people',400,undefined,c.accessToken);
 await request('regenerate','POST','/api/cluster-groups/'+a.cluster+'/regenerate-people',204,undefined,b.accessToken);
 await request('regenerate-duplicate','POST','/api/cluster-groups/'+a.cluster+'/regenerate-people',204,undefined,a.accessToken);
 const jobs=(await request('regenerate-wire','GET','/api/queues/facialRecognition/jobs?status=waiting',200,undefined,adminToken)).body;
 assert.equal(jobs.length,1);assert.equal(jobs[0].name,'FacialRecognitionQueueAll');assert.deepEqual(jobs[0].data,{clusterGroupId:a.cluster,force:true});
 control('restore','facialRecognition',queueSnapshot);queueSnapshot=undefined;
 await waitFor('Owned regenerate job did not finish',()=>control('snapshot','facialRecognition').pendingIDs.length===0);
 await request('leave','POST','/api/cluster-groups/'+a.cluster+'/leave',204,undefined,b.accessToken);
 const left=(await request('left-user','GET','/api/users/me',200,undefined,b.accessToken)).body;assert.notEqual(left.clusterGroupId,a.cluster);
 assert.equal(sql(`SELECT "clusterGroupId" FROM person_group WHERE id=${uuid(exclusive.id)};`),left.clusterGroupId);
 const newID=sql(`SELECT "personGroupId" FROM person WHERE "ownerId"=${uuid(b.id)} AND name='1970-propagated';`);uuid(newID);assert.notEqual(newID,person.id);
 assert.equal(sql(`SELECT "personGroupId" FROM asset_face WHERE id=${uuid(fA.id)};`),person.id);assert.equal(sql(`SELECT "personGroupId" FROM asset_face WHERE id=${uuid(fB.id)};`),newID);
 assert.equal(sql(`SELECT count(*) FROM person WHERE "ownerId"=${uuid(a.id)} AND "personGroupId"=${uuid(person.id)};`),'1');
 await request('left-old-person-denied','GET','/api/people/'+person.id,400,undefined,b.accessToken);
 assert.equal((await request('left-new-person','GET','/api/people/'+newID,200,undefined,b.accessToken)).body.thumbnailPath,thumbB.path);
 await request('left-delete-retained-thumbnail','DELETE','/api/people/'+newID,204,undefined,b.accessToken);
 execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -f "$1"','person-thumbnail-check',thumbB.path]);
 await request('left-cannot-share-across-clusters','PUT','/api/people/users',400,{personIds:[person.id],sharedWithIds:[b.id],role:'read'},a.accessToken);
 await request('left-last-member','POST','/api/cluster-groups/'+left.clusterGroupId+'/leave',400,undefined,b.accessToken);
 for(const body of [{},{personIds:[person.id,person.id],sharedWithIds:[b.id],role:'read'},{personIds:[],sharedWithIds:[],role:'invalid'},{personIds:null,sharedWithIds:[],role:'read'},{type:'bad',sharedWithIds:[],role:'read'}])await request('invalid-share-'+records.length,'PUT','/api/people/users',400,body,a.accessToken);
 for(const query of ['?direction=bad','?role=READ','?personId=bad'])await request('invalid-search-'+records.length,'GET','/api/people/users'+query,400,undefined,a.accessToken);
 await request('invalid-unshare','DELETE','/api/people/users',400,[{personId:person.id}],a.accessToken);
 await request('empty-unshare','DELETE','/api/people/users',200,[],a.accessToken);
 for(const permissions of [['clusterGroup.read'],['clusterGroupRequest.read'],['person.read']]){
 const key=(await request('key-create-'+permissions[0],'POST','/api/api-keys',201,{name:runID,permissions},a.accessToken)).body;keys.push({id:key.id,token:a.accessToken});const headers={'x-api-key':key.secret};
 await request('key-users-'+permissions[0],'GET','/api/cluster-groups/'+a.cluster+'/users',permissions[0]==='clusterGroup.read'?200:403,undefined,undefined,headers);
 await request('key-requests-'+permissions[0],'GET','/api/cluster-groups/requests',permissions[0]==='clusterGroupRequest.read'?200:403,undefined,undefined,headers);
 await request('key-shares-'+permissions[0],'GET','/api/people/users',permissions[0]==='person.read'?200:403,undefined,undefined,headers);
 await request('key-share-denied-'+permissions[0],'PUT','/api/people/users',403,{personIds:[],sharedWithIds:[],role:'read'},undefined,headers);
 }
 for(const item of media)assert.equal(execFileSync('docker',['exec',identity.project+'-worker-1','sha1sum',item.path],{encoding:'utf8'}).split(' ')[0],createHash('sha1').update(item.bytes).digest('hex'));
 assert.equal(frames.filter(f=>f.role==='b'&&f.value.type==='ClusterGroupRequest').length,1);assert(!frames.some(f=>f.role==='a'));
 await request('anonymous-clusters','GET','/api/cluster-groups/requests',401);await request('anonymous-shares','GET','/api/people/users',401);
 protocolEvidence.push({routes:11,inviteDuplicateNotificationOnce:true,recipientRoomIsolated:true,threeShareRoles:true,readLocalNameAndWritePropagation:true,explicitEmptyWinsEveryone:true,realHTTPMedia:2,leaveClonesSharedID:true,leavePreservesExclusiveID:true,onlyOwnFacesMoved:true,retainedThumbnailDeleted:true,originalSHA1Unchanged:true,queuePayloadAndGlobalDedup:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 for(const socket of sockets)socket.disconnect();
 try{
 if(queueSnapshot)control('restore','facialRecognition',queueSnapshot);
 for(const key of keys)await request('cleanup-key','DELETE','/api/api-keys/'+key.id,204,undefined,key.token);
 for(const user of users)await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);
 if(users.length){const ids=users.map(u=>uuid(u.id)).join(',');await waitFor('User cleanup timed out',()=>sql(`SELECT count(*) FROM "user" WHERE id IN (${ids});`)==='0',60000);for(const table of ['person','asset'])assert.equal(sql(`SELECT count(*) FROM ${table} WHERE "ownerId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM cluster_group_request WHERE "userId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM person_user WHERE "sharedById" IN (${ids}) OR "sharedWithId" IN (${ids});`),'0');}
 if(assets.length)assert.equal(sql(`SELECT count(*) FROM asset_face WHERE "assetId" IN (${assets.map(uuid).join(',')});`),'0');
 if(keys.length)assert.equal(sql(`SELECT count(*) FROM api_key WHERE id IN (${keys.map(k=>uuid(k.id)).join(',')});`),'0');
 for(const path of [...originalFiles,...thumbnails.map(t=>t.path)])execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -f "$1"','fixture-file-terminal-check',path]);
 cleanup={remainingUsers:0,remainingPeople:0,remainingAssets:0,remainingFaces:0,remainingKeys:0,remainingRequests:0,remainingShares:0,remainingCapturedFiles:0};
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 writeFileSync(resolve(output,'socket-notifications.json'),JSON.stringify(frames,null,2));writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));
 const summary={kind:'people_relations_http_worker_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'11 cluster/person-sharing routes; HTTP data, original worker thumbnails, readonly SQL, recipient Socket.IO notifications, queue payload/dedup. Concurrent migration, injected failures, full recognition pipeline and mobile clients remain open',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}

