/** 验证两API共享状态的模块锁、排队、事件和显式重启接管，数据仅为合成夹具；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync,spawn} from 'node:child_process';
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
const runID=`futopeer1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 records.push({endpoint:currentEndpoint,label,method,path:path.replace(/([?&](?:key|sessionKey|apiKey)=)[^&]*/g,'$1<redacted>'),status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',bytes:bytes.length,response:redact(value)});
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
import{hkdfSync}from'node:crypto';import{createRequire}from'node:module';const require=createRequire(resolve(repository,'e2e/package.json')),{io}=require('socket.io-client');
const root='/data/'+runID,originalText=readFileSync(state+'/compose.json','utf8'),compose=JSON.parse(originalText),peerName=identity.project+'-api-peer-1',peerCompose=output+'/peer-compose.json',sockets=[],frames=[],aliases={},jobs=new Set(),observations=[];
let currentEndpoint='api',peerCreated=false,apiStopped=false,owned=false,backendID,repositoryID,remoteID,cacheID;
const peerBefore=Object.fromEntries(['worker','database','redis'].map(role=>[role,JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0]]));
/** files 只处理本轮固定合成目录和独立工具，不把输入凭据写入argv或证据。 */
function files(script,input){return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',script,root],{input:input===undefined?undefined:JSON.stringify(input),encoding:'utf8'}));}
/** until 只观察真实终态；等待期间不重放业务请求。 */
async function until(read,check,label,timeout=90000){const end=Date.now()+timeout;while(Date.now()<end){const value=await read();if(check(value))return value;await new Promise(r=>setTimeout(r,80));}throw Error(label+' timed out');}
/** endpoint 在每次容器启动后读取所属内部IP，不使用已过期地址。 */
function endpoint(role){const c=JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0];assert.equal(c.Image,identity.api);assert.equal(c.Config.Labels['com.docker.compose.project'],identity.project);assert(c.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));return 'http://'+c.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';}
/** at 串行向指定API发起公开请求，记录endpoint角色；调用者不得并发改写base。 */
async function at(role,...args){const before=base,previous=currentEndpoint;base=endpoint(role);currentEndpoint=role;try{return await request(...args);}finally{base=before;currentEndpoint=previous;}}
/** ready 等待指定API实际就绪，不靠容器启动成功推断HTTP可用。 */
async function ready(role){await until(async()=>{try{return(await fetch(endpoint(role)+'/api/server/ping',{signal:AbortSignal.timeout(1000)})).status;}catch{return 0;}},v=>v===200,'API readiness '+role,60000);}
/** lockOwner 只查询原FUTO模块锁的会话地址，精确排除其他advisory锁，不终止数据库会话。 */
function lockOwner(){const values=JSON.parse(sql("BEGIN READ ONLY;SELECT coalesce(json_agg(host(a.client_addr)),'[]')FROM pg_locks l JOIN pg_stat_activity a USING(pid)WHERE l.locktype='advisory'AND l.objsubid=1 AND l.classid=((hashtext('futo_backups_module_config')::bigint>>32)&4294967295)::oid AND l.objid=(hashtext('futo_backups_module_config')::bigint&4294967295)::oid;COMMIT;"));assert.equal(values.length,1);return values[0];}
/** assertOwner 核验唯一锁归属指定API，不把已启动或HTTP ready当作持锁。 */
function assertOwner(role){assert.equal(lockOwner(),new URL(endpoint(role)).hostname);}
/** capture 连接实际管理员FUTO通道，保留零参数事件名；重启后的连接显式建立并单独标记。 */
async function capture(role,generation){const socket=io(endpoint(role),{path:'/api/futo-backups/socket.io',transports:['websocket'],extraHeaders:{Authorization:'Bearer '+adminToken},reconnection:false,timeout:5000});sockets.push(socket);socket.onAny((name,...args)=>{if(name.startsWith('{"type":"Job'))frames.push({role,generation,name,args});});await until(()=>socket.connected,v=>v,'socket '+role);return socket;}
/** idle 通过公开列表等待本仓库全部已执行任务终态，并登记实际任务ID供精确清理。 */
async function idle(role,label){return until(async()=>{const rows=(await at(role,'poll-'+label,'GET','/api/futo-backups/jobs?repositoryId='+repositoryID,200,undefined,adminToken)).body.jobs;for(const row of rows)jobs.add(row.id);return rows;},rows=>rows.length>0&&rows.every(v=>!['queued','running'].includes(v.status)),'owned jobs terminal');}
/** password 仅在内存按原远端ID派生本轮隔离仓库密钥。 */
function password(){const master=JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='encryption-key';")).key;return Buffer.from(hkdfSync('sha256',Buffer.from(master,'hex'),Buffer.alloc(32),Buffer.from('repository-'+remoteID),32)).toString('hex');}
/** tool 使用独立原worker读取加密快照/配置；返回公开JSON，非零失败不输出环境或stderr。 */
function tool(args){return files(`const fs=require('fs'),cp=require('child_process'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8')),out=cp.spawnSync('restic',['--no-cache',...v.args],{env:{PATH:process.env.PATH,HOME:process.env.HOME??'',RESTIC_PASSWORD:v.password,RESTIC_REPOSITORY:r+'/store/'+v.remote},encoding:'utf8',timeout:30000});if(out.status!==0)throw Error('Independent peer Restic failed');console.log(out.stdout);`,{args,password:password(),remote:remoteID});}
try{
 assert.equal(compose.name,identity.project);for(const table of['futo_backups_jobs','futo_backups_repositories','futo_backups_backends'])assert.equal(sql('SELECT count(*)FROM '+table+';'),'0');assertOwner('api');assert.equal(files("console.log(JSON.stringify(require('fs').existsSync(process.argv[1])));"),false);owned=true;files("const fs=require('fs'),r=process.argv[1];fs.mkdirSync(r);fs.mkdirSync(r+'/store');fs.mkdirSync(r+'/source');fs.writeFileSync(r+'/source/synthetic1970.txt','Synthetic peer backup 1970');fs.utimesSync(r+'/source/synthetic1970.txt',86400,86400);fs.utimesSync(r+'/source',86400,86400);console.log('true');");
 const identityDigest=sql("SELECT md5(coalesce(json_agg(t ORDER BY key)::text,''))FROM(SELECT key,value FROM futo_backups_config WHERE key IN('encryption-key','session-secret'))t;");
 adminToken=(await at('api','administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(state+'/admin.json','utf8')))).body.accessToken;
 backendID=(await at('api','create-backend','POST','/api/futo-backups/backend/local',201,{path:root+'/store'},adminToken)).body.backend.id;aliases[backendID]='<backend>';repositoryID=(await at('api','create-repository','POST','/api/futo-backups/repository?backend='+backendID,201,{name:runID,worm:false,paths:[root+'/source'],retentionPolicy:null},adminToken)).body.repository.id;aliases[repositoryID]='<repository>';remoteID=sql(`SELECT "remoteId" FROM futo_backups_repositories WHERE id=${uuid(repositoryID)};`);aliases[remoteID]='<remote>';cacheID=tool(['cat','config']).id;
 assert(!execFileSync('docker',['ps','-aq','--filter','name=^/'+peerName+'$'],{encoding:'utf8'}).trim(),'Peer service already exists');
 compose.services['api-peer']=structuredClone(compose.services.api);delete compose.services['api-peer'].container_name;compose.services['api-peer'].labels={...(compose.services['api-peer'].labels??{}),'unimich.fixture':runID};
 writeFileSync(peerCompose,JSON.stringify(compose,null,2),{mode:0o600});execFileSync('docker',['compose','-p',identity.project,'-f',peerCompose,'up','-d','--no-deps','api-peer'],{stdio:'pipe'});peerCreated=true;await ready('api-peer');assertOwner('api');await capture('api',1);await capture('api-peer',1);
 const followerJob=(await at('api-peer','follower-queue','POST','/api/futo-backups/repository/'+repositoryID,201,undefined,adminToken)).body.jobId;jobs.add(followerJob);aliases[followerJob]='<follower-queued>';
 await until(()=>frames.filter(v=>{try{return JSON.parse(v.name).type==='JobCreate'&&JSON.parse(v.name).job.id===followerJob;}catch{return false;}}).length,v=>v===2,'queued event reaches both APIs');
 // 这是有界观察，不声称永远不执行；原默认接线没有把JobCreate回调转给另一API的执行器。
 await new Promise(r=>setTimeout(r,1000));const waiting=(await at('api','follower-still-queued','GET','/api/futo-backups/jobs/'+followerJob,200,undefined,adminToken)).body;assert.equal(waiting.status,'queued');assert(!waiting.start);assert.equal(tool(['snapshots','--json','--no-lock']).length,0);
 const ownerJob=(await at('api','owner-queue-wakeup','POST','/api/futo-backups/repository/'+repositoryID,201,undefined,adminToken)).body.jobId;jobs.add(ownerJob);aliases[ownerJob]='<owner-wakeup>';
 const completed=await idle('api','owner-completes-both');assert.equal(completed.length,4);assert(completed.every(v=>v.status==='complete'));
 for(const[id,label]of[[followerJob,'follower-completed'],[ownerJob,'owner-completed']]){const job=(await at('api-peer',label,'GET','/api/futo-backups/jobs/'+id,200,undefined,adminToken)).body;assert.equal(job.status,'complete');assert.deepEqual(job.outcome.errors,[]);aliases[job.outcome.summary.snapshotId]='<snapshot:'+label+'>';}
 assert.equal(tool(['snapshots','--json','--no-lock']).length,2);const executionOrder=JSON.parse(sql(`SELECT json_agg(id ORDER BY start)FROM futo_backups_jobs WHERE "repositoryId"=${uuid(repositoryID)}AND name='repository-backup';`));assert.deepEqual(executionOrder,[followerJob,ownerJob]);assertOwner('api');
 const stranded=(await at('api-peer','follower-queue-before-restart','POST','/api/futo-backups/repository/'+repositoryID,201,undefined,adminToken)).body.jobId;jobs.add(stranded);aliases[stranded]='<stranded-queued>';
 assert.equal((await at('api','stranded-before-stop','GET','/api/futo-backups/jobs/'+stranded,200,undefined,adminToken)).body.status,'queued');
 execFileSync('docker',['stop','--time','15',identity.project+'-api-1'],{stdio:'pipe'});apiStopped=true;assert.equal(JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0].State.Status,'exited');
 // 只有显式重启peer才重新申请模块锁；不将重启接管描述成自动故障转移。
 execFileSync('docker',['restart','--time','15',peerName],{stdio:'pipe'});await ready('api-peer');assertOwner('api-peer');await capture('api-peer',2);
 const recovered=(await at('api-peer','reconciled-on-peer-start','GET','/api/futo-backups/jobs/'+stranded,200,undefined,adminToken)).body;assert.equal(recovered.status,'incomplete');assert(!recovered.start);assert(!Object.hasOwn(recovered,'outcome'));assert.equal(tool(['snapshots','--json','--no-lock']).length,2);
 execFileSync('docker',['start',identity.project+'-api-1'],{stdio:'pipe'});apiStopped=false;await ready('api');assertOwner('api-peer');await capture('api',2);
 const final=(await at('api','new-follower-queue','POST','/api/futo-backups/repository/'+repositoryID,201,undefined,adminToken)).body.jobId;jobs.add(final);aliases[final]='<new-follower>';
 assert.equal((await at('api-peer','new-follower-still-queued','GET','/api/futo-backups/jobs/'+final,200,undefined,adminToken)).body.status,'queued');
 await at('api-peer','cancel-queued-after-takeover','DELETE','/api/futo-backups/jobs/'+final,204,undefined,adminToken);const cancelled=(await at('api','cancelled-seen-on-new-follower','GET','/api/futo-backups/jobs/'+final,200,undefined,adminToken)).body;assert.equal(cancelled.status,'cancelled');assert(!cancelled.start);
 assert(sql("SELECT md5(coalesce(json_agg(t ORDER BY key)::text,''))FROM(SELECT key,value FROM futo_backups_config WHERE key IN('encryption-key','session-secret'))t;")===identityDigest,'Backup installation identity changed');
 observations.push({onlyOriginalOwnerExecuted:true,followerQueuedObservedForMs:1000,remoteJobCreateReceivedOnBothAPIs:true,explicitOwnerWakeExecutedFIFO:true,realCompletedBackups:2,realSnapshots:2,restartTakeover:true,automaticFailoverClaimed:false,strandedQueuedJobMarkedIncomplete:true,restartedOriginalAPIRemainsFollower:true,queuedCancelVisibleAcrossAPIs:true,installationIdentityUnchanged:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 for(const socket of sockets)socket.disconnect();try{
  if(unknownOutcome)throw Error('Unknown transport outcome requires reconciliation');if(peerCreated){const c=JSON.parse(execFileSync('docker',['inspect',peerName]))[0];assert.equal(c.Image,identity.api);assert.equal(c.Config.Labels['com.docker.compose.project'],identity.project);assert.equal(c.Config.Labels['unimich.fixture'],runID);execFileSync('docker',['stop','--time','15',peerName],{stdio:'pipe'});execFileSync('docker',['rm',peerName],{stdio:'pipe'});}
  execFileSync('docker',['restart','--time','15',identity.project+'-api-1'],{stdio:'pipe'});apiStopped=false;await ready('api');assertOwner('api');
  if(repositoryID){await until(()=>sql(`SELECT count(*)FROM futo_backups_jobs WHERE "repositoryId"=${uuid(repositoryID)}AND status IN('queued','running');`),v=>v==='0','owned jobs terminal');jobs.clear();for(const id of JSON.parse(sql(`SELECT coalesce(json_agg(id),'[]')FROM futo_backups_jobs WHERE "repositoryId"=${uuid(repositoryID)};`)))jobs.add(id);sql(`DELETE FROM futo_backups_jobs WHERE "repositoryId"=${uuid(repositoryID)};DELETE FROM futo_backups_repositories WHERE id=${uuid(repositoryID)};`);}if(backendID)sql(`DELETE FROM futo_backups_backends WHERE id=${uuid(backendID)};`);
  if(owned)files(`const fs=require('fs'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));if(!r.startsWith('/data/futopeer1970-'))throw Error('Invalid root');fs.rmSync(r,{recursive:true,force:true});if(v.cache){if(!/^[a-f0-9]{64}$/.test(v.cache))throw Error('Invalid cache');fs.rmSync('/data/restic-cache/'+v.cache,{recursive:true,force:true});}for(const id of v.jobs){if(!/^[a-f0-9-]{36}$/.test(id))throw Error('Invalid log ID');fs.rmSync('/data/backups/yucca/logs/jobs/'+id+'.jsonl',{force:true});}console.log('true');`,{cache:cacheID,jobs:[...jobs]});
  assert(readFileSync(state+'/compose.json','utf8')===originalText,'Original Compose bytes changed');for(const[role,before]of Object.entries(peerBefore)){const c=JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0];assert.equal(c.Id,before.Id);assert.equal(c.State.StartedAt,before.State.StartedAt);}cleanup={peerRemoved:true,originalOwnerRestored:true,originalComposeUnchanged:true,ownedRowsAndRootRemoved:true,ownedCacheRemoved:!!cacheID,jobLogsRemoved:jobs.size,workerDatabaseRedisUnchanged:true};
 }catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message,apiStopped};}
 writeFileSync(output+'/events.json',JSON.stringify(frames,null,2));writeFileSync(output+'/aliases.json',JSON.stringify({runID,ids:aliases,cacheID,jobs:[...jobs],peerName},null,2));writeFileSync(output+'/observations.json',JSON.stringify(observations,null,2));const stable=records.filter(v=>!v.label.startsWith('poll-')),summary={kind:'futo_two_api_lock_queue_restart',apiImage:identity.api,runID,requests:records.length,stableRequests:stable.length,pollRequests:records.length-stable.length,failed:records.filter(v=>v.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Two identical APIs on owned shared DB/Redis/data; lock owner, bounded follower queue observation, cross-API JobCreate, explicit wake FIFO, restart takeover and queued cancel; no auto failover or running cancel claim'};writeFileSync(output+'/summary.json',JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
