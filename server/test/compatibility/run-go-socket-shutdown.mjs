/** 用真实Socket.IO和半开Engine.IO验证所属API的SIGTERM、依赖连接释放及同会话重启；不创建媒体或改依赖配置。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import {createHash,randomBytes} from 'node:crypto';
import {execFileSync} from 'node:child_process';
import {createRequire} from 'node:module';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
const state=process.argv[2];assert(state?.startsWith('/'),'Absolute isolated state required');
const repo=resolve(dirname(fileURLToPath(import.meta.url)),'../../..');
assert(state!==repo&&!state.startsWith(repo+'/'));
const identity=JSON.parse(fs.readFileSync(state+'/identity.json'));
assert.equal(identity.project,'immich-contract-'+createHash('sha256').update(state).digest('hex').slice(0,10));
const runID='socketshutdown1970-'+Date.now()+'-'+randomBytes(3).toString('hex'),out=state+'/runs/'+runID;
fs.mkdirSync(out,{recursive:true,mode:0o700});
const {io}=createRequire(repo+'/e2e/package.json')('socket.io-client');
const records=[],observations=[],sockets=[],rawSockets=[];
let base,token,sessionHash,failure,cleanup;
const compose=fs.readFileSync(state+'/compose.json','utf8');
/** inspect 只访问所属角色，验证镜像、卷及标签；不接收任意容器身份。 */
function inspect(role){const c=JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0];assert.equal(c.Image,identity[role==='database'?'postgres':role]);assert.equal(c.Config.Labels['com.docker.compose.project'],identity.project);assert(c.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));return c;}
const initial=inspect('api'),peers=Object.fromEntries(['worker','database','redis'].map(role=>[role,inspect(role)]));
// 保存可独立回读的非敏感归属证据，不序列化容器环境或私有Compose。
fs.writeFileSync(out+'/preconditions.json',JSON.stringify({composeSHA256:createHash('sha256').update(compose).digest('hex'),peers:Object.fromEntries(Object.entries(peers).map(([role,c])=>[role,{id:c.Id,startedAt:c.State.StartedAt,image:c.Image}]))},null,2));
assert.equal(initial.HostConfig.RestartPolicy.Name,'no');assert.equal(Object.keys(initial.HostConfig.PortBindings??{}).length,0);
assert(JSON.parse(execFileSync('docker',['network','inspect',identity.project+'_default']))[0].Internal);
/** sql 只读专属数据库；唯一动态输入为验证过的IPv4地址或SHA-256摘要。 */
function sql(text){return execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:'BEGIN READ ONLY;'+text+';COMMIT;',encoding:'utf8'}).trim();}
/** until 有界等待真实状态，不重试业务写入，也不因观察超时重启进程。 */
async function until(read,test,title,ms=22000){const end=Date.now()+ms;while(true){const value=await read();if(test(value))return value;assert(Date.now()<end,'Timed out: '+title);await new Promise(r=>setTimeout(r,100));}}
/** ready 刷新当前API实际地址并等待公开ping；依赖容器不重启。 */
async function ready(){await until(async()=>{const c=inspect('api'),ip=c.NetworkSettings.Networks[identity.project+'_default'].IPAddress;if(!ip)return false;base='http://'+ip+':2283';try{return(await fetch(base+'/api/server/ping',{signal:AbortSignal.timeout(700)})).ok;}catch{return false;}},Boolean,'API readiness',60000);}
/** request 只保存选定非敏感响应，不保存登录凭据或会话令牌。 */
async function request(label,method,path,body){const response=await fetch(base+path,{method,headers:{...(token?{Authorization:'Bearer '+token}:{}),...(body?{'Content-Type':'application/json'}:{})},body:body?JSON.stringify(body):undefined,signal:AbortSignal.timeout(10000)});const value=await response.json();records.push({label,method,path,status:response.status,body:label==='login'?{accessToken:'<redacted>',userId:value.userId}:value});fs.writeFileSync(out+'/http.json',JSON.stringify(records,null,2));assert.equal(response.status,label==='login'?201:200);return value;}
/** connections 独立查询数据库会话和Redis客户端，返回计数，禁止输出可能含身份的完整客户端清单。 */
function connections(ip){assert.match(ip,/^\d+\.\d+\.\d+\.\d+$/);const postgres=Number(sql("SELECT count(*)FROM pg_stat_activity WHERE host(client_addr)='"+ip+"'AND datname=current_database()"));
 const program=String.raw`const fs=require('fs'),Redis=require('/usr/src/app/server/node_modules/ioredis');(async()=>{const ip=fs.readFileSync(0,'utf8'),client=new Redis({host:process.env.REDIS_HOSTNAME||'redis',port:Number(process.env.REDIS_PORT||6379),username:process.env.REDIS_USERNAME||undefined,password:process.env.REDIS_PASSWORD||undefined,db:Number(process.env.REDIS_DBINDEX||0),maxRetriesPerRequest:0});client.on('error',()=>{});try{const text=await client.client('LIST');console.log(text.split('\n').filter(line=>line.split(' ').some(v=>v.startsWith('addr='+ip+':'))).length);}finally{client.disconnect();}})().catch(()=>{console.error('Redis observation failed');process.exitCode=1;});`;
 const redis=Number(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',program],{input:ip,encoding:'utf8',timeout:10000}));return{postgres,redis};}
/** connect 用真实Socket.IO认证并强制独立WebSocket连接；关闭前不会由客户端主动断开。 */
async function connect(label,path,cycle){const socket=io(base,{path,transports:['websocket'],forceNew:true,reconnection:false,autoConnect:false,extraHeaders:{Authorization:'Bearer '+token},timeout:5000});sockets.push(socket);const event={cycle,label,kind:'socket.io',connected:false,disconnected:false};observations.push(event);socket.on('connect',()=>{event.connected=true;});socket.on('disconnect',reason=>{event.disconnected=true;event.reason=reason;});socket.connect();await until(()=>socket.connected,Boolean,'Socket.IO '+label);return{socket,event};}
/** halfOpen 只完成Engine.IO传输握手，不发送Socket.IO namespace连接，证明未认证半开连接也会被进程回收。 */
async function halfOpen(label,path,cycle){const socket=new WebSocket(base.replace('http:','ws:')+path+'/?EIO=4&transport=websocket');rawSockets.push(socket);const event={cycle,label,kind:'engine.io',handshake:false,closed:false};observations.push(event);socket.addEventListener('message',message=>{const text=String(message.data);if(text.startsWith('0')){const open=JSON.parse(text.slice(1));assert.equal(typeof open.sid,'string');event.handshake=true;}});socket.addEventListener('close',message=>{event.closed=true;event.closeCode=message.code;});socket.addEventListener('error',()=>{});await until(()=>event.handshake,Boolean,'Engine.IO '+label);return{socket,event};}
/** peersUnchanged 验证原worker、数据库和Redis的容器及启动时间完全未变。 */
function peersUnchanged(){for(const[role,previous]of Object.entries(peers)){const c=inspect(role);assert.equal(c.Id,previous.Id);assert.equal(c.State.StartedAt,previous.State.StartedAt);}}
try{
 await ready();assert.equal(sql('SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM futo_backups_jobs)'),'0|0');
 const login=await request('login','POST','/api/auth/login',JSON.parse(fs.readFileSync(state+'/admin.json')));token=login.accessToken;assert.equal(typeof token,'string');sessionHash=createHash('sha256').update(token).digest('hex');
 assert.equal(sql("SELECT count(*)FROM session WHERE token=decode('"+sessionHash+"','hex')"),'1');
 fs.writeFileSync(out+'/owned-session.json',JSON.stringify({id:sql("SELECT id FROM session WHERE token=decode('"+sessionHash+"','hex')")},null,2));
 for(let cycle=1;cycle<=2;cycle++){
  const opened=[],half=[];for(const[label,path]of[['photo','/api/socket.io'],['backup','/api/futo-backups/socket.io']]){for(let i=0;i<3;i++)opened.push(await connect(label+'-'+i,path,cycle));half.push(await halfOpen(label+'-half',path,cycle));}
  const c=inspect('api'),ip=c.NetworkSettings.Networks[identity.project+'_default'].IPAddress,before=connections(ip);assert(before.postgres>0&&before.redis>0);
  const started=Date.now();execFileSync('docker',['kill','--signal','TERM',c.Id],{stdio:'pipe'});
  const stopped=await until(()=>inspect('api'),v=>!v.State.Running,'SIGTERM process exit');
  await until(()=>opened.every(v=>v.event.disconnected)&&half.every(v=>v.event.closed),Boolean,'all live transports closed');
  const released=await until(()=>connections(ip),v=>v.postgres===0&&v.redis===0,'API dependency connections released');
  assert.equal(stopped.State.OOMKilled,false);assert.equal(stopped.State.Pid,0);
  observations.push({cycle,kind:'process',exitCode:stopped.State.ExitCode,elapsedMs:Date.now()-started,before,released,apiPID:0,oomKilled:false,activeSockets:6,halfOpenTransports:2});
  // 两端退出码分别核验，保留冻结Node收到SIGTERM时143与Go正常关闭0的已知差异。
  assert.equal(stopped.State.ExitCode,c.Config.Entrypoint?.[0]==='/immich-api'?0:143);
  peersUnchanged();execFileSync('docker',['start',c.Id],{stdio:'pipe'});await ready();await request('same-session-after-restart-'+cycle,'GET','/api/users/me');
 }
 const restored=await connect('restored-photo','/api/socket.io',3),backup=await connect('restored-backup','/api/futo-backups/socket.io',3);assert(restored.socket.connected&&backup.socket.connected);
}catch(error){failure={message:String(error.message).replaceAll(token??'__no_token__','<redacted>')};}
finally{
 try{for(const socket of sockets)socket.disconnect();for(const socket of rawSockets)socket.close();if(!inspect('api').State.Running)execFileSync('docker',['start',identity.project+'-api-1'],{stdio:'pipe'});await ready();if(token)await request('logout','POST','/api/auth/logout');if(sessionHash)assert.equal(sql("SELECT count(*)FROM session WHERE token=decode('"+sessionHash+"','hex')"),'0');peersUnchanged();assert(fs.readFileSync(state+'/compose.json','utf8')===compose);assert.equal(sql('SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM futo_backups_jobs)'),'0|0');cleanup={apiReady:true,originalComposeUnchanged:true,workerDatabaseRedisUnchanged:true,ownSessionRemoved:true,noMediaOrJobsCreated:true};}
 catch(error){failure??={message:String(error.message)};cleanup={retainedForReconciliation:true};}
 fs.writeFileSync(out+'/observations.json',JSON.stringify(observations,null,2));const summary={kind:'socket_sigterm_connection_release',runID,apiImage:identity.api,assertionsPassed:!failure,failure,requests:records.length,cleanup,evidence:out,scope:'Two SIGTERM cycles with six authenticated Socket.IO and two half-open Engine.IO transports; actual API PostgreSQL/Redis connections released and persisted session usable after restart. No in-flight media, full FD/memory leak/load or all-dependency-fault claim.'};fs.writeFileSync(out+'/summary.json',JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
