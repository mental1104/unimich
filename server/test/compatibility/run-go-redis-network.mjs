/** 通过专属TCP代理切断隔离API的Redis连接，验证在途HTTP、持久化与恢复；原worker和Redis保持正常。 */
import assert from 'node:assert/strict';
import {execFileSync,spawnSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {createRequire} from 'node:module';
import {fileURLToPath} from 'node:url';

const state=resolve(process.argv[2]??'');
assert.equal(process.argv.length,3,'One owned state path is required');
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
let base=`http://${network.IPAddress}:2283`;
const runID=`redisnetwork1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

const require=createRequire(resolve(repository,'e2e/package.json'));const {io}=require('socket.io-client');const sockets=[],frames=[];let original;
/** open 构造 role 的真实客户端，headers/options 为握手输入；所有事件在连接前登记，凭据不写证据。 */
function open(role,headers={},options={}){const socket=io(base,{path:'/api/socket.io',transports:['websocket'],forceNew:true,reconnection:false,autoConnect:false,extraHeaders:headers,...options});socket.onAny((event,...args)=>frames.push({role,event,args:redact(args)}));socket.on('disconnect',reason=>frames.push({role,event:'disconnect',reason}));sockets.push(socket);return socket;}
/** event 等待 socket 的 name 事件满足 predicate，返回首个参数；timeoutMs 为有界等待毫秒数，默认15秒。
 * 超时或连接错误即失败并清除监听；真实五分钟场景可显式延长，但不允许无限等待。
 */
function event(socket,name,predicate=()=>true,timeoutMs=15000){assert(Number.isInteger(timeoutMs)&&timeoutMs>0&&timeoutMs<=360000);return new Promise((resolve,reject)=>{const timer=setTimeout(()=>finish(new Error('Missing socket event '+name)),timeoutMs);const received=(...args)=>{if(predicate(...args))finish(null,args[0]);};const error=()=>finish(new Error('Socket connection failed'));function finish(error,value){clearTimeout(timer);socket.off(name,received);socket.off('connect_error',errorListener);if(error)reject(error);else resolve(value);}const errorListener=error;socket.on(name,received);socket.on('connect_error',errorListener);});}
/** rejected 验证 role 的握手在协议连接后收到原 unauthorized 并断开，不获得用户事件。 */
async function rejected(role,headers={},options={}){const socket=open(role,headers,options);const failed=event(socket,'error');const disconnected=event(socket,'disconnect');socket.connect();assert.equal(await failed,'unauthorized');await disconnected;assert(!frames.some(x=>x.role===role&&x.event==='on_server_version'));}

const composeFile=resolve(state,'compose.json'),originalText=readFileSync(composeFile,'utf8'),originalCompose=JSON.parse(originalText);
assert.equal(originalCompose.name,identity.project);assert(!Array.isArray(originalCompose.services.api.environment));
const proxyName=identity.project+'-redis-fault-'+runID.split('-').at(-1);
writeFileSync(resolve(output,'original-compose.json'),originalText,{mode:0o600});writeFileSync(resolve(output,'proxy.json'),JSON.stringify({name:proxyName,network:identity.project+'_default'}));
let proxyCreated=false,configured=false,actor,member,media,album,observed;
const peerBefore=Object.fromEntries(['worker','database','redis'].map(role=>[role,JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0]]));
for(const [role,peer]of Object.entries(peerBefore)){assert.equal(peer.Config.Labels['com.docker.compose.project'],identity.project);assert.equal(peer.Image,identity[role==='database'?'postgres':role]);}
/** safeText 只处理本轮私有日志/error文本，隐藏已知临时密码和内存会话；不输出原始环境。 */
function safeText(value){let text=String(value);for(const secret of [adminToken,actor?.accessToken,member?.accessToken].filter(Boolean))text=text.replaceAll(secret,'<redacted>');return text;}
/** proxyStart 建立只属于本次隔离栈的透明Redis TCP夹具；无主机端口、数据卷或API后端代理。 */
function proxyStart(){
 const env=originalCompose.services.api.environment;assert(!env.REDIS_URL,'Redis URL overrides are unsupported by this fixture');
 execFileSync('docker',['run','-d','--name',proxyName,'--network',identity.project+'_default','--label','com.docker.compose.project='+identity.project,'--label','unimich.fixture.run='+runID,'--read-only','--tmpfs','/data:rw,noexec,nosuid,size=1m','--cap-drop','ALL','--security-opt','no-new-privileges','--no-healthcheck','-e','FIXTURE_TARGET_HOST='+(env.REDIS_HOSTNAME||'redis'),'-e','FIXTURE_TARGET_PORT='+(env.REDIS_PORT||6379),'--entrypoint','node',identity.worker,'-e',"\nconst net=require('node:net'),http=require('node:http');\nlet blocked=false,accepted=0,rejected=0,dropped=0,forwardedBytes=0;const sockets=new Set();\n// 仅转发透明TCP字节，不解析、记录Redis命令或凭据；断连销毁连接两端，恢复只接受新的连接。\nnet.createServer(client=>{accepted++;if(blocked){rejected++;client.destroy();return;}const remote=net.connect({host:process.env.FIXTURE_TARGET_HOST,port:Number(process.env.FIXTURE_TARGET_PORT)});sockets.add(client);sockets.add(remote);client.on('error',()=>remote.destroy());remote.on('error',()=>client.destroy());client.on('close',()=>{sockets.delete(client);remote.destroy();});remote.on('close',()=>{sockets.delete(remote);client.destroy();});client.on('data',bytes=>forwardedBytes+=bytes.length);client.pipe(remote);remote.pipe(client);}).listen(6379,'0.0.0.0');\n// 控制端不暴露到宿主机，只有docker exec经loopback访问；返回计数而非任何业务字节。\nhttp.createServer((req,res)=>{if(req.method==='POST'&&req.url==='/down'){blocked=true;dropped+=sockets.size;for(const socket of sockets)socket.destroy();}else if(req.method==='POST'&&req.url==='/up'){blocked=false;}else if(req.method!=='GET'||req.url!=='/state'){res.writeHead(404);res.end();return;}res.setHeader('Content-Type','application/json');res.end(JSON.stringify({blocked,accepted,rejected,dropped,forwardedBytes,connections:sockets.size}));}).listen(6380,'127.0.0.1');\n"],{stdio:'pipe'});proxyCreated=true;
}
/** proxy 通过容器loopback切换action或读取计数；只有已核对所有权的本轮容器可控制。 */
function proxy(action='state'){
 const c=JSON.parse(execFileSync('docker',['inspect',proxyName]))[0];assert.equal(c.Config.Labels['unimich.fixture.run'],runID);assert.equal(c.Image,identity.worker);assert.equal(c.HostConfig.PortBindings&&Object.keys(c.HostConfig.PortBindings).length||0,0);assert.equal(c.Mounts.length,0);assert.equal(c.HostConfig.Tmpfs['/data'],'rw,noexec,nosuid,size=1m');
 const code='fetch("http://127.0.0.1:6380/'+action+'",{method:"'+(action==='state'?'GET':'POST')+'"}).then(async r=>{if(!r.ok)throw Error("Proxy control failed");console.log(await r.text());}).catch(e=>{console.error(e.message);process.exitCode=1;})';
 return JSON.parse(execFileSync('docker',['exec',proxyName,'node','-e',code],{encoding:'utf8',timeout:5000}));
}
/** proxyDrop 仅移除当前任务自己建立且标签一致的TCP夹具，不删除任何卷或应用容器。 */
function proxyDrop(){const c=JSON.parse(execFileSync('docker',['inspect',proxyName]))[0];assert.equal(c.Config.Labels['unimich.fixture.run'],runID);execFileSync('docker',['rm','-f',proxyName],{stdio:'pipe'});proxyCreated=false;}
/** configure 只重建API并等待真实ping；temporary选择专属TCP代理，false按原字节恢复Compose。
 * 原worker/数据库/Redis容器必须保持身份和启动时间不变，任何就绪超时均进入finally恢复。
 */
async function configure(temporary){
 const next=structuredClone(originalCompose);if(temporary){next.services.api.environment.REDIS_HOSTNAME=proxyName;next.services.api.environment.REDIS_PORT=6379;}
 writeFileSync(composeFile,temporary?JSON.stringify(next,null,2):originalText,{mode:0o600});configured=true;
 execFileSync('docker',['compose','-p',identity.project,'-f',composeFile,'up','-d','--no-deps','--force-recreate','api'],{stdio:'pipe'});
 await ready();
}
/** ready 只读等待当前API启动，按实时内部IP更新base，不重放业务操作。 */
async function ready(){const deadline=Date.now()+60000;while(Date.now()<deadline){const api=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(api.Image,identity.api);assert.equal(api.Config.Labels['com.docker.compose.project'],identity.project);base='http://'+api.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';try{const r=await fetch(base+'/api/server/ping',{signal:AbortSignal.timeout(1000)});if(r.ok)return;}catch{}await new Promise(resolve=>setTimeout(resolve,200));}throw Error('Owned API readiness timeout');}
/** logs 保存重建前的API日志，密码/会话从文本中移除；stage是固定本轮文件名。 */
function logs(stage){const value=spawnSync('docker',['logs','--timestamps',identity.project+'-api-1'],{encoding:'utf8',maxBuffer:16*1024*1024});writeFileSync(resolve(output,stage+'.log'),safeText((value.stdout||'')+(value.stderr||'')),{mode:0o600});}
/** observe 发送一次故障阶段的PUT新增请求并保留实际HTTP结果，包括超时；不把写入后500或丢失响应当作未写入。
 * 返回正文、耗时或网络错误，随后必须通过独立只读关系查询确认状态。
 */
async function observe(){const started=Date.now();try{const response=await fetch(base+'/api/albums/'+album.id+'/assets',{method:'PUT',headers:{Authorization:'Bearer '+actor.accessToken,'Content-Type':'application/json'},body:JSON.stringify({ids:[media.id]}),signal:AbortSignal.timeout(10000)});const body=await response.text();return {status:response.status,body:body?JSON.parse(body):null,elapsedMs:Date.now()-started};}catch(error){return {networkError:safeText(error.message),elapsedMs:Date.now()-started};}}
/** notificationJob 只读本轮album/member的原延迟通知；remove只用于明确的夹具准备或清理，不清空任何队列。
 * 返回存在性、状态及排程，必须核验任务名字和负载身份；活动任务不能强制删除。
 */
function notificationJob(action='snapshot'){
 const program=String.raw`const fs=require('node:fs'),assert=require('node:assert/strict'),{Queue}=require('/usr/src/app/server/node_modules/bullmq');(async()=>{const v=JSON.parse(fs.readFileSync(0,'utf8'));for(const id of [v.album,v.recipient])assert.match(id,/^[a-f0-9-]{36}$/i);assert(['snapshot','remove'].includes(v.action));const q=new Queue('notifications',{connection:{host:process.env.REDIS_HOSTNAME||'redis',port:Number(process.env.REDIS_PORT||6379),password:process.env.REDIS_PASSWORD||undefined,db:Number(process.env.REDIS_DBINDEX||0)},prefix:'immich_bull',skipMetasUpdate:true});try{const job=await q.getJob(v.album+'/'+v.recipient);if(!job){console.log(JSON.stringify({exists:false}));return;}assert.equal(job.name,'NotifyAlbumUpdate');assert.equal(job.data.id,v.album);assert.equal(job.data.recipientId,v.recipient);const state=await job.getState(),result={exists:true,state,name:job.name,delay:job.opts.delay,timestamp:job.timestamp};if(v.action==='remove'){assert.notEqual(state,'active');await job.remove();result.removed=true;}console.log(JSON.stringify(result));}finally{await q.close();}})().catch(e=>{console.error(e.message);process.exitCode=1;});`;
 return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',program],{input:JSON.stringify({action,album:album.id,recipient:member.id}),encoding:'utf8',timeout:15000}));
}
/** captureFault 切断现存Redis连接后发起新增请求，固定一秒后恢复；返回实际HTTP和持久化/队列/事件状态。
 * label区分已有及没有延迟任务；恢复前观测只保留证据，不将不同调度毫秒数归一化成相同行为。
 */
async function captureFault(label){
 const start=proxy('state');assert(!start.blocked);assert(start.forwardedBytes>0);const down=proxy('down');assert(down.blocked);assert(down.dropped>start.dropped);
 const events=frames.filter(f=>f.event==='on_album_update').length;let settled=false;
 const pending=observe().then(response=>{settled=true;return response;});await new Promise(resolve=>setTimeout(resolve,1000));
 const during={requestSettled:settled,relationCount:Number(sql(`BEGIN READ ONLY; SELECT count(*) FROM album_asset WHERE "albumId"=${uuid(album.id)} AND "assetId"=${uuid(media.id)}; COMMIT;`)),queueJob:notificationJob(),proxy:proxy('state')};
 const up=proxy('up');assert(!up.blocked);const response=await pending;await new Promise(resolve=>setTimeout(resolve,700));
 const row={label,response,during,relationCount:Number(sql(`BEGIN READ ONLY; SELECT count(*) FROM album_asset WHERE "albumId"=${uuid(album.id)} AND "assetId"=${uuid(media.id)}; COMMIT;`)),localEvents:frames.filter(f=>f.event==='on_album_update').length-events,apiRunning:JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0].State.Running,queueJob:notificationJob(),proxyAfter:proxy('state')};
 observed.cases.push(row);writeFileSync(resolve(output,'fault-observation.json'),JSON.stringify(observed,null,2));return row;
}

try{
 assert.equal(sql('BEGIN READ ONLY; SELECT count(*) FROM asset; COMMIT;'),'0');
 proxyStart();await configure(true);assert(proxy('state').forwardedBytes>0);
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 const credentials={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:runID,shouldChangePassword:false};const user=(await request('create-owner','POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actor={...(await request('login-owner','POST','/api/auth/login',201,credentials)).body,id:user.id};
 const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><rect width="96" height="64" fill="#2171b5"/><desc>${runID}</desc></svg>`);media=await upload('upload-owned',actor.accessToken,bytes,'publication.svg',201);assets.push(media.id);await metadata(media.id,actor.id);

 const memberCredentials={email:runID+'-member@example.invalid',password:randomBytes(20).toString('hex'),name:runID+'-member',shouldChangePassword:false};const memberUser=(await request('create-member','POST','/api/admin/users',201,memberCredentials,adminToken)).body;users.push({id:memberUser.id});member={...(await request('login-member','POST','/api/auth/login',201,memberCredentials)).body,id:memberUser.id};await request('disable-fixture-mail','PATCH','/api/users/me/preferences',200,{emailNotifications:{enabled:false}},member.accessToken);
 album=(await request('create-owned-album','POST','/api/albums',201,{albumName:runID,assetIds:[media.id],albumUsers:[{userId:member.id,role:'editor'}]},actor.accessToken)).body;
 const socket=open('owner',{Authorization:'Bearer '+actor.accessToken});const connected=event(socket,'on_server_version');socket.connect();await connected;
 const baselineEvent=event(socket,'on_album_update',id=>id===album.id);await request('baseline-remove','DELETE','/api/albums/'+album.id+'/assets',200,{ids:[media.id]},actor.accessToken);await baselineEvent;
 const baselineAdd=event(socket,'on_album_update',id=>id===album.id);await request('baseline-restore-relation','PUT','/api/albums/'+album.id+'/assets',200,{ids:[media.id]},actor.accessToken);await baselineAdd;
 const originalJob=notificationJob();assert.equal(originalJob.exists,true);assert.equal(originalJob.state,'delayed');assert.equal(originalJob.delay,300000);
 const prepare=event(socket,'on_album_update',id=>id===album.id);await request('prepare-empty-relation','DELETE','/api/albums/'+album.id+'/assets',200,{ids:[media.id]},actor.accessToken);await prepare;
 observed={fault:'API-only Redis TCP disconnect for 1000ms; worker/default Redis path unchanged',originalJob,cases:[]};
 const existing=await captureFault('existing-delayed-job');assert.equal(existing.relationCount,1);assert.equal(existing.apiRunning,true);
 // 只移除本轮已确认的延迟任务，并正常移除关系；随后独立覆盖无旧任务的新增分支。
 observed.fixtureRemovedOldJob=notificationJob('remove');
 await request('prepare-second-empty-relation','DELETE','/api/albums/'+album.id+'/assets',200,{ids:[media.id]},actor.accessToken);
 const absent=await captureFault('absent-job');assert.equal(absent.relationCount,1);assert.equal(absent.apiRunning,true);logs('fault-api');
 await ready();const retryEvents=frames.filter(f=>f.event==='on_album_update').length;const retry=(await request('recovery-duplicate-retry','PUT','/api/albums/'+album.id+'/assets',200,{ids:[media.id]},actor.accessToken)).body;
 assert.deepEqual(retry,[{id:media.id,success:false,error:'duplicate'}]);await new Promise(resolve=>setTimeout(resolve,100));observed.retry={response:retry,localEvents:frames.filter(f=>f.event==='on_album_update').length-retryEvents,queueJob:notificationJob()};
 await request('recovery-explicit-remove','DELETE','/api/albums/'+album.id+'/assets',200,{ids:[media.id]},actor.accessToken);await request('recovery-explicit-add','PUT','/api/albums/'+album.id+'/assets',200,{ids:[media.id]},actor.accessToken);
 observed.recoveryJob=notificationJob();assert.equal(observed.recoveryJob.exists,true);assert.equal(observed.recoveryJob.delay,300000);writeFileSync(resolve(output,'fault-observation.json'),JSON.stringify(observed,null,2));
 const original=await fetch(base+'/api/assets/'+media.id+'/original',{headers:{Authorization:'Bearer '+actor.accessToken}});assert.equal(original.status,200);assert(Buffer.from(await original.arrayBuffer()).equals(bytes));
}catch(error){failure={message:safeText(error.message)};}
finally{
 for(const socket of sockets)socket.disconnect();writeFileSync(resolve(output,'socket-frames.json'),JSON.stringify(frames,null,2));
 try{if(proxyCreated){try{proxy('up');}catch(error){writeFileSync(resolve(output,'proxy-recovery-error.json'),JSON.stringify({message:safeText(error.message)}));}}if(album&&member)notificationJob('remove');if(configured){logs('before-restore-api');await configure(false);}if(proxyCreated)proxyDrop();
  if(users.length){for(const user of users)await request('cleanup-owner','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);const deadline=Date.now()+30000;while(Number(sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id IN (${users.map(u=>uuid(u.id)).join(',')}); COMMIT;`))){assert(Date.now()<deadline,'Original worker cleanup timed out');await new Promise(resolve=>setTimeout(resolve,200));}}
  assert.equal(sql('BEGIN READ ONLY; SELECT (SELECT count(*) FROM asset),(SELECT count(*) FROM album),(SELECT count(*) FROM "user" WHERE "isAdmin"=false); COMMIT;'),'0|0|0');assert.equal(readFileSync(composeFile,'utf8'),originalText);
  for(const [role,before]of Object.entries(peerBefore)){const after=JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0];assert.equal(after.Id,before.Id);assert.equal(after.Image,before.Image);assert.equal(after.State.StartedAt,before.State.StartedAt);assert.equal(after.State.Running,true);}
  cleanup={configurationRestored:true,temporaryProxyDeleted:true,users:0,assets:0,albums:0,workerAndDependenciesNotRestarted:true};
 }catch(error){failure??={message:safeText(error.message)};}
 const summary={kind:'redis_network_fault_http_evidence',runID,apiImage:identity.api,requests:records.length,passed:records.filter(row=>row.result==='passed').length,failed:records.filter(row=>row.result==='failed').length,assertionsPassed:!failure,failure,observed,cleanup,scope:'API-only TCP reset/reconnection rejection for one second, existing/absent notification job and subsequent recovery. No Redis restart, packet loss after command acceptance, disk or full outage/load claim.',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
