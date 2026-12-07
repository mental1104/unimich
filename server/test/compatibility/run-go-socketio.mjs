/** 通过独立 HTTP 客户端验证真实 Socket.IO 连接、用户房间、原 worker 广播与撤权；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {createRequire} from 'node:module';
import {fileURLToPath} from 'node:url';
import {runAlbumScenario} from './album-socket-scenario.mjs';

const state=resolve(process.argv[2]??'');
const realAlbumDelay=process.argv[3]==='--real-album-delay',workerBodies=process.argv[3]==='--worker-bodies';
assert(process.argv.length<=4&&(!process.argv[3]||realAlbumDelay||workerBodies),'Unknown Socket.IO fixture option');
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
const runID=`socket1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];const inputProofs=[],workerMediaProofs=[];let failure;let cleanup;let adminToken;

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
// 专项使用固定合成内容，两端可以直接比较SHA；第二张图另加标识，仍保持同账号内真实不同资产。
const mediaTag=workerBodies?'unimich-worker-events-1970':runID;
/** upload 发起 label 对应的真实 multipart；token 为本轮身份，bytes/filename 为合成媒体，expected 为状态码。
 * extra 覆盖已知表单字段，headers 为可选预判重头；返回解析正文，不保存凭据或媒体原文。
 */
async function upload(label,token,bytes,filename,expected,extra={},headers={}){
 const form=new FormData();for(const [key,value] of Object.entries({fileCreatedAt:'1970-01-02T12:00:00.000Z',fileModifiedAt:'1970-01-02T12:00:00.000Z',...extra}))form.set(key,value);
 form.set('assetData',new Blob([bytes]),filename);
 const response=await fetch(base+'/api/assets',{method:'POST',headers:{Authorization:`Bearer ${token}`,...headers},body:form,signal:AbortSignal.timeout(20000)});const value=await response.json();
 records.push({label,method:'POST',path:'/api/assets',status:response.status,expectedStatus:expected,result:response.status===expected?'passed':'failed',response:redact(value)});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,expected,`${label}: unexpected status`);if(workerBodies&&response.status===201){inputProofs.push({id:value.id,name:filename,bytes:bytes.length,sha1:createHash('sha1').update(bytes).digest('base64'),sha256:createHash('sha256').update(bytes).digest('hex')});writeFileSync(output+'/worker-input-proofs.json',JSON.stringify(inputProofs,null,2));}return value;
}
/** metadata 等待 id 在原 worker 实际完成，ownerID 限定本轮资产；返回独立只读查询的状态、尺寸与任务次数。 */
async function metadata(id,ownerID){const deadline=Date.now()+60000;while(true){const rows=JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('id',a.id,'width',a.width,'height',a.height,'state',t.status,'attempts',t.attempts,'thumbnail',f.path,'size',e."fileSizeInByte")),'[]'::json) FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='thumbnail' AND NOT f."isEdited" WHERE a.id=${uuid(id)} AND a."ownerId"=${uuid(ownerID)}; COMMIT;`));const row=rows[0];assert(row?.state!=='failed',JSON.stringify(row));if(row?.state==='completed'){if(workerBodies)recordWorkerMedia(id,ownerID);return row};assert(Date.now()<deadline,'Original worker did not complete actual metadata');await new Promise(resolve=>setTimeout(resolve,300));}}

/** recordWorkerMedia 独立读取本轮资产SQL和原片字节，链接HTTP真实输入，不把worker事件本身当成正确性参照。
 * id/ownerID来自本轮HTTP创建，路径先限制在该owner上传子树；只读取文件和元数据，不修改媒体。
 */
function recordWorkerMedia(id,ownerID){const row=JSON.parse(sql(`SELECT json_build_object('id',id,'ownerId',"ownerId",'name',"originalFileName",'path',"originalPath",'checksum',encode(checksum,'base64'),'createdAt',"createdAt",'updatedAt',"updatedAt")FROM asset WHERE id=${uuid(id)}AND "ownerId"=${uuid(ownerID)}`));const input=inputProofs.find(v=>v.id===id);assert(input&&input.name===row.name);assert.equal(row.checksum,input.sha1);assert(row.path.startsWith('/data/upload/'+ownerID+'/'));const disk=JSON.parse(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','const fs=require("fs"),c=require("crypto"),p=process.argv[1],root=process.argv[2];if(!fs.realpathSync(p).startsWith(root))throw Error("Unexpected fixture path");const b=fs.readFileSync(p);console.log(JSON.stringify({bytes:b.length,sha1:c.createHash("sha1").update(b).digest("base64"),sha256:c.createHash("sha256").update(b).digest("hex")}));',row.path,'/data/upload/'+ownerID+'/'],{encoding:'utf8'}));assert.equal(disk.bytes,input.bytes);assert.equal(disk.sha1,input.sha1);assert.equal(disk.sha256,input.sha256);workerMediaProofs.push({...row,input,disk});writeFileSync(output+'/worker-media-proofs.json',JSON.stringify(workerMediaProofs,null,2));}

const require=createRequire(resolve(repository,'e2e/package.json'));const {io}=require('socket.io-client');const sockets=[],frames=[];let original;
/** open 构造 role 的真实客户端，headers/options 为握手输入；所有事件在连接前登记，凭据不写证据。 */
function open(role,headers={},options={}){const socket=io(base,{path:'/api/socket.io',transports:['websocket'],forceNew:true,reconnection:false,autoConnect:false,extraHeaders:headers,...options});socket.onAny((event,...args)=>frames.push({role,event,...(workerBodies?{receivedAt:Date.now()}:{}),args:redact(args)}));socket.on('disconnect',reason=>frames.push({role,event:'disconnect',reason}));sockets.push(socket);return socket;}
/** event 等待 socket 的 name 事件满足 predicate，返回首个参数；timeoutMs 为有界等待毫秒数，默认15秒。
 * 超时或连接错误即失败并清除监听；真实五分钟场景可显式延长，但不允许无限等待。
 */
function event(socket,name,predicate=()=>true,timeoutMs=15000){assert(Number.isInteger(timeoutMs)&&timeoutMs>0&&timeoutMs<=360000);return new Promise((resolve,reject)=>{const timer=setTimeout(()=>finish(new Error('Missing socket event '+name)),timeoutMs);const received=(...args)=>{if(predicate(...args))finish(null,args[0]);};const error=()=>finish(new Error('Socket connection failed'));function finish(error,value){clearTimeout(timer);socket.off(name,received);socket.off('connect_error',errorListener);if(error)reject(error);else resolve(value);}const errorListener=error;socket.on(name,received);socket.on('connect_error',errorListener);});}
/** rejected 验证 role 的握手在协议连接后收到原 unauthorized 并断开，不获得用户事件。 */
async function rejected(role,headers={},options={}){const socket=open(role,headers,options);const failed=event(socket,'error');const disconnected=event(socket,'disconnect');socket.connect();assert.equal(await failed,'unauthorized');await disconnected;assert(!frames.some(x=>x.role===role&&x.event==='on_server_version'));}
/** restoreConfig 仅通过原 HTTP 管理接口恢复本专项修改的主题，不复用浏览器或生产凭据。 */
async function restoreConfig(){if(original){await request('restore-config','PUT','/api/admin/config',200,original,adminToken);original=undefined;}}
try{
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;const actors=[];for(const suffix of ['a','b']){const credentials={email:runID+'-'+suffix+'@example.invalid',password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actors.push({...((await request('login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id,credentials});}const[a,b]=actors;const version=(await request('version-reference','GET','/api/server/version',200)).body;
 await rejected('no-auth');await rejected('bad-bearer',{Authorization:'Bearer invalid'});await rejected('auth-payload',{}, {auth:{token:a.accessToken}});await rejected('query-session',{}, {query:{sessionKey:a.accessToken}});await rejected('share-over-session',{'x-immich-share-key':'invalid',Authorization:'Bearer '+a.accessToken});await rejected('bad-bearer-over-cookie',{Authorization:'Bearer invalid',Cookie:'immich_access_token='+a.accessToken});
 const allKey=(await request('all-key','POST','/api/api-keys',201,{name:'socket all',permissions:['all']},a.accessToken)).body.secret;const restrictedKey=(await request('restricted-key','POST','/api/api-keys',201,{name:'socket restricted',permissions:['asset.read']},a.accessToken)).body.secret;await rejected('restricted-key',{'x-api-key':restrictedKey});await rejected('query-key',{}, {query:{apiKey:allKey}});
 const accepted=[];for(const[role,headers]of [['a-bearer',{Authorization:'Bearer '+a.accessToken}],['a-cookie',{Cookie:'immich_access_token='+a.accessToken}],['a-legacy',{'x-immich-user-token':a.accessToken}],['a-session',{'x-immich-session-token':a.accessToken}],['a-api-key',{'x-api-key':allKey}],['b',{Authorization:'Bearer '+b.accessToken}]]){const socket=open(role,headers);const ready=event(socket,'on_server_version');socket.connect();assert.deepEqual(await ready,version);accepted.push(socket);}const[first,otherSession,,,apiKey,last]=accepted;
 const uploadEvent=event(first,'on_upload_success',x=>x.originalFileName==='socket.svg');const uploadV2=event(first,'AssetUploadReadyV2',x=>x.asset.originalFileName==='socket.svg');const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="#2171b5"/><desc>${mediaTag}</desc></svg>`);const uploaded=await upload('socket-upload',a.accessToken,bytes,'socket.svg',201);assets.push(uploaded.id);assert.equal((await uploadEvent).id,uploaded.id);assert.equal((await uploadV2).asset.id,uploaded.id);await metadata(uploaded.id,a.id);
 const notified=accepted.slice(0,5).map(x=>event(x,'on_asset_update',asset=>asset.id===uploaded.id&&asset.isFavorite));const updated=(await request('socket-update','PUT','/api/assets/'+uploaded.id,200,{isFavorite:true},a.accessToken)).body;const payloads=await Promise.all(notified);const expected=structuredClone(updated);for(const key of ['owner','tags','stack','taskStatuses'])delete expected[key];expected.people=[];for(const body of payloads)assert.deepEqual(body,expected);await request('cross-user-mutation-denied','PUT','/api/assets/'+uploaded.id,400,{isFavorite:false},b.accessToken);await new Promise(resolve=>setTimeout(resolve,200));assert(!frames.some(x=>x.role==='b'&&['on_asset_update','on_upload_success','AssetUploadReadyV2'].includes(x.event)));
 const sessionHash=createHash('sha256').update(b.accessToken).digest('hex');const sessionID=sql(`SELECT id FROM session WHERE token=decode('${sessionHash}','hex');`);uuid(sessionID);const revoked=event(last,'on_session_delete');const started=Date.now();await request('socket-logout','POST','/api/auth/logout',200,undefined,b.accessToken);assert.equal(await revoked,sessionID);assert(Date.now()-started>=400);assert.equal(last.connected,true);assert(!frames.some(x=>x.role.startsWith('a-')&&x.event==='on_session_delete'));await rejected('revoked-reconnect',{Authorization:'Bearer '+b.accessToken});
 original=(await request('config-original','GET','/api/admin/config',200,undefined,adminToken)).body;const config=structuredClone(original);config.theme.customCss=':root { --socket-fixture-1970: 1; }';const configEvents=accepted.map(x=>event(x,'on_config_update'));await request('config-trigger','PUT','/api/admin/config',200,config,adminToken);await Promise.all(configEvents);
 first.disconnect();const reconnected=open('a-reconnected',{Authorization:'Bearer '+a.accessToken});const ready=event(reconnected,'on_server_version');reconnected.connect();assert.deepEqual(await ready,version);const afterReconnect=event(reconnected,'on_asset_update',x=>x.id===uploaded.id&&!x.isFavorite);await request('after-reconnect','PUT','/api/assets/'+uploaded.id,200,{isFavorite:false},a.accessToken);assert.equal((await afterReconnect).id,uploaded.id);const bulk=event(otherSession,'on_asset_update',x=>x.id===uploaded.id&&x.isFavorite);await request('bulk-update','PUT','/api/assets',204,{ids:[uploaded.id],isFavorite:true},a.accessToken);assert.equal((await bulk).id,uploaded.id);
 const originalResponse=await fetch(base+'/api/assets/'+uploaded.id+'/original',{headers:{Authorization:'Bearer '+a.accessToken}});assert.equal(originalResponse.status,200);assert(Buffer.from(await originalResponse.arrayBuffer()).equals(bytes));protocolEvidence.push({kind:'Socket.IO client protocol, header-only authentication, scoped rooms, original worker broadcast, native update, logout and reconnect',clientVersion:require('socket.io-client/package.json').version,rejectedCases:9,acceptedCredentialForms:5,realHTTPMedia:1,completeNativeUpdateBodyCompared:true,workerUploadAndV2Received:true,configBroadcastReceivedByAllConnectedUsers:true,revocationDelayedAndConnectionPreserved:true,pending:'Release metadata notification, all remaining hooks, long heartbeats/backpressure, multi-API, transport faults and shutdown/race behavior remain unverified'});
 // 仅对本次上传的合成资产验证删除生命周期；监听先于 HTTP，避免快速广播丢失。
 const lifecyclePeers=[...accepted.slice(1,5),reconnected];
 // 使用实际 MP4 关联，而非 SQL 伪造视频类型；原 worker 只用于生成公开测试样本和处理任务。
 const video=execFileSync('docker',['exec',identity.project+'-worker-1','/usr/bin/ffmpeg','-v','error','-f','lavfi','-i','testsrc2=size=96x64:rate=12','-t','1','-threads','1','-c:v','libx264','-pix_fmt','yuv420p','-metadata','creation_time=1970-01-02T00:00:00Z','-movflags','frag_keyframe+empty_moov+default_base_moof','-f','mp4','pipe:1'],{maxBuffer:4*1024*1024});
 const initialMotionReady=event(reconnected,'on_upload_success',asset=>asset.originalFileName==='socket-motion.mp4');
 const initialMotionV2=event(reconnected,'AssetUploadReadyV2',value=>value.asset.originalFileName==='socket-motion.mp4');
 const motion=await upload('socket-upload-motion',a.accessToken,video,'socket-motion.mp4',201);assets.push(motion.id);
 assert.equal((await initialMotionReady).id,motion.id);assert.equal((await initialMotionV2).asset.id,motion.id);await metadata(motion.id,a.id);
 const hidden=Promise.all(lifecyclePeers.map(peer=>event(peer,'on_asset_hidden',id=>id===motion.id)));
 const linkedEvent=event(reconnected,'on_asset_update',asset=>asset.id===uploaded.id&&asset.livePhotoVideoId===motion.id);
 const linked=(await request('socket-link-motion','PUT','/api/assets/'+uploaded.id,200,{livePhotoVideoId:motion.id},a.accessToken)).body;
 assert.equal(linked.livePhotoVideoId,motion.id);for(const id of await hidden)assert.equal(id,motion.id);await linkedEvent;
 const repeated=event(reconnected,'on_asset_update',asset=>asset.id===uploaded.id&&asset.livePhotoVideoId===motion.id);
 await request('socket-link-already-hidden','PUT','/api/assets/'+uploaded.id,200,{livePhotoVideoId:motion.id},a.accessToken);await repeated;
 const shown=Promise.all(lifecyclePeers.map(peer=>event(peer,'on_upload_success',asset=>asset.id===motion.id)));
 const shownV2=event(reconnected,'AssetUploadReadyV2',value=>value.asset.id===motion.id);
 const unlinkedEvent=event(reconnected,'on_asset_update',asset=>asset.id===uploaded.id&&asset.livePhotoVideoId===null);
 const unlinked=(await request('socket-unlink-motion','PATCH','/api/assets/'+uploaded.id,200,{livePhotoVideoId:null},a.accessToken)).body;
 assert.equal(unlinked.livePhotoVideoId,null);await unlinkedEvent;
 for(const asset of await shown){assert.equal(asset.id,motion.id);assert.equal(asset.visibility,'timeline');}assert.equal((await shownV2).asset.id,motion.id);
 for(const role of ['a-cookie','a-legacy','a-session','a-api-key','a-reconnected'])assert.equal(frames.filter(frame=>frame.role===role&&frame.event==='on_asset_hidden'&&frame.args[0]===motion.id).length,1);
 assert(!frames.some(frame=>frame.role==='b'&&(frame.event==='on_asset_hidden'||(['on_upload_success','AssetUploadReadyV2'].includes(frame.event)&&JSON.stringify(frame.args).includes(motion.id)))));
 const motionOriginal=await fetch(base+'/api/assets/'+motion.id+'/original',{headers:{Authorization:'Bearer '+a.accessToken}});assert.equal(motionOriginal.status,200);assert(Buffer.from(await motionOriginal.arrayBuffer()).equals(video));
 protocolEvidence.push({kind:'Actual MP4 Live Photo link/unlink notifications',ownerConnections:5,hiddenOncePerConnection:true,repeatedHiddenLinkDoesNotRebroadcast:true,workerShownAndV2Received:true,unlinkedOriginalBytesEqual:true,crossUserMotionLeak:false});
 // 真实上传第二张图，避免用重复 ID 退化成单成员堆叠；等待原 worker 就绪后再观察手动堆叠事件。
 const secondBytes=Buffer.from(bytes.toString().replace(mediaTag,mediaTag+'-stack'));
 const secondReady=event(reconnected,'AssetUploadReadyV2',value=>value.asset.originalFileName==='socket-stack.svg');
 const second=await upload('socket-upload-stack-image',a.accessToken,secondBytes,'socket-stack.svg',201);assets.push(second.id);assert.equal((await secondReady).asset.id,second.id);await metadata(second.id,a.id);
 const bFresh=(await request('socket-b-fresh-login','POST','/api/auth/login',201,b.credentials)).body.accessToken;
 const activeOther=open('b-stacks',{Authorization:'Bearer '+bFresh});const otherReady=event(activeOther,'on_server_version');activeOther.connect();assert.deepEqual(await otherReady,version);
 /** stackRequest 在 HTTP 操作前监听5个本人连接；返回实际响应，缺失事件、错误状态或额外事件参数均失败。
  * label/method/path/status/body 是本轮明确的堆叠协议步骤，不接受其他栈或外部资产。
  */
 async function stackRequest(label,method,path,status,body){
  const notifications=Promise.all(lifecyclePeers.map(peer=>event(peer,'on_asset_stack_update')));
  const result=await request(label,method,path,status,body,a.accessToken);for(const value of await notifications)assert.equal(value,undefined);return result.body;
 }
 const stack=await stackRequest('socket-stack-create','POST','/api/stacks',201,{assetIds:[uploaded.id,second.id]});assert.equal(stack.primaryAssetId,uploaded.id);assert.equal(stack.assets.length,2);
 const beforeDenied=frames.filter(frame=>frame.event==='on_asset_stack_update').length;
 await request('socket-stack-foreign-denied','PUT','/api/stacks/'+stack.id,400,{primaryAssetId:second.id},bFresh);await new Promise(resolve=>setTimeout(resolve,100));assert.equal(frames.filter(frame=>frame.event==='on_asset_stack_update').length,beforeDenied);
 const primary=await stackRequest('socket-stack-primary','PUT','/api/stacks/'+stack.id,200,{primaryAssetId:second.id});assert.equal(primary.primaryAssetId,second.id);
 await stackRequest('socket-stack-noop','PATCH','/api/stacks/'+stack.id,200,{});
 await stackRequest('socket-stack-remove-member','DELETE','/api/stacks/'+stack.id+'/assets/'+uploaded.id,204);
 const remaining=(await request('socket-stack-member-read','GET','/api/stacks/'+stack.id,200,undefined,a.accessToken)).body;assert.deepEqual(remaining.assets.map(asset=>asset.id),[second.id]);
 await stackRequest('socket-stack-delete','DELETE','/api/stacks/'+stack.id,204);
 const recreated=await stackRequest('socket-stack-recreate','POST','/api/stacks',201,{assetIds:[uploaded.id,second.id]});
 await stackRequest('socket-stack-bulk-delete','DELETE','/api/stacks',204,{ids:[recreated.id]});
 assert.deepEqual((await request('socket-stack-final-read','GET','/api/stacks',200,undefined,a.accessToken)).body,[]);
 for(const role of ['a-cookie','a-legacy','a-session','a-api-key','a-reconnected']){const notifications=frames.filter(frame=>frame.role===role&&frame.event==='on_asset_stack_update');assert.equal(notifications.length,7);for(const frame of notifications)assert.deepEqual(frame.args,[]);}
 assert(!frames.some(frame=>frame.role.startsWith('b')&&frame.event==='on_asset_stack_update'));
 const secondOriginal=await fetch(base+'/api/assets/'+second.id+'/original',{headers:{Authorization:'Bearer '+a.accessToken}});assert.equal(secondOriginal.status,200);assert(Buffer.from(await secondOriginal.arrayBuffer()).equals(secondBytes));
 assert.equal(sql(`BEGIN READ ONLY; SELECT count(*) FROM stack WHERE "ownerId"=${uuid(a.id)}; COMMIT;`),'0');
 protocolEvidence.push({kind:'Stack create/primary/noop/remove/single-delete/recreate/bulk-delete notifications',ownerConnections:5,eventsPerConnection:7,eventArgumentsEmpty:true,foreignMutationDeniedWithoutEvent:true,activeOtherUserLeak:false,remainingOwnedStacks:0,secondOriginalBytesEqual:true});
 protocolEvidence.push(await runAlbumScenario({identity,base,output,runID,request,event,open,frames,peers:lifecyclePeers,a,b,bToken:bFresh,bSocket:activeOther,adminToken,assetIDs:[uploaded.id,second.id],originals:[{id:uploaded.id,bytes},{id:second.id,bytes:secondBytes}],original,realAlbumDelay}));
 for(const [label,method,path,status,body,name,array]of [
  ['socket-trash','DELETE','/api/assets',204,{ids:[uploaded.id]},'on_asset_trash',true],
  ['socket-restore','POST','/api/trash/restore/assets',200,{ids:[uploaded.id]},'on_asset_restore',true],
  ['socket-force-delete','DELETE','/api/assets',204,{ids:[uploaded.id],force:true},'on_asset_delete',false],
 ]){
  const received=Promise.all(lifecyclePeers.map(peer=>event(peer,name,value=>array?Array.isArray(value)&&value.includes(uploaded.id):value===uploaded.id)));
  await request(label,method,path,status,body,a.accessToken);
  for(const value of await received)assert.deepEqual(value,array?[uploaded.id]:uploaded.id);
  if(label==='socket-restore'){
   const restored=await fetch(base+'/api/assets/'+uploaded.id+'/original',{headers:{Authorization:'Bearer '+a.accessToken}});
   assert.equal(restored.status,200);assert(Buffer.from(await restored.arrayBuffer()).equals(bytes));
  }
 }
 const deletionDeadline=Date.now()+30000;
 while(sql(`BEGIN READ ONLY; SELECT count(*) FROM asset WHERE id=${uuid(uploaded.id)}; COMMIT;`)!=='0'){
  assert(Date.now()<deletionDeadline,'Original worker did not finish asset deletion');await new Promise(resolve=>setTimeout(resolve,250));
 }
 // 删除数据库行先于 FileDelete；继续等原片消失，避免把排队成功当成实际删除终态。
 assert(updated.originalPath.startsWith('/data/upload/'+a.id+'/'));
 while(true){
  const check=execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','if test -f "$1"; then echo present; else echo absent; fi','fixture-original-check',updated.originalPath],{encoding:'utf8'}).trim();
  if(check==='absent')break;
  assert.equal(check,'present');assert(Date.now()<deletionDeadline,'Original worker did not delete original file');await new Promise(resolve=>setTimeout(resolve,250));
 }
 await new Promise(resolve=>setTimeout(resolve,300));
 assert(!frames.some(frame=>frame.role.startsWith('b')&&['on_asset_trash','on_asset_restore','on_asset_delete'].includes(frame.event)));
 protocolEvidence.push({kind:'Owned synthetic asset trash/restore/permanent-delete lifecycle',ownerConnections:5,eventsPerConnection:3,restoredOriginalBytesEqual:true,workerDeletedDatabaseRow:true,workerDeletedOriginalFile:true,crossUserLifecycleLeak:false});
}catch(error){failure={message:error.message};}
finally{
 for(const socket of sockets)socket.disconnect();
 writeFileSync(resolve(output,'socket-frames.json'),JSON.stringify(frames,null,2));
 try{await restoreConfig();}catch(error){failure??={message:error.message};}
 try{

  if(users.length){
   const ids=users.map(u=>uuid(u.id)).join(',');
   // 只操作本客户端通过 HTTP 新建的账号与媒体，通过公开删除请求交由原 worker 清理。
   // 账号与全部媒体均为本轮 HTTP 创建，原 worker 负责实际文件和资产清理。
   for(const user of users){const result=(await request('cleanup-user-worker','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken)).body;assert.equal(result.status,'removing');}
   const deadline=Date.now()+30000;let remaining;
   while(true){remaining=Number(sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id IN (${ids}); COMMIT;`));if(remaining===0)break;assert(Date.now()<deadline,'Original worker did not finish user deletion');await new Promise(resolve=>setTimeout(resolve,250));}
   cleanup={method:'HTTP deletion -> BullMQ -> original TypeScript worker; read-only database terminal check',remainingUsers:remaining};
   assert.equal(cleanup.remainingUsers,0);assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');for(const user of users){const result=execFileSync('docker',['exec',`${identity.project}-worker-1`,'sh','-c','test ! -d "$1" || find "$1" -type f','fixture-check','/data/upload/'+user.id],{encoding:'utf8'}).trim();assert.equal(result,'');}cleanup.remainingAssets=0;cleanup.remainingOriginalFiles=[];if(workerBodies){for(const row of records.filter(v=>/^create-[ab]$/.test(v.label))){const group=row.response.clusterGroupId;uuid(group);sql(`DELETE FROM cluster_group g WHERE id=${uuid(group)}AND NOT EXISTS(SELECT 1 FROM public."user"u WHERE u."clusterGroupId"=g.id)AND NOT EXISTS(SELECT 1 FROM person_group p WHERE p."clusterGroupId"=g.id)`);}cleanup.remainingOwnedGroups=0;}
  }
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'partial_socketio_http_evidence',clientSHA256:createHash('sha256').update(readFileSync(fileURLToPath(import.meta.url))).digest('hex'),workerBodyFixtures:workerMediaProofs.length,apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Socket.IO subset; version-release metadata, all remaining event hooks, sustained heartbeat/reconnection load and multi-API/fault paths remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
