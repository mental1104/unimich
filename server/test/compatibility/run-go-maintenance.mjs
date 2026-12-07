import {createRequire} from 'node:module';
/** 通过独立 HTTP 客户端验证原维护模式、JWT、服务重建和协议通知；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,createHmac,randomBytes,randomUUID} from 'node:crypto';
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
const runID=`maintenance1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let cleanup;let adminToken;

/** redact 隐藏 value 内的认证字符串；保留错误、目录和字节摘要供对照。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

/** request 从隔离容器外发送 method/path；body 为 DTO 或 FormData，token/headers 仅在内存使用。
 * 严格核对 expected；返回实际 bytes/headers/解析正文，证据不保存 SQL 文件正文或凭据。
 */
async function request(label,method,path,expected,body,token,headers={}){
 const h={...headers};if(token)h.Authorization='Bearer '+token;
 if(body!==undefined&&!(body instanceof FormData))h['content-type']='application/json';
 const response=await fetch(base+path,{method,headers:h,body:body===undefined?undefined:body instanceof FormData?body:JSON.stringify(body),redirect:'manual',signal:AbortSignal.timeout(15000)});
 const bytes=Buffer.from(await response.arrayBuffer());const json=response.headers.get('content-type')?.includes('application/json');const value=json&&bytes.length?JSON.parse(bytes.toString()):null;
 records.push({label,method,path,status:response.status,expectedStatus:expected,result:response.status===expected?'passed':'failed',response:redact(value),bytes:bytes.length,sha256:json?undefined:createHash('sha256').update(bytes).digest('hex'),headers:Object.fromEntries(['content-type','content-disposition','cache-control','content-range','accept-ranges'].map(k=>[k,response.headers.get(k)]))});
 writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,expected,label);return {body:value,bytes,headers:response.headers};
}

/** sql 在本栈数据库强制只读，返回 statement 的纯文本结果，不写业务夹具。 */
function sql(statement){return execFileSync('docker',['exec','-i','-e','PGOPTIONS=-c default_transaction_read_only=on',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}

/** uuid 将本次 HTTP 返回的 UUID 验证后转为只读 SQL 常量。 */
function uuid(value){assert.match(value,/^[a-f0-9-]{36}$/i);return "'"+value+"'";}

/** waitFor 等待 predicate 真正成立，最多一分钟；label 标识失败，不伪造清理终态。 */
async function waitFor(label,predicate){const deadline=Date.now()+60000;while(!predicate()){assert(Date.now()<deadline,label);await new Promise(resolve=>setTimeout(resolve,150));}}

const root='/api/admin/maintenance',keys=[],sockets=[],frames=[],probes=[];const require=createRequire(resolve(repository,'e2e/package.json'));const {io}=require('socket.io-client');
let entered=false,stopped=false,cookie,originalName,backupsBefore;const protocolEvidence=[];

/** backupSnapshot 从已核验worker递归读取既有备份；目录和链接也纳入快照，不跟随链接，不改动文件。
 * 只排除根部探测会更新的.immich标记；返回排序的相对路径/类型和普通文件字节摘要，防止忽略子目录中的变化。
 */
function backupSnapshot(){
 const program=String.raw`const fs=require('fs'),crypto=require('crypto'),path=require('path'),entries=[];
 /** visit 只遍历relative对应的当前备份树，链接记录目标而不读取目标内容，输出到共享entries。 */
 function visit(relative){for(const name of fs.readdirSync('/data/backups/'+relative).sort()){if(relative===''&&name==='.immich')continue;const item=path.posix.join(relative,name),absolute='/data/backups/'+item,stat=fs.lstatSync(absolute);if(stat.isDirectory()){entries.push({name:item,type:'directory'});visit(item);}else if(stat.isFile())entries.push({name:item,type:'file',filesize:stat.size,sha256:crypto.createHash('sha256').update(fs.readFileSync(absolute)).digest('hex')});else if(stat.isSymbolicLink())entries.push({name:item,type:'symlink',target:fs.readlinkSync(absolute)});else throw Error('Unsupported backup entry type');}}
 visit('');console.log(JSON.stringify(entries));`;
 return JSON.parse(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e',program],{encoding:'utf8'}));
}

/** waitMode 等待当前隔离 URL 的真实模式终态；连接重建期间允许短暂拒绝，原始探测结果另存不并入 HTTP 请求数。 */
async function waitMode(active){const deadline=Date.now()+60000;while(true){try{const response=await fetch(base+root+'/status',{signal:AbortSignal.timeout(1500)});const body=await response.json();probes.push({at:new Date().toISOString(),status:response.status,active:body.active});if(response.ok&&body.active===active)return;}catch{probes.push({at:new Date().toISOString(),connectionUnavailable:true});}assert(Date.now()<deadline,'Maintenance transition timed out');await new Promise(resolve=>setTimeout(resolve,150));}}

/** mode 从本栈只读 metadata 取得 active/action，密钥只在进程内用于独立 JWT 协议夹具，禁止保存或打印。 */
function mode(){return JSON.parse(sql("SELECT coalesce((SELECT value FROM system_metadata WHERE key='maintenance-mode'),'{\"isMaintenanceMode\":false}'::jsonb);"));}

/** jwt 用本栈实际 secret 为 payload/alg 构造独立兼容性令牌；不调用 Go 内部签名函数，不保存 token。 */
function jwt(secret,payload,alg='HS256',extra={}){const header=Buffer.from(JSON.stringify({alg,...extra})).toString('base64url');const data=Buffer.from(JSON.stringify(payload)).toString('base64url');return header+'.'+data+'.'+createHmac({HS256:'sha256',HS384:'sha384',HS512:'sha512'}[alg],secret).update(header+'.'+data).digest('base64url');}

/** openSocket 连接 role 的真实维护 websocket，headers 仅用于 Cookie；只记录脱敏事件与断开原因。 */
async function openSocket(role,headers={}){const socket=io(base,{path:'/api/socket.io',transports:['websocket'],forceNew:true,reconnection:false,autoConnect:false,extraHeaders:headers});sockets.push(socket);socket.onAny((event,...args)=>frames.push({role,event,args:redact(args)}));socket.on('disconnect',reason=>frames.push({role,event:'disconnect',reason}));const connected=new Promise((resolve,reject)=>{const timer=setTimeout(()=>reject(new Error('Socket connection timed out')),10000);socket.once('connect',()=>{clearTimeout(timer);resolve()});socket.once('connect_error',()=>{clearTimeout(timer);reject(new Error('Socket connection failed'))});});socket.connect();await connected;return socket;}

/** socketEvent 等待 socket 的 event，超时拒绝并移除监听；只返回本次第一个事件载荷。 */
function socketEvent(socket,event){return new Promise((resolve,reject)=>{const handler=value=>{clearTimeout(timer);resolve(value)};const timer=setTimeout(()=>{socket.off(event,handler);reject(new Error('Missing maintenance socket event '+event));},10000);socket.once(event,handler);});}

/** setAction 先监听所有 sockets 的原状态事件，再通过真实 HTTP/Cookie 执行 action；断言事件与协议一致。 */
async function setAction(label,action){const events=sockets.filter(s=>s.connected).map(s=>socketEvent(s,'MaintenanceStatusV1'));const response=await request(label,'POST',root,201,{action},undefined,{Cookie:cookie});const values=await Promise.all(events);for(const value of values)assert.deepEqual(value,{active:true,action});return response;}

try{
 assert.equal(mode().isMaintenanceMode,false,'Fixture must start in normal mode');
 backupsBefore=backupSnapshot();writeFileSync(resolve(output,'preexisting-backups.json'),JSON.stringify(backupsBefore,null,2));
 const admin=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body;adminToken=admin.accessToken;originalName=admin.name;
 assert.deepEqual((await request('normal-status','GET',root+'/status',200)).body,{active:false,action:'end'});
 await request('normal-login-rejected','POST',root+'/login',400,{});await request('normal-restore-configured','POST','/api/admin/database-backups/start-restore',400);
 await request('normal-end-idempotent','POST',root,201,{action:'end'},adminToken);assert.equal(mode().isMaintenanceMode,false);
 await request('normal-detect-install','GET',root+'/detect-install',200,undefined,adminToken);
 await request('normal-detect-anonymous','GET',root+'/detect-install',401);await request('normal-enter-anonymous','POST',root,401,{action:'start'});
 const credentials={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:'1970 maintenance user',shouldChangePassword:false};const user=(await request('user-create','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const userToken=(await request('user-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 await request('normal-enter-nonadmin','POST',root,403,{action:'start'},userToken);await request('normal-detect-nonadmin','GET',root+'/detect-install',403,undefined,userToken);
 for(const action of ['bad',null])await request('normal-action-invalid-'+records.length,'POST',root,400,{action},adminToken);
 await request('normal-restore-needs-filename','POST',root,400,{action:'restore_database'},adminToken);
 const key=(await request('admin-key-create','POST','/api/api-keys',201,{name:runID,permissions:['maintenance']},adminToken)).body;keys.push(key);
 execFileSync('docker',['stop','-t','15',identity.project+'-worker-1'],{stdio:'pipe'});stopped=true;
 const response=await request('normal-enter','POST',root,201,{action:'start'},undefined,{'x-api-key':key.secret,'X-Forwarded-Proto':'https'});const header=response.headers.get('set-cookie');const value=header?.match(/immich_maintenance_token=([^;]+)/)?.[1];assert(value);cookie='immich_maintenance_token='+value;entered=true;assert(header.includes('HttpOnly'));assert(header.includes('Secure'));assert(header.includes('SameSite=Lax'));assert(/Max-Age=86400/i.test(header));
 const payload=JSON.parse(Buffer.from(value.split('.')[1],'base64url'));assert.equal(payload.username,originalName);assert.equal(payload.exp-payload.iat,14400);
 await waitMode(true);assert.equal(mode().isMaintenanceMode,true);assert.equal(mode().action.action,'start');
 assert.deepEqual((await request('active-config','GET','/api/server/config',200)).body,{maintenanceMode:true});
 await request('active-normal-user-route-absent','GET','/api/users/me',404,undefined,adminToken);
 const detect=(await request('active-detect-public','GET',root+'/detect-install',200)).body;assert.deepEqual(detect.storage.map(x=>x.folder),['encoded-video','library','upload','profile','thumbs','backups']);for(const entry of detect.storage){assert.equal(entry.readable,true);assert.equal(entry.writable,true);assert(Number.isInteger(entry.files));}
 await request('active-backup-anonymous','GET','/api/admin/database-backups',401);
 await request('active-backup-bearer-rejected','GET','/api/admin/database-backups',401,undefined,adminToken);
 await request('active-backup-key-rejected','GET','/api/admin/database-backups',401,undefined,undefined,{'x-api-key':key.secret});
 await request('active-backup-cookie','GET','/api/admin/database-backups',200,undefined,undefined,{Cookie:cookie});
 await request('login-missing','POST',root+'/login',401,{});await request('login-invalid','POST',root+'/login',401,{token:'invalid'});
 assert.equal((await request('login-cookie','POST',root+'/login',201,{},undefined,{Cookie:cookie})).body.username,originalName);
 assert.equal((await request('login-body','POST',root+'/login',201,{token:value})).body.username,originalName);
 await request('login-empty-body-token-over-cookie','POST',root+'/login',401,{token:''},undefined,{Cookie:cookie});await request('login-bad-body-token-over-cookie','POST',root+'/login',401,{token:'invalid'},undefined,{Cookie:cookie});
 const secret=mode().secret;assert.equal(typeof secret,'string');assert.equal(secret.length,128);const now=Math.floor(Date.now()/1000);
 writeFileSync(resolve(output,'jwt-fixture-clock.json'),JSON.stringify({now}));
 for(const [label,claims,expected]of [['expired',{username:'1970',exp:now-60},401],['not-before',{username:'1970',nbf:now+3600},401],['bad-exp',{username:'1970',exp:'bad'},401],['null-exp',{username:'1970',exp:null},401],['no-exp',{username:'1970',custom:'retained'},201],['future-issued-at',{username:'1970',iat:now+3600},201]]){const token=jwt(secret,claims);const result=await request('jwt-'+label,'POST',root+'/login',expected,{token});if(expected===201)assert.deepEqual(result.body,claims);}
 for(const alg of ['HS256','HS384','HS512']){const claims={username:'1970-'+alg,exp:now+3600,custom:{value:1970}};assert.deepEqual((await request('jwt-'+alg,'POST',root+'/login',201,{token:jwt(secret,claims,alg)})).body,claims);}
 await request('jwt-crit-rejected','POST',root+'/login',401,{token:jwt(secret,{username:'1970'},'HS256',{crit:['unknown']})});
 await request('jwt-signature-rejected','POST',root+'/login',401,{token:jwt('wrong-'+secret,{username:'1970'})});
 const fixtures=JSON.parse(readFileSync(resolve(repository,'server/go-api/internal/application/testdata/maintenance-jwt.json'),'utf8'));
 for(const fixture of fixtures.cases){const header=JSON.parse(Buffer.from(fixture.token.split('.')[0],'base64url'));const result=await request('jose-reference-'+fixture.label,'POST',root+'/login',fixture.valid?201:401,{token:jwt(fixture.label==='wrong-signature'?'wrong':secret,fixture.payload,header.alg,header)});if(fixture.valid)assert.deepEqual(result.body,fixture.payload);}
 const publicSocket=await openSocket('public'),privateSocket=await openSocket('private',{Cookie:cookie});assert(publicSocket.connected&&privateSocket.connected);
 await setAction('action-select','select_database_restore');assert.equal((await request('status-selected','GET',root+'/status',200)).body.action,'select_database_restore');assert.equal(mode().action.action,'start','Original setAction does not persist select/start actions');
 for(const socket of sockets)socket.disconnect();
 // 重启的仍是已核验且同镜像的专属 API；不启动其他服务或替换数据库/卷。
 execFileSync('docker',['restart','-t','15',identity.project+'-api-1'],{stdio:'pipe'});const restarted=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1'],{encoding:'utf8'}))[0];assert.equal(restarted.Image,identity.api);assert.equal(restarted.NetworkSettings.Networks[identity.project+'_default'].IPAddress,network.IPAddress);
 await waitMode(true);assert.equal(mode().secret,secret);assert.equal((await request('status-after-container-restart','GET',root+'/status',200)).body.action,'start');assert.equal((await request('login-after-container-restart','POST',root+'/login',201,{},undefined,{Cookie:cookie})).body.username,originalName);
 protocolEvidence.push({normalAndMaintenanceIndependentRoutes:true,persistedOriginalState:true,ordinaryBearerAndKeyRejectedInMaintenance:true,exactAdminMaintenanceScope:true,originalCookieAttributesAndFourHourJWT:true,HS256HS384HS512AndExpiry:true,originalPayloadRetained:true,realPublicPrivateSocketStatus:true,actualContainerRestartInMaintenance:true,JWTAndPersistedActionSurviveRestart:true,selectActionInMemoryOnly:true,setupConfiguredRejected:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{
 for(const socket of sockets)socket.disconnect();
 if(entered){await waitMode(true);await request('cleanup-maintenance-exit','POST',root,201,{action:'end'},undefined,{Cookie:cookie});await waitMode(false);assert.equal(mode().isMaintenanceMode,false);}
 if(stopped){execFileSync('docker',['start',identity.project+'-worker-1'],{stdio:'pipe'});stopped=false;}
 if(adminToken){assert.equal((await request('normal-service-restored','GET','/api/users/me',200,undefined,adminToken)).body.name,originalName);for(const key of keys)await request('cleanup-key','DELETE','/api/api-keys/'+key.id,204,undefined,adminToken);for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor('User cleanup timed out',()=>sql('SELECT count(*) FROM "user" WHERE id='+uuid(user.id)+';')==='0');}}
 if(keys.length)assert.equal(sql('SELECT count(*) FROM api_key WHERE id IN ('+keys.map(k=>uuid(k.id)).join(',')+');'),'0');
 if(backupsBefore)assert.deepEqual(backupSnapshot(),backupsBefore);
 cleanup={normalModeRestored:true,workerRunning:JSON.parse(execFileSync('docker',['inspect',identity.project+'-worker-1'],{encoding:'utf8'}))[0].State.Running,remainingUsers:0,remainingKeys:0};
 }catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};if(stopped)execFileSync('docker',['start',identity.project+'-worker-1'],{stdio:'pipe'});}
 writeFileSync(resolve(output,'socket-frames.json'),JSON.stringify(frames,null,2));writeFileSync(resolve(output,'transition-probes.json'),JSON.stringify(probes,null,2));
 const summary={kind:'maintenance_lifecycle_http_and_socket_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(x=>x.result==='passed').length,failed:records.filter(x=>x.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Original normal/start/select/end lifecycle, JWT, HTTP separation, real Socket.IO and actual owned container restart. Database restore/FUTO rollback execution, empty-instance setup, fault/concurrency and full error corpus remain open.',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}

