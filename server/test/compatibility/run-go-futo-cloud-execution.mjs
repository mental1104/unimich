/** 验证独立云协议替身、原生代理、真实备份与独立恢复；只接受归属明确的隔离栈。 */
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
const runID=`futocloud1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
import {createServer} from 'node:http';
import {hkdfSync} from 'node:crypto';
const root='/data/'+runID,backendID=randomUUID(),remoteID=randomUUID(),jobs=[],objects=new Map(),providerCalls=[],storageCalls=[],proofs=[];
/** proxyProcesses 只读取所属API的进程名/PID，不读取argv或环境；用于证明请求确实启动原生代理。 */
function proxyProcesses(){return execFileSync('docker',['top',identity.project+'-api-1','-eo','pid,comm'],{encoding:'utf8'}).trim().split('\n').slice(1).map(line=>line.trim().split(/\s+/)).filter(([,name])=>name==='restic-proxy').map(([pid])=>pid);}
const previousProxyProcesses=new Set(proxyProcesses());
const accessToken=randomBytes(20).toString('hex'),storageToken='e30.eyJleHAiOjQxMDI0NDQ4MDB9.c3ludGhldGlj';
const gateway=JSON.parse(execFileSync('docker',['network','inspect',network.NetworkID]))[0].IPAM.Config[0].Gateway;
let repositoryID,cacheID,owned=false,fixtureFailure,providerRoot,storageRoot;
/** files 只在已归属原worker操作本轮路径；脚本由本测试固定，密码仅经stdin/环境传递。 */
function files(script,input){return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',script,root],{input:input===undefined?undefined:JSON.stringify(input),encoding:'utf8'}));}
/** until 等待真实公开任务达到终态；失败/超时不会当作备份完成。 */
async function until(read,check,label,timeout=90000){const end=Date.now()+timeout;while(Date.now()<end){const value=await read();if(check(value))return value;await new Promise(r=>setTimeout(r,100));}throw Error(label+' timed out');}
/** storage 实现隔离内存Restic REST v2对象协议；对象为真实加密字节，证据只保存路径/大小/摘要与鉴权布尔。 */
async function storage(req,res){
 const url=new URL(req.url,'http://synthetic.invalid'),key=url.pathname.replace(/^\/store\//,'');
 const authenticated=req.headers.authorization==='Basic '+Buffer.from('restic:'+storageToken).toString('base64');
 storageCalls.push({method:req.method,path:url.pathname,authenticated,range:req.headers.range??null});
 if(!authenticated){res.writeHead(401);res.end();return;}
 res.setHeader('content-type','application/vnd.x.restic.rest.v2');
 if(req.method==='POST'&&url.searchParams.has('create')){res.end();return;}
 if(req.method==='GET'&&url.pathname.endsWith('/')){const prefix=key==='store/'?'':key;const list=[...objects].filter(([k])=>k.startsWith(prefix)&&!k.slice(prefix.length).includes('/')).map(([k,b])=>({name:k.slice(prefix.length),size:b.length}));res.end(JSON.stringify(list));return;}
 if(req.method==='POST'){const chunks=[];for await(const b of req)chunks.push(b);objects.set(key,Buffer.concat(chunks));res.end();return;}
 if(req.method==='DELETE'){objects.delete(key);res.end();return;}
 const bytes=objects.get(key);if(!bytes){res.writeHead(404);res.end();return;}
 // 恢复读取pack需要真实206字节范围；整包200不能冒充正确的局部密文。
 if(req.headers.range){const match=/^bytes=(\d+)-(\d*)$/.exec(req.headers.range);assert(match,'Unsupported synthetic range');const start=Number(match[1]),end=match[2]?Number(match[2]):bytes.length-1;if(start> end||end>=bytes.length){res.writeHead(416);res.end();return;}const part=bytes.subarray(start,end+1);res.setHeader('content-length',part.length);res.setHeader('content-range',`bytes ${start}-${end}/${bytes.length}`);res.writeHead(206);res.end(part);return;}
 res.setHeader('content-length',bytes.length);if(req.method==='HEAD'){res.end();return;}res.end(bytes);
}
/** provider 核验实际Cookie和原仓库/Restic签发协议，不模拟备份任务；加密与快照由真实Restic完成。 */
async function provider(req,res){
 const chunks=[];for await(const b of req)chunks.push(b);const raw=Buffer.concat(chunks),body=raw.length?JSON.parse(raw):undefined;
 const authenticated=req.headers.cookie==='yucca-access-token='+accessToken;
 providerCalls.push({method:req.method,path:req.url,authenticated,body});res.setHeader('content-type','application/json');
 if(!authenticated){res.writeHead(401);res.end('{}');return;}
 if(req.url.endsWith('/restic')){res.writeHead(201);res.end(JSON.stringify({url:'rest:'+storageRoot.replace('http://','http://restic:'+storageToken+'@')+'/store'}));return;}
 if(req.url.includes('/metrics/')){res.writeHead(201);res.end('{}');return;}
 if(req.url.endsWith('/auth')){res.end('{"features":{}}');return;}
 const remote={id:remoteID,name:runID,worm:false,siteCode:'site1970',storageClusterCode:'cluster1970',connectionId:'connection1970',connectionType:'synthetic1970',metrics:{sizeBytes:0}};
 if(req.method==='POST')res.writeHead(201);
 res.end(JSON.stringify(req.url.endsWith('/repository')&&req.method==='GET'?{repositories:[remote]}:{repository:remote}));
}
/** guarded 将替身异常保存为明确失败，避免HTTP服务器未处理Promise导致测试进程崩溃漏清理。 */
function guarded(handler){return(req,res)=>{handler(req,res).catch(error=>{fixtureFailure=error.message;res.writeHead(500);res.end();});};}
const storageServer=createServer(guarded(storage)),providerServer=createServer(guarded(provider));
/** listen 仅绑定本栈内部网络gateway，返回临时HTTP地址，不发布端口或接触公网。 */
async function listen(server){await new Promise((yes,no)=>{server.once('error',no);server.listen(0,gateway,yes)});return 'http://'+gateway+':'+server.address().port;}
/** password 依照原HKDF在内存派生远端仓库密钥；不保存安装秘密或派生结果。 */
function password(){const secret=JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='encryption-key';")).key;return Buffer.from(hkdfSync('sha256',Buffer.from(secret,'hex'),Buffer.alloc(32),Buffer.from('repository-'+remoteID),32)).toString('hex');}
/** tool 在独立worker实际打开远端REST仓库，返回公开JSON；工具失败不输出环境、凭据或完整命令。 */
async function tool(args){
 const script=`const fs=require('fs'),cp=require('child_process'),v=JSON.parse(fs.readFileSync(0,'utf8'));const out=cp.spawnSync('restic',['--no-cache',...v.args],{env:{...process.env,RESTIC_PASSWORD:v.password,RESTIC_REPOSITORY:v.endpoint},encoding:'utf8',timeout:30000});if(out.status!==0)process.exit(1);process.stdout.write(out.stdout);`;
 // docker客户端必须异步；同步等待会阻塞本进程REST替身，制造虚假的网络超时。
 const output=await new Promise((yes,no)=>{const child=spawn('docker',['exec','-i',identity.project+'-worker-1','node','-e',script],{stdio:['pipe','pipe','pipe']});const chunks=[];child.stdout.on('data',b=>chunks.push(b));child.stderr.resume();child.once('error',()=>no(Error('Independent Restic process failed')));child.once('close',code=>code===0?yes(Buffer.concat(chunks).toString()):no(Error('Independent Restic failed')));child.stdin.end(JSON.stringify({args,password:password(),endpoint:'rest:'+storageRoot.replace('http://','http://restic:'+storageToken+'@')+'/store/'}));});
 try{return JSON.parse(output);}catch{return JSON.parse(output.trim().split('\n').at(-1));}
}
try{
 for(const table of ['futo_backups_jobs','futo_backups_repositories','futo_backups_backends'])assert.equal(sql('SELECT count(*)FROM '+table+';'),'0');
 assert.equal(files("console.log(JSON.stringify(require('fs').existsSync(process.argv[1])));"),false);
 storageRoot=await listen(storageServer);providerRoot=await listen(providerServer);
 owned=true;const expected=files(`const fs=require('fs'),c=require('crypto'),r=process.argv[1];fs.mkdirSync(r);fs.mkdirSync(r+'/source');const value=Buffer.alloc(256*1024,71);fs.writeFileSync(r+'/source/synthetic1970.bin',value);fs.utimesSync(r+'/source/synthetic1970.bin',86400,86400);fs.utimesSync(r+'/source',86400,86400);console.log(JSON.stringify({sha256:c.createHash('sha256').update(value).digest('hex'),bytes:value.length}));`);
 const config=Buffer.from(JSON.stringify({type:'yucca',url:providerRoot,accessToken})).toString('hex');
 sql(`INSERT INTO futo_backups_backends(id,configuration)VALUES(${uuid(backendID)},convert_from(decode('${config}','hex'),'UTF8')::jsonb);`);
 adminToken=(await request('administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 const repository=(await request('create-cloud-repository','POST','/api/futo-backups/repository?backend='+backendID,201,{name:runID,worm:false,paths:[root+'/source'],retentionPolicy:null},adminToken)).body.repository;
 repositoryID=repository.id;cacheID=(await tool(['cat','config'])).id;assert.match(cacheID,/^[a-f0-9]{64}$/);
 const job=(await request('cloud-backup','POST','/api/futo-backups/repository/'+repositoryID,201,undefined,adminToken)).body.jobId;jobs.push(job);
 const terminal=await until(async()=>(await request('poll-backup','GET','/api/futo-backups/jobs/'+job,200,undefined,adminToken)).body,v=>!['queued','running'].includes(v.status),'cloud backup');
 assert.equal(terminal.status,'complete');assert.deepEqual(terminal.outcome.errors,[]);assert.equal(terminal.outcome.summary.totalFilesProcessed,1);
 const snapshot=terminal.outcome.summary.snapshotId;assert.match(snapshot,/^[a-f0-9]{64}$/);
 assert((await tool(['snapshots','--json','--no-lock'])).some(s=>s.id===snapshot));
 await tool(['restore',snapshot,'--target',root+'/restored','--json']);
 const restored=files(`const fs=require('fs'),c=require('crypto'),r=process.argv[1],b=fs.readFileSync(r+'/restored'+r+'/source/synthetic1970.bin');console.log(JSON.stringify({sha256:c.createHash('sha256').update(b).digest('hex'),bytes:b.length}));`);assert.deepEqual(restored,expected);
 const idle=await until(async()=>(await request('poll-all-jobs','GET','/api/futo-backups/jobs?repositoryId='+repositoryID,200,undefined,adminToken)).body.jobs,v=>v.length===2&&v.every(j=>j.status==='complete'),'metrics complete');jobs.push(...idle.map(j=>j.id));
 const completed=(await request('completed-cloud-backup','GET','/api/futo-backups/jobs/'+job,200,undefined,adminToken)).body;assert.deepEqual(completed,terminal);
 const finalJobs=(await request('finished-cloud-job-list','GET','/api/futo-backups/jobs?repositoryId='+repositoryID,200,undefined,adminToken)).body.jobs;assert.equal(finalJobs.length,2);assert(finalJobs.every(j=>j.status==='complete'));
 const newProxyProcesses=proxyProcesses().filter(pid=>!previousProxyProcesses.has(pid));assert.equal(newProxyProcesses.length,1,'Exactly one owned native proxy must handle this provider');
 const stats=await tool(['stats','--json','--mode','raw-data']);assert.equal(Number(sql(`SELECT "sizeBytes" FROM futo_backups_local_metrics WHERE "repositoryId"=${uuid(repositoryID)};`)),stats.total_size);
 assert.equal(fixtureFailure,undefined);assert(providerCalls.some(c=>c.path.endsWith('/restic')));assert(storageCalls.some(c=>c.method==='POST'&&c.path.includes('/data/')));assert(providerCalls.every(c=>c.authenticated));assert(storageCalls.every(c=>c.authenticated));
 proofs.push({actualHTTPBackupComplete:true,independentSnapshotPresent:true,restored,expected,nativeProxyProcesses:newProxyProcesses.length,independentRawRepositorySize:stats.total_size,metricsMatchIndependentTool:true,encryptedObjects:objects.size,encryptedBytes:[...objects.values()].reduce((n,b)=>n+b.length,0),providerRequests:providerCalls.length,storageRequests:storageCalls.length});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{
  if(unknownOutcome)throw Error('Unknown transport outcome requires reconciliation');
  if(repositoryID){await until(()=>sql(`SELECT count(*)FROM futo_backups_jobs WHERE "repositoryId"=${uuid(repositoryID)}AND status IN('queued','running');`),v=>v==='0','owned jobs terminal');const raw=sql(`SELECT coalesce(json_agg(id),'[]')FROM futo_backups_jobs WHERE "repositoryId"=${uuid(repositoryID)};`);jobs.push(...JSON.parse(raw));sql(`DELETE FROM futo_backups_jobs WHERE "repositoryId"=${uuid(repositoryID)};DELETE FROM futo_backups_repositories WHERE id=${uuid(repositoryID)};`);}
  sql(`DELETE FROM futo_backups_backends WHERE id=${uuid(backendID)};`);
  if(owned)files(`const fs=require('fs'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));if(!r.startsWith('/data/futocloud1970-'))throw Error('Invalid owned root');fs.rmSync(r,{recursive:true,force:true});if(v.cache){if(!/^[a-f0-9]{64}$/.test(v.cache))throw Error('Invalid cache');fs.rmSync('/data/restic-cache/'+v.cache,{recursive:true,force:true});}for(const id of v.jobs){if(!/^[a-f0-9-]{36}$/.test(id))throw Error('Invalid job');fs.rmSync('/data/backups/yucca/logs/jobs/'+id+'.jsonl',{force:true});}console.log('true');`,{cache:cacheID,jobs:[...new Set(jobs)]});
  cleanup={rowsRemoved:true,sourceAndRestoreRemoved:true,cacheRemoved:!!cacheID,jobLogsRemoved:[...new Set(jobs)].length};
 }catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 for(const server of [storageServer,providerServer]){server.closeAllConnections();await new Promise(done=>server.close(done));}
 writeFileSync(output+'/provider.json',JSON.stringify(providerCalls,null,2));writeFileSync(output+'/storage.json',JSON.stringify(storageCalls,null,2));writeFileSync(output+'/proofs.json',JSON.stringify(proofs,null,2));
 writeFileSync(output+'/aliases.json',JSON.stringify({runID,backendID,remoteID,repositoryID,jobs:[...new Set(jobs)]},null,2));
 const summary={kind:'futo_cloud_native_proxy_execution',apiImage:identity.api,runID,requests:records.length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Controlled provider and encrypted in-memory REST store; real HTTP backup and independent worker restore; not a real cloud account acceptance'};
 writeFileSync(output+'/summary.json',JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
