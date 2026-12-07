/** 验证独立FUTO Socket.IO在普通/维护模式的鉴权、重连与事件隔离；不执行备份或恢复。 */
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
let base=`http://${network.IPAddress}:2283`;
const runID=`futosocket1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let unknownOutcome;let cleanup;let adminToken;

/** redact 递归隐藏 value 中的会话和密钥字符串，保留正文结构供独立评审；布尔密码状态保留。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

/** 对 method/path 发起实际请求并严格核对 status；body 为协议 DTO，token 为本次内存会话。
 * 返回解析正文和响应头；只保存状态、标签与正文摘要，不把登录或密钥凭据写入证据。
 */
async function request(label,method,path,status,body,token,headers={}){
 const h={...headers};if(token)h.Authorization=`Bearer ${token}`;if(body!==undefined)h['content-type']='application/json';
 let response;try{response=await fetch(base+path,{method,headers:h,body:body===undefined?undefined:JSON.stringify(body),redirect:'manual',signal:AbortSignal.timeout(60000)});}catch(error){unknownOutcome={label,method,path,clientErrorName:error.name};throw error;}
 let bytes;try{bytes=Buffer.from(await response.arrayBuffer());}catch(error){unknownOutcome={label,method,path,clientErrorName:error.name};throw error;}const value=bytes.length?(response.headers.get("content-type")?.includes("json")?JSON.parse(bytes.toString()):bytes.toString()):null;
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
import {createRequire} from 'node:module';
const {io}=createRequire(resolve(repository,'e2e/package.json'))('socket.io-client');
const sockets=[],frames=[],backends=[],keys=[],observations=[],secrets=[];
const root='/data/'+runID;let entered=false,workerStopped=false,cookie;
/** save 持久化去敏帧和阶段观察；不保存握手头、Cookie或API key值。 */
function save(){let text=JSON.stringify(frames,null,2);for(const secret of secrets.filter(Boolean))text=text.replaceAll(secret,'<redacted>');writeFileSync(resolve(output,'frames.json'),text);writeFileSync(resolve(output,'observations.json'),JSON.stringify(observations,null,2));}
/** until 有界等待read满足predicate，title用于无凭据ASCII错误定位。 */
async function until(read,predicate,title,timeout=15000){const deadline=Date.now()+timeout;while(true){const value=await read();if(predicate(value))return value;assert(Date.now()<deadline,'Timed out: '+title);await new Promise(resolve=>setTimeout(resolve,100));}}
/** socketClient 创建label真实连接；path/headers只在内存用于握手，expected决定稳态接纳或拒绝。 */
async function socketClient(label,headers={},path='/api/futo-backups/socket.io',expected=true){const socket=io(base,{path,transports:['websocket'],forceNew:true,reconnection:false,autoConnect:false,extraHeaders:headers,timeout:5000});sockets.push(socket);let ended=false;socket.onAny((name,...args)=>frames.push({label,name,args:redact(args)}));socket.on('disconnect',reason=>{ended=true;observations.push({label,disconnected:true,reason});});socket.on('connect_error',()=>{ended=true;});socket.connect();await until(()=>expected?socket.connected:ended,Boolean,'socket '+label);assert.equal(socket.connected,expected);observations.push({label,connected:socket.connected,expected});return socket;}
/** reconnect 只重连当前socket同一凭据，不重签名、不替换身份或创建模拟事件。 */
async function reconnect(socket,label){socket.disconnect();socket.connect();await until(()=>socket.connected,Boolean,'reconnect '+label);observations.push({label,reconnected:true});}
/** createBackend 发起phase的真实HTTP变更，验证SQL提交及指定listeners的完整零参数JSON事件。
 * 只保存本轮不存在路径的本地描述符，不初始化目录、仓库或任务。
 */
async function createBackend(phase,listeners,headers,token){const localPath=root+'/'+phase;const response=await request('create-'+phase,'POST','/api/futo-backups/backend/local',201,{path:localPath},token,headers),backend=response.body.backend;backends.push(backend.id);assert.deepEqual(backend,{type:'local',id:backend.id,description:localPath,isOnline:true});assert.deepEqual(JSON.parse(sql(`BEGIN READ ONLY; SELECT configuration FROM futo_backups_backends WHERE id=${uuid(backend.id)}; COMMIT;`)),{type:'local',path:localPath});const name=JSON.stringify({type:'BackendCreate',backend});await until(()=>listeners.every(label=>frames.some(frame=>frame.label===label&&frame.name===name)),Boolean,'BackendCreate '+phase);await new Promise(resolve=>setTimeout(resolve,100));const matched=frames.filter(frame=>frame.name===name);assert.deepEqual(matched.map(frame=>frame.label).sort(),[...listeners].sort());for(const frame of matched)assert.deepEqual(frame.args,[]);observations.push({phase,backendID:backend.id,listeners,frames:matched.length,exactZeroArgumentEvent:true});save();}
/** mode 等待实际新API进程代报告maintenanceMode，刷新内部地址；不会重复业务请求。 */
async function mode(expected){await until(async()=>{const c=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(c.Image,identity.api);assert.equal(c.Config.Labels['com.docker.compose.project'],identity.project);base='http://'+c.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';try{const r=await fetch(base+'/api/server/config',{signal:AbortSignal.timeout(1000)});if(r.ok)return(await r.json()).maintenanceMode;}catch{}return undefined;},value=>value===expected,'API maintenance='+expected,90000);}
try{
 assert.equal(sql('SELECT count(*) FROM asset;'),'0');assert.equal(sql('SELECT count(*) FROM futo_backups_backends;'),'0');await mode(false);
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'))))).body.accessToken;secrets.push(adminToken);
 const credentials={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:'Socket isolation 1970',shouldChangePassword:false};secrets.push(credentials.password);const user=(await request('create-member','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const member=(await request('login-member','POST','/api/auth/login',201,credentials)).body.accessToken;secrets.push(member);
 const all=(await request('create-all-key','POST','/api/api-keys',201,{name:runID,permissions:['all']},adminToken)).body,min=(await request('create-min-key','POST','/api/api-keys',201,{name:runID+'-min',permissions:['user.read']},adminToken)).body;keys.push(all.apiKey.id,min.apiKey.id);secrets.push(all.secret,min.secret);
 const normal=await socketClient('normal-admin',{Authorization:'Bearer '+adminToken});await socketClient('normal-key',{'x-api-key':all.secret});await socketClient('normal-anonymous',{},undefined,false);await socketClient('normal-member',{Authorization:'Bearer '+member},undefined,false);await socketClient('normal-limited',{'x-api-key':min.secret},undefined,false);await socketClient('normal-photo',{Authorization:'Bearer '+adminToken},'/api/socket.io');
 await createBackend('normal',['normal-admin','normal-key'],{},adminToken);await reconnect(normal,'normal-admin');await createBackend('normal-reconnected',['normal-admin','normal-key'],{},adminToken);
 // 维护鉴权场景沿用原维护测试的暂停方式，避免原worker同时切换维护状态；不更换或改写worker。
 execFileSync('docker',['stop','-t','15',identity.project+'-worker-1'],{stdio:'pipe'});workerStopped=true;
 const started=await request('enter-maintenance','POST','/api/admin/maintenance',201,{action:'start'},adminToken);cookie=started.headers.get('set-cookie').split(';')[0];secrets.push(cookie,cookie.slice(cookie.indexOf('=')+1));entered=true;await mode(true);await until(()=>sockets.every(socket=>!socket.connected),Boolean,'normal sockets closed by mode transition');observations.push({normalConnectionsClosedOnMaintenance:true});
 const maintenance=await socketClient('maintenance-cookie',{Cookie:cookie});await socketClient('maintenance-cookie-two',{Cookie:cookie});await socketClient('maintenance-normal-bearer',{Authorization:'Bearer '+adminToken},undefined,false);await socketClient('maintenance-normal-key',{'x-api-key':all.secret},undefined,false);await socketClient('maintenance-anonymous',{},undefined,false);const signatureAt=cookie.lastIndexOf('.')+1;assert(signatureAt>0);const badCookie=cookie.slice(0,signatureAt)+(cookie[signatureAt]==='A'?'B':'A')+cookie.slice(signatureAt+1);secrets.push(badCookie,badCookie.slice(badCookie.indexOf('=')+1));await socketClient('maintenance-bad-cookie',{Cookie:badCookie},undefined,false);await socketClient('maintenance-photo-public',{},'/api/socket.io');
 await createBackend('maintenance',['maintenance-cookie','maintenance-cookie-two'],{Cookie:cookie});await reconnect(maintenance,'maintenance-cookie');await createBackend('maintenance-reconnected',['maintenance-cookie','maintenance-cookie-two'],{Cookie:cookie});
 await request('exit-maintenance','POST','/api/admin/maintenance',201,{action:'end'},undefined,{Cookie:cookie});entered=false;await mode(false);await until(()=>sockets.every(socket=>!socket.connected),Boolean,'maintenance sockets closed on exit');observations.push({maintenanceConnectionsClosedOnExit:true});execFileSync('docker',['start',identity.project+'-worker-1'],{stdio:'pipe'});workerStopped=false;
 await socketClient('restored-admin',{Authorization:'Bearer '+adminToken});await socketClient('restored-key',{'x-api-key':all.secret});await socketClient('restored-maintenance-cookie',{Cookie:cookie},undefined,false);await createBackend('normal-restored',['restored-admin','restored-key'],{},adminToken);
 assert.equal(frames.filter(frame=>frame.name.startsWith('{"type":"BackendCreate"')).length,10);assert(!frames.some(frame=>frame.name.startsWith('{"type":"BackendCreate"')&&(/photo|anonymous|member|limited|bad-cookie|normal-bearer|normal-key|restored-maintenance-cookie/.test(frame.label)&&!['normal-key'].includes(frame.label))));
 const exists=execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','console.log(require("node:fs").existsSync(process.argv[1]))',root],{encoding:'utf8'}).trim();assert.equal(exists,'false');observations.push({noFilesystemCreated:true});save();
}catch(error){let message=String(error.message);for(const secret of secrets.filter(Boolean))message=message.replaceAll(secret,'<redacted>');failure={message};}
finally{
 try{for(const socket of sockets)socket.disconnect();if(entered){await mode(true);await request('cleanup-maintenance-exit','POST','/api/admin/maintenance',201,{action:'end'},undefined,{Cookie:cookie});entered=false;await mode(false);}if(workerStopped){execFileSync('docker',['start',identity.project+'-worker-1'],{stdio:'pipe'});workerStopped=false;}
 if(backends.length)sql(`DELETE FROM futo_backups_backends WHERE id IN (${backends.map(uuid).join(',')});`);for(const id of keys)await request('cleanup-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);for(const user of users){await request('cleanup-member','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await until(()=>sql(`SELECT count(*) FROM "user" WHERE id=${uuid(user.id)};`),value=>value==='0','member cleanup',30000);}assert.equal(sql('SELECT count(*) FROM futo_backups_backends;'),'0');await mode(false);cleanup={backends:0,users:0,keysRemoved:true,maintenanceModeRestored:true,originalWorkerRestored:true,noMediaOrRepositoryCreated:true};
 }catch(error){failure??={message:String(error.message)};}
 save();const summary={kind:'futo_socket_lifecycle_http_evidence',runID,apiImage:identity.api,requests:records.length,passed:records.filter(row=>row.result==='passed').length,failed:records.filter(row=>row.result==='failed').length,assertionsPassed:!failure,failure,observations,cleanup,evidence:output,scope:'Normal/maintenance FUTO Socket.IO authentication, explicit reconnect, exact BackendCreate events, photo-channel isolation and return to normal. No job/proxy/Restic backend, mixed-process or revocation-race acceptance claim.'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
