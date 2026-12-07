/** 通过真实 Redis ACL 发布权限故障验证 HTTP、持久化及本地事件；仅改本轮 API 临时账号，finally 恢复配置与ACL。 */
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
const runID=`redispublication1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
const aclUser='fixture_'+runID.replaceAll('-','_'),aclPassword=randomBytes(32).toString('hex');
writeFileSync(resolve(output,'original-compose.json'),originalText,{mode:0o600});writeFileSync(resolve(output,'acl-user.json'),JSON.stringify({user:aclUser}),{mode:0o600});
let aclCreated=false,configured=false,actor,media,album,observed;
const peerBefore=Object.fromEntries(['worker','database','redis'].map(role=>[role,JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0]]));
for(const [role,peer]of Object.entries(peerBefore)){assert.equal(peer.Config.Labels['com.docker.compose.project'],identity.project);assert.equal(peer.Image,identity[role==='database'?'postgres':role]);}
/** safeText 只处理本轮私有日志/error文本，隐藏已知临时密码和内存会话；不输出原始环境。 */
function safeText(value){let text=String(value);for(const secret of [aclPassword,adminToken,actor?.accessToken].filter(Boolean))text=text.replaceAll(secret,'<redacted>');return text;}
/** acl 通过未更改的原worker默认Redis连接管理唯一临时用户；action只支持建立、授权/拒绝PUBLISH、探测及删除。
 * 返回去敏的权限探测与拒绝次数，密码只经stdin传入独立夹具进程，不修改default用户或清空ACL日志。
 */
function acl(action){
 const program=String.raw`const fs=require('node:fs'),assert=require('node:assert/strict'),Redis=require('/usr/src/app/server/node_modules/ioredis');
 (async()=>{const v=JSON.parse(fs.readFileSync(0,'utf8'));assert(/^fixture_redispublication1970_[0-9]+_[a-f0-9]+$/.test(v.user));const options={host:process.env.REDIS_HOSTNAME||'redis',port:Number(process.env.REDIS_PORT||6379),username:process.env.REDIS_USERNAME||undefined,password:process.env.REDIS_PASSWORD||undefined,db:Number(process.env.REDIS_DBINDEX||0),maxRetriesPerRequest:0};const admin=new Redis(options);admin.on('error',()=>{});let temporary;
 try{let result={action:v.action};if(v.action==='create'){assert.equal(await admin.acl('GETUSER',v.user),null);await admin.acl('SETUSER',v.user,'on','>'+v.password,'~*','&*','+@all');}
 else if(v.action==='deny')await admin.acl('SETUSER',v.user,'-publish');else if(v.action==='allow')await admin.acl('SETUSER',v.user,'+publish');else if(v.action==='drop')result.deleted=await admin.acl('DELUSER',v.user);
 else if(v.action==='probe'){temporary=new Redis({...options,username:v.user,password:v.password});temporary.on('error',()=>{});result.ping=await temporary.ping();result.eval=await temporary.eval('return 1',0);try{await temporary.publish(v.channel,'synthetic');result.publishDenied=false;}catch(error){assert(error.message.startsWith('NOPERM'));result.publishDenied=true;}}
 else if(v.action==='log'){const rows=await admin.acl('LOG',128);result.publishDenials=rows.map(row=>Object.fromEntries(Array.from({length:row.length/2},(_,i)=>[row[i*2],row[i*2+1]]))).filter(row=>row.username===v.user&&row.object==='publish').reduce((n,row)=>n+Number(row.count),0);}
 else throw Error('Unknown ACL fixture action');console.log(JSON.stringify(result));}finally{temporary?.disconnect();admin.disconnect();}})().catch(error=>{console.error(error.message);process.exitCode=1;});`;
 return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',program],{input:JSON.stringify({action,user:aclUser,password:aclPassword,channel:identity.project+':publication-fixture'}),encoding:'utf8',timeout:15000}));
}
/** configure 只重建API并等待真实ping；temporary选择专属Redis凭据，false按原字节恢复Compose。
 * 原worker/数据库/Redis容器必须保持身份和启动时间不变，任何就绪超时均进入finally恢复。
 */
async function configure(temporary){
 const next=structuredClone(originalCompose);if(temporary){next.services.api.environment.REDIS_USERNAME=aclUser;next.services.api.environment.REDIS_PASSWORD=aclPassword;}
 writeFileSync(composeFile,temporary?JSON.stringify(next,null,2):originalText,{mode:0o600});configured=true;
 execFileSync('docker',['compose','-p',identity.project,'-f',composeFile,'up','-d','--no-deps','--force-recreate','api'],{stdio:'pipe'});
 await ready();
}
/** ready 只读等待当前API启动，按实时内部IP更新base，不重放业务操作。 */
async function ready(){const deadline=Date.now()+60000;while(Date.now()<deadline){const api=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(api.Image,identity.api);assert.equal(api.Config.Labels['com.docker.compose.project'],identity.project);base='http://'+api.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';try{const r=await fetch(base+'/api/server/ping',{signal:AbortSignal.timeout(1000)});if(r.ok)return;}catch{}await new Promise(resolve=>setTimeout(resolve,200));}throw Error('Owned API readiness timeout');}
/** logs 保存重建前的API日志，密码/会话从文本中移除；stage是固定本轮文件名。 */
function logs(stage){const value=spawnSync('docker',['logs','--timestamps',identity.project+'-api-1'],{encoding:'utf8',maxBuffer:16*1024*1024});writeFileSync(resolve(output,stage+'.log'),safeText((value.stdout||'')+(value.stderr||'')),{mode:0o600});}
/** observe 发送唯一故障阶段的DELETE并保留实际HTTP结果，包括超时；不把写入后500或丢失响应当作未写入。
 * 返回正文、耗时或网络错误，随后必须通过独立只读关系查询确认状态。
 */
async function observe(){const started=Date.now();try{const response=await fetch(base+'/api/albums/'+album.id+'/assets',{method:'DELETE',headers:{Authorization:'Bearer '+actor.accessToken,'Content-Type':'application/json'},body:JSON.stringify({ids:[media.id]}),signal:AbortSignal.timeout(10000)});const body=await response.text();return {status:response.status,body:body?JSON.parse(body):null,elapsedMs:Date.now()-started};}catch(error){return {networkError:safeText(error.message),elapsedMs:Date.now()-started};}}
try{
 assert.equal(sql('BEGIN READ ONLY; SELECT count(*) FROM asset; COMMIT;'),'0');
 acl('create');aclCreated=true;await configure(true);
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 const credentials={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:runID,shouldChangePassword:false};const user=(await request('create-owner','POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actor={...(await request('login-owner','POST','/api/auth/login',201,credentials)).body,id:user.id};
 const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><rect width="96" height="64" fill="#2171b5"/><desc>${runID}</desc></svg>`);media=await upload('upload-owned',actor.accessToken,bytes,'publication.svg',201);assets.push(media.id);await metadata(media.id,actor.id);
 album=(await request('create-owned-album','POST','/api/albums',201,{albumName:runID,assetIds:[media.id]},actor.accessToken)).body;
 const socket=open('owner',{Authorization:'Bearer '+actor.accessToken});const connected=event(socket,'on_server_version');socket.connect();await connected;
 const baselineEvent=event(socket,'on_album_update',id=>id===album.id);await request('baseline-remove','DELETE','/api/albums/'+album.id+'/assets',200,{ids:[media.id]},actor.accessToken);await baselineEvent;
 const baselineAdd=event(socket,'on_album_update',id=>id===album.id);await request('baseline-restore-relation','PUT','/api/albums/'+album.id+'/assets',200,{ids:[media.id]},actor.accessToken);await baselineAdd;
 acl('deny');const probe=acl('probe');assert.equal(probe.ping,'PONG');assert.equal(probe.eval,1);assert.equal(probe.publishDenied,true);const before=acl('log').publishDenials,eventBefore=frames.filter(frame=>frame.event==='on_album_update').length;
 const response=await observe();await new Promise(resolve=>setTimeout(resolve,500));const after=acl('log').publishDenials;assert(after>before,'Target API did not exercise denied Redis PUBLISH');
 const relationCount=Number(sql(`BEGIN READ ONLY; SELECT count(*) FROM album_asset WHERE "albumId"=${uuid(album.id)} AND "assetId"=${uuid(media.id)}; COMMIT;`));assert.equal(relationCount,0,'Removal did not persist');
 const current=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];observed={fault:'temporary API Redis user denied PUBLISH; PING and EVAL allowed',probe,response,relationCount,localEvents:frames.filter(frame=>frame.event==='on_album_update').length-eventBefore,connected:socket.connected,apiRunning:current.State.Running,apiRestartCount:current.RestartCount,permissionDenials:after-before};writeFileSync(resolve(output,'fault-observation.json'),JSON.stringify(observed,null,2));logs('fault-api');
 acl('allow');
 // 原版可能在返回HTTP后因未处理发布拒绝而退出；按实际进程状态决定恢复，不把观测到的退出伪称自动恢复。
 const afterFault=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];observed.apiRestartRequiredForRecovery=!afterFault.State.Running;
 if(observed.apiRestartRequiredForRecovery)await configure(true);else await ready();
 writeFileSync(resolve(output,'fault-observation.json'),JSON.stringify(observed,null,2));socket.disconnect();const recovered=open('owner-recovered',{Authorization:'Bearer '+actor.accessToken});const version=event(recovered,'on_server_version');recovered.connect();await version;
 const recoveryEvent=event(recovered,'on_album_update',id=>id===album.id);await request('recovery-add','PUT','/api/albums/'+album.id+'/assets',200,{ids:[media.id]},actor.accessToken);await recoveryEvent;
 const original=await fetch(base+'/api/assets/'+media.id+'/original',{headers:{Authorization:'Bearer '+actor.accessToken}});assert.equal(original.status,200);assert(Buffer.from(await original.arrayBuffer()).equals(bytes));
}catch(error){failure={message:safeText(error.message)};}
finally{
 for(const socket of sockets)socket.disconnect();writeFileSync(resolve(output,'socket-frames.json'),JSON.stringify(frames,null,2));
 try{if(aclCreated)acl('allow');if(configured){logs('before-restore-api');await configure(false);}if(aclCreated){assert.equal(acl('drop').deleted,1);aclCreated=false;}
  if(users.length){for(const user of users)await request('cleanup-owner','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);const deadline=Date.now()+30000;while(Number(sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id IN (${users.map(u=>uuid(u.id)).join(',')}); COMMIT;`))){assert(Date.now()<deadline,'Original worker cleanup timed out');await new Promise(resolve=>setTimeout(resolve,200));}}
  assert.equal(sql('BEGIN READ ONLY; SELECT (SELECT count(*) FROM asset),(SELECT count(*) FROM album),(SELECT count(*) FROM "user" WHERE "isAdmin"=false); COMMIT;'),'0|0|0');assert.equal(readFileSync(composeFile,'utf8'),originalText);
  for(const [role,before]of Object.entries(peerBefore)){const after=JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0];assert.equal(after.Id,before.Id);assert.equal(after.Image,before.Image);assert.equal(after.State.StartedAt,before.State.StartedAt);assert.equal(after.State.Running,true);}
  cleanup={configurationRestored:true,temporaryACLUserDeleted:true,users:0,assets:0,albums:0,workerAndDependenciesNotRestarted:true};
 }catch(error){failure??={message:safeText(error.message)};}
 const summary={kind:'redis_publication_fault_http_evidence',runID,apiImage:identity.api,requests:records.length,passed:records.filter(row=>row.result==='passed').length,failed:records.filter(row=>row.result==='failed').length,assertionsPassed:!failure,failure,observed,cleanup,scope:'PUBLISH permission denial only; connection loss, Redis restart and queue command failure are not covered',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
