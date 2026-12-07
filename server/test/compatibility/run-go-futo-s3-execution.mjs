/** 验证已登记S3仓库的真实备份和独立恢复，凭据只配置到所属隔离API；只接受归属明确的隔离栈。 */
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
const runID=`futos31970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
import {hkdfSync} from 'node:crypto';
import {S3StorageFixture} from './s3-storage-fixture.mjs';
const root='/data/'+runID,backendID=randomUUID(),repositoryID=randomUUID(),remoteID=randomUUID(),jobs=[],proofs=[];
const access='synthetic1970'+randomBytes(8).toString('hex'),secret=randomBytes(32).toString('hex'),bucket='bucket1970';
const fixture=new S3StorageFixture(bucket,access,secret),gateway=JSON.parse(execFileSync('docker',['network','inspect',network.NetworkID]))[0].IPAM.Config[0].Gateway;
// 请求完成即保存脱敏协议进展，长时间工具重试也能核验当前失败阶段，不靠日志空白判断进程已停止。
fixture.server.on('request',(_req,res)=>res.on('finish',()=>writeFileSync(output+'/storage-live.json',JSON.stringify(fixture.requests,null,2))));
const composeFile=resolve(state,'compose.json'),originalText=readFileSync(composeFile,'utf8'),originalCompose=JSON.parse(originalText),peers=Object.fromEntries(['worker','database','redis'].map(role=>[role,JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0]]));
assert.equal(originalCompose.name,identity.project);writeFileSync(output+'/original-compose.json',originalText,{mode:0o600});
let endpoint,cacheID,configured=false,owned=false,seeded=false;
/** files 只读写本轮合成目录；调用者不将真实媒体、环境或凭据送入日志。 */
function files(script,input){return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',script,root],{input:input===undefined?undefined:JSON.stringify(input),encoding:'utf8'}));}
/** until 等待真实状态满足条件，超时明确失败，不根据轮询次数猜测任务完成。 */
async function until(read,check,label,timeout=90000){const end=Date.now()+timeout;while(Date.now()<end){const value=await read();if(check(value))return value;await new Promise(r=>setTimeout(r,100));}throw Error(label+' timed out');}
/** password 在内存按原远端ID派生隔离安装密钥，不保存派生结果。 */
function password(){const master=JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='encryption-key';")).key;return Buffer.from(hkdfSync('sha256',Buffer.from(master,'hex'),Buffer.alloc(32),Buffer.from('repository-'+remoteID),32)).toString('hex');}
/** tool 异步调用独立原worker Restic；本进程必须继续服务S3请求，不能同步阻塞事件循环。
 * args为固定测试命令；配置及密码只经stdin/工具环境，不经docker argv，不输出原stderr。
 */
async function tool(args){
 const script=`const fs=require('fs'),cp=require('child_process'),v=JSON.parse(fs.readFileSync(0,'utf8'));const out=cp.spawnSync('restic',['--no-cache',...v.args],{env:{...process.env,...v.credentials,RESTIC_PASSWORD:v.password,RESTIC_REPOSITORY:v.endpoint},encoding:'utf8',timeout:30000});if(out.status!==0)process.exit(1);process.stdout.write(out.stdout);`;
 const output=await new Promise((yes,no)=>{const child=spawn('docker',['exec','-i',identity.project+'-worker-1','node','-e',script],{stdio:['pipe','pipe','pipe']});const chunks=[];child.stdout.on('data',b=>chunks.push(b));child.stderr.resume();child.once('error',()=>no(Error('Independent S3 Restic process failed')));child.once('close',code=>code===0?yes(Buffer.concat(chunks).toString()):no(Error('Independent S3 Restic '+args[0]+' failed')));child.stdin.end(JSON.stringify({args,password:password(),endpoint,credentials:awsEnvironment()}));});
 try{return JSON.parse(output);}catch{try{return JSON.parse(output.trim().split('\n').at(-1));}catch{return null;}}
}
/** awsEnvironment 只返回本轮合成凭据，覆盖环境链；不读取或复用真实AWS身份。 */
function awsEnvironment(){return{AWS_ACCESS_KEY_ID:access,AWS_SECRET_ACCESS_KEY:secret,AWS_DEFAULT_REGION:'us-east-1',AWS_SESSION_TOKEN:'',AWS_PROFILE:'',AWS_SHARED_CREDENTIALS_FILE:'/nonexistent-synthetic1970',AWS_EC2_METADATA_DISABLED:'true'};}
/** configure 仅重建本栈API，temporary选择合成HOME及故意无效的父AWS环境。
 * 原wrapper应丢弃父AWS变量，从HOME凭据文件读到正确身份；false按原字节恢复，其他角色不重建。
 */
async function configure(temporary){
 const next=structuredClone(originalCompose);if(temporary)Object.assign(next.services.api.environment,{HOME:root+'/home',AWS_ACCESS_KEY_ID:'parent-must-not-pass1970',AWS_SECRET_ACCESS_KEY:'invalid-parent-secret1970',AWS_SHARED_CREDENTIALS_FILE:'/nonexistent-parent1970',AWS_EC2_METADATA_DISABLED:'true'});
 writeFileSync(composeFile,temporary?JSON.stringify(next,null,2):originalText,{mode:0o600});configured=true;
 execFileSync('docker',['compose','-p',identity.project,'-f',composeFile,'up','-d','--no-deps','--force-recreate','api'],{stdio:'pipe'});
 await until(async()=>{const api=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(api.Image,identity.api);assert.equal(api.Config.Labels['com.docker.compose.project'],identity.project);base='http://'+api.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';try{return(await fetch(base+'/api/server/ping',{signal:AbortSignal.timeout(1000)})).status;}catch{return 0;}},status=>status===200,'API readiness',60000);
 for(const[role,before]of Object.entries(peers)){const current=JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0];assert.equal(current.Id,before.Id);assert.equal(current.State.StartedAt,before.State.StartedAt);assert.equal(current.Image,before.Image);}
}
try{
 for(const table of ['futo_backups_jobs','futo_backups_repositories','futo_backups_backends'])assert.equal(sql('SELECT count(*)FROM '+table+';'),'0');assert.equal(files("console.log(JSON.stringify(require('fs').existsSync(process.argv[1])));"),false);
 const address=await fixture.listen(gateway);endpoint='s3:'+address+'/'+bucket+'/'+remoteID;
 // 未签名请求必须真实拒绝，防止把开放的内存对象服务误当作凭据验收。
 assert.equal((await fetch(address+'/'+bucket,{method:'HEAD'})).status,403);
 owned=true;const expected=files(`const fs=require('fs'),c=require('crypto'),r=process.argv[1],b=Buffer.alloc(256*1024,83);fs.mkdirSync(r);fs.mkdirSync(r+'/source');fs.writeFileSync(r+'/source/synthetic1970.bin',b);fs.utimesSync(r+'/source/synthetic1970.bin',86400,86400);fs.utimesSync(r+'/source',86400,86400);console.log(JSON.stringify({bytes:b.length,sha256:c.createHash('sha256').update(b).digest('hex')}));`);
 files(`const fs=require('fs'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));fs.mkdirSync(r+'/home',{mode:0o700});fs.mkdirSync(r+'/home/.aws',{mode:0o700});fs.writeFileSync(r+'/home/.aws/credentials',v.credentials,{mode:0o600});console.log('true');`,{credentials:['[default]','aws_access_key_id = '+access,'aws_secret_access_key = '+secret,''].join(String.fromCharCode(10))});
 // 原S3 createRepository未实现；以明确的现存仓库夹具建立实际加密存储，不将夹具初始化计作API创建成功。
 await tool(['init','--json']);cacheID=(await tool(['cat','config'])).id;assert.match(cacheID,/^[a-f0-9]{64}$/);
 const configHex=Buffer.from(JSON.stringify({type:'s3',endpoint:address+'/'+bucket})).toString('hex');
 sql(`INSERT INTO futo_backups_backends(id,configuration)VALUES(${uuid(backendID)},convert_from(decode('${configHex}','hex'),'UTF8')::jsonb);INSERT INTO futo_backups_repositories(id,"remoteId","backendId",name)VALUES(${uuid(repositoryID)},'${remoteID}',${uuid(backendID)},'${runID}');INSERT INTO futo_backups_repository_path("repositoryId",path)VALUES(${uuid(repositoryID)},'${root}/source');`);seeded=true;
 await configure(true);
 adminToken=(await request('administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 await request('s3-create-original-error','POST','/api/futo-backups/repository?backend='+backendID,500,{name:runID,worm:false},adminToken);
 await request('anonymous-backup','POST','/api/futo-backups/repository/'+repositoryID,401);
 const job=(await request('s3-backup','POST','/api/futo-backups/repository/'+repositoryID,201,undefined,adminToken)).body.jobId;jobs.push(job);
 const terminal=await until(async()=>(await request('poll-backup','GET','/api/futo-backups/jobs/'+job,200,undefined,adminToken)).body,v=>!['queued','running'].includes(v.status),'S3 backup');
 assert.equal(terminal.status,'complete');assert.deepEqual(terminal.outcome.errors,[]);assert.equal(terminal.outcome.summary.totalFilesProcessed,1);
 const snapshot=terminal.outcome.summary.snapshotId;assert.match(snapshot,/^[a-f0-9]{64}$/);assert((await tool(['snapshots','--json','--no-lock'])).some(s=>s.id===snapshot));await tool(['restore',snapshot,'--target',root+'/restored','--json']);
 const restored=files(`const fs=require('fs'),c=require('crypto'),r=process.argv[1],b=fs.readFileSync(r+'/restored'+r+'/source/synthetic1970.bin');console.log(JSON.stringify({bytes:b.length,sha256:c.createHash('sha256').update(b).digest('hex')}));`);assert.deepEqual(restored,expected);
 const idle=await until(async()=>(await request('poll-jobs','GET','/api/futo-backups/jobs?repositoryId='+repositoryID,200,undefined,adminToken)).body.jobs,v=>v.length===2&&v.every(j=>j.status==='complete'),'S3 metrics');jobs.push(...idle.map(j=>j.id));
 await request('completed-s3-backup','GET','/api/futo-backups/jobs/'+job,200,undefined,adminToken);await request('finished-s3-jobs','GET','/api/futo-backups/jobs?repositoryId='+repositoryID,200,undefined,adminToken);
 const stats=await tool(['stats','--json','--mode','raw-data']);assert.equal(Number(sql(`SELECT "sizeBytes" FROM futo_backups_local_metrics WHERE "repositoryId"=${uuid(repositoryID)};`)),stats.total_size);
 assert.equal(fixture.failure,undefined);assert.equal(fixture.requests.filter(r=>!r.authenticated).length,1);assert(fixture.requests.some(r=>r.method==='PUT'&&r.path.includes('/data/')));assert(fixture.requests.some(r=>r.range));
 proofs.push({existingRepositoryFixture:true,apiRepositoryCreationSupported:false,actualHTTPBackupComplete:true,independentSnapshotPresent:true,restored,expected,metricsMatchIndependentTool:true,independentRawRepositorySize:stats.total_size,signedRequests:fixture.requests.filter(r=>r.authenticated).length,unsignedRequestRejected:true,homeCredentialFileUsedDespiteInvalidParentAWS:true,encryptedObjects:fixture.objects.size});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{
  if(unknownOutcome)throw Error('Unknown transport outcome requires reconciliation');
  if(seeded){await until(()=>sql(`SELECT count(*)FROM futo_backups_jobs WHERE "repositoryId"=${uuid(repositoryID)}AND status IN('queued','running');`),v=>v==='0','owned jobs terminal');jobs.push(...JSON.parse(sql(`SELECT coalesce(json_agg(id),'[]')FROM futo_backups_jobs WHERE "repositoryId"=${uuid(repositoryID)};`)));sql(`DELETE FROM futo_backups_jobs WHERE "repositoryId"=${uuid(repositoryID)};DELETE FROM futo_backups_repositories WHERE id=${uuid(repositoryID)};DELETE FROM futo_backups_backends WHERE id=${uuid(backendID)};`);}
  if(owned)files(`const fs=require('fs'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));if(!r.startsWith('/data/futos31970-'))throw Error('Invalid owned root');fs.rmSync(r,{recursive:true,force:true});if(v.cache){if(!/^[a-f0-9]{64}$/.test(v.cache))throw Error('Invalid owned cache');fs.rmSync('/data/restic-cache/'+v.cache,{recursive:true,force:true});}for(const id of v.jobs){if(!/^[a-f0-9-]{36}$/.test(id))throw Error('Invalid owned job');fs.rmSync('/data/backups/yucca/logs/jobs/'+id+'.jsonl',{force:true});}console.log('true');`,{cache:cacheID,jobs:[...new Set(jobs)]});
  cleanup={rowsRemoved:true,sourceAndRestoreRemoved:true,cacheRemoved:!!cacheID,jobLogsRemoved:[...new Set(jobs)].length};
 }catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 try{if(configured){await configure(false);assert.equal(readFileSync(composeFile,'utf8'),originalText);cleanup.originalComposeRestored=true;cleanup.peersUnchanged=true;}}catch(error){failure??={message:error.message,stack:error.stack};cleanup.restoreError=error.message;}
 await fixture.close();
 writeFileSync(output+'/storage.json',JSON.stringify(fixture.requests,null,2));writeFileSync(output+'/proofs.json',JSON.stringify(proofs,null,2));writeFileSync(output+'/aliases.json',JSON.stringify({runID,backendID,repositoryID,remoteID,cacheID,jobs:[...new Set(jobs)]},null,2));
 const summary={kind:'futo_existing_s3_job_execution',apiImage:identity.api,runID,requests:records.length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Pre-existing S3 repository fixture; actual HTTP backup, independently restored bytes and SigV4 object protocol; original S3 create remains unsupported; no real cloud/multipart/expiry acceptance'};writeFileSync(output+'/summary.json',JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
