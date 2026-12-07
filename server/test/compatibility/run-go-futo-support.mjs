/** 验证支持模式控制、真实 Restic 详细日志及本地模拟云上传；只接受归属明确的隔离栈。 */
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
const runID=`futosupport1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
import {createServer}from'node:http';import{gunzipSync}from'node:zlib';import{hkdfSync}from'node:crypto';import{unlinkSync}from'node:fs';
const root='/data/'+runID,sp='/api/futo-backups/support-mode',rp='/api/futo-backups/repository',jp='/api/futo-backups/jobs',cloudID='d0368cdd-39ae-40e1-91d6-d81815c65c7e',cookie=randomBytes(20).toString('hex');
const gateway=JSON.parse(execFileSync('docker',['network','inspect',network.NetworkID]))[0].IPAM.Config[0].Gateway;
const calls=[],uploads=[],sessions=[],knownJobs=[],keys=[],logPaths=[],proofs=[];let authStatus=200,feature=false,cloudOwned=false,filesOwned=false,savedConfig,configTouched=false,backendID,repositoryID,remoteID,cacheID;
/** provider 是本轮唯一模拟云，只接收合成详细日志；认证仅保存相等性，不保存令牌。 */
async function provider(req,res){try{const chunks=[];for await(const chunk of req)chunks.push(chunk);const bytes=Buffer.concat(chunks);if(req.url.startsWith('/upload/')){assert.equal(req.method,'POST');assert.equal(req.headers['content-encoding'],'gzip');assert.equal(req.headers['content-type'],'application/x-ndjson');assert.equal(req.headers.authorization,'Bearer '+cookie);const lines=gunzipSync(bytes).toString().trim().split('\n').filter(Boolean).map(v=>JSON.parse(v));uploads.push({session:req.url.slice('/upload/'.length),seq:Number(req.headers['x-batch-seq']),final:req.headers['x-batch-final']==='true',dropped:Number(req.headers['x-dropped-lines']),lines});res.writeHead(204);res.end();return;}assert.equal(req.headers.cookie,'yucca-access-token='+cookie);calls.push({method:req.method,path:req.url,accept:req.headers.accept,body:bytes.length?JSON.parse(bytes):null});res.setHeader('content-type','application/json');if(req.method==='GET'&&req.url==='/api/auth'){res.writeHead(authStatus);res.end(JSON.stringify({features:{'support-log-streaming':feature}}));return;}if(req.method==='POST'&&req.url==='/api/support-logs/sessions'){const id='session1970-'+sessions.length;const dto=JSON.parse(bytes);sessions.push({id,...dto});res.writeHead(201);res.end(JSON.stringify({id,token:cookie,url:providerRoot+'/upload/'+id,expiresAt:'2099-01-01T00:00:00Z'}));return;}res.writeHead(404);res.end('{}');}catch(error){failure??={message:error.message,stack:error.stack};res.writeHead(500);res.end('{}');}}
const server=createServer(provider);await new Promise((yes,no)=>{server.once('error',no);server.listen(0,gateway,yes)});const providerRoot='http://'+gateway+':'+server.address().port;
/** valueSQL 只编码合成配置或原私有恢复资料为受控十六进制 SQL 参数；不输出原值。 */
function valueSQL(value){return `convert_from(decode('${Buffer.from(JSON.stringify(value)).toString('hex')}','hex'),'UTF8')::jsonb`;}
/** putConfig 仅设置本轮已保存恢复资料的支持模式键。 */
function putConfig(value){sql(`INSERT INTO futo_backups_config(key,value)VALUES('support-mode',${valueSQL(value)})ON CONFLICT(key)DO UPDATE SET value=excluded.value;`);}
/** files 只在本栈 worker 中访问本轮合成根或精确日志/缓存，供独立产物核验。 */
function files(script,input){return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',script,root],{input:input===undefined?undefined:JSON.stringify(input),encoding:'utf8'}));}
/** until 仅观察同一个已受理任务，不因观察超时重新提交或重启。 */
async function until(read,check,label){const end=Date.now()+90000;while(Date.now()<end){const value=await read();if(check(value))return value;await new Promise(r=>setTimeout(r,80));}throw Error(label+' timed out');}
/** action 通过公开 HTTP 支持模式端点读写，秘密不进入证据。 */
async function action(label,method,status,body,token=adminToken,headers={}){return(await request(label,method,sp,status,body,token,headers)).body;}
/** idle 保留每次公开轮询，确认本轮仓库所有任务实际终态后才允许精确回收。 */
async function idle(){return await until(async()=>(await request('poll-idle','GET',jp+'?repositoryId='+repositoryID,200,undefined,adminToken)).body.jobs,rows=>rows.length>0&&rows.every(j=>!['queued','running'].includes(j.status)),'owned jobs terminal');}
/** downloadActual 经公开协议下载本轮任务实际生成的文件，令牌只在内存；传输异常保留整个现场。 */
async function downloadActual(label,id,logPath,detail){
 const pathname='/api/futo-backups/jobs/'+id+'/'+(detail?'support-log/download':'download');const response=await fetch(base+pathname,{headers:{Authorization:'Bearer '+adminToken,'Accept-Encoding':'identity'},signal:AbortSignal.timeout(30000)});const bytes=Buffer.from(await response.arrayBuffer());records.push({label,method:'GET',path:pathname,status:response.status,expectedStatus:200,result:response.status===200?'passed':'failed',bytes:bytes.length,response:{sha256:createHash('sha256').update(bytes).digest('hex')}});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,200);assert.equal(response.headers.get('content-type'),'application/jsonl');assert.equal(response.headers.get('content-disposition'),'attachment; filename='+id+(detail?'.support.jsonl':'.jsonl'));
 const encoded=files("const fs=require('fs'),p=require('path'),v=JSON.parse(fs.readFileSync(0,'utf8'));let f=p.resolve('/data/backups/yucca',v.path);if(v.detail)f=f.replace(/\\.jsonl$/,'.support.jsonl');if(!f.startsWith('/data/backups/yucca/logs/'))throw Error('Owned log boundary');console.log(JSON.stringify(fs.readFileSync(f).toString('base64')));",{path:logPath,detail});assert.deepEqual(bytes,Buffer.from(encoded,'base64'));
}
/** backup 保存本轮实际任务 ID，终态后独立读取支持文件，核对原始工具输出与支持汇总。 */
async function backup(label,stream,includePaths){
 await action(label+'-enable','PUT',200,{remainingRuns:1,streamToFuto:stream,includePaths});
 const id=(await request(label+'-backup','POST',rp+'/'+repositoryID,201,undefined,adminToken)).body.jobId;knownJobs.push(id);await idle();
 const job=(await request(label+'-job','GET',jp+'/'+id,200,undefined,adminToken)).body;assert.equal(job.status,'complete');assert.deepEqual(job.outcome.errors,[]);assert.equal(job.outcome.support.localDroppedLines,0);assert.equal(job.outcome.support.droppedLines,0);if(stream)assert.equal(job.outcome.support.sessionId,sessions.at(-1).id);else assert(!('sessionId'in job.outcome.support));
 const logPath=sql('SELECT "logFilePath" FROM futo_backups_jobs WHERE id='+uuid(id)+';');logPaths.push(logPath);
 const local=files("const fs=require('fs'),p=require('path'),v=JSON.parse(fs.readFileSync(0,'utf8')),f=p.resolve('/data/backups/yucca',v.path).replace(/\\.jsonl$/,'.support.jsonl');if(!f.startsWith('/data/backups/yucca/logs/')||!f.endsWith('.support.jsonl'))throw Error('Unexpected owned support path');console.log(JSON.stringify(fs.readFileSync(f,'utf8').trim().split('\\n').filter(Boolean).map(x=>JSON.parse(x))));",{path:logPath});assert(local.length>0);assert(local.every(v=>['stdout','stderr'].includes(v.stream)&&typeof v.command==='string'&&typeof v.time==='string'));assert(local.some(v=>v.command==='backup'&&v.message.includes('verbose_status')));assert(JSON.stringify(local).includes(root+'/source'));
 writeFileSync(resolve(output,label+'-local-support.json'),JSON.stringify(local,null,2));await downloadActual(label+'-download-normal',id,logPath,false);await downloadActual(label+'-download-support',id,logPath,true);assert.equal((await action(label+'-remaining','GET',200)).remainingRuns,0);
 if(stream){const session=sessions.at(-1);assert.equal(session.includesPaths,includePaths);assert.equal(session.jobId,id);assert.equal(session.jobName,'repository-backup');assert.equal(session.clientVersion,'1.18.1');const batches=uploads.filter(v=>v.session===session.id);assert(batches.length>0);assert.equal(batches.filter(v=>v.final).length,1);const remote=batches.flatMap(v=>v.lines);assert.equal(remote.length,local.length);if(includePaths)assert(JSON.stringify(remote).includes(root+'/source'));else{assert(!JSON.stringify(remote).includes(root));assert(remote.some(v=>v.message.includes('<path:')));}proofs.push({label,localLines:local.length,remoteLines:remote.length,actualVerboseBackup:true,remotePathsRedacted:!includePaths,actualHTTPLogsMatchedFiles:true});}
 else{assert.equal(uploads.length,0);proofs.push({label,localLines:local.length,actualVerboseBackup:true,localOnly:true,actualHTTPLogsMatchedFiles:true});}
}
try{
 for(const table of ['futo_backups_backends','futo_backups_repositories','futo_backups_jobs','futo_backups_schedule','asset'])assert.equal(sql('SELECT count(*)FROM '+table+';'),'0');
 savedConfig=JSON.parse(sql("SELECT coalesce(json_agg(t),'[]')FROM(SELECT key,value FROM futo_backups_config WHERE key='support-mode')t;"));writeFileSync(resolve(output,'private-config-restore.json'),JSON.stringify(savedConfig),{mode:0o600});configTouched=true;sql("DELETE FROM futo_backups_config WHERE key='support-mode';");
 adminToken=(await request('administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 assert.deepEqual(await action('default','GET',200),{remainingRuns:0,streamToFuto:false,includePaths:false,streamingAvailable:false});
 const credentials={email:runID+'@example.invalid',password:'SyntheticSupport1970!',name:'Support 1970'},user=(await request('create-user','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const member=(await request('member-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const min=(await request('minimum-key','POST','/api/api-keys',201,{name:runID,permissions:['user.read']},adminToken)).body;keys.push(min.apiKey.id);const all=(await request('all-key','POST','/api/api-keys',201,{name:runID,permissions:['all']},adminToken)).body;keys.push(all.apiKey.id);
 for(const method of ['GET','PUT']){const body=method==='PUT'?{remainingRuns:1,streamToFuto:false,includePaths:false}:undefined;await action('anonymous-'+method,method,401,body,null);await action('member-'+method,method,403,body,member);await action('minimum-'+method,method,403,body,null,{'x-api-key':min.secret});}
 await action('all-key-get','GET',200,undefined,null,{'x-api-key':all.secret});
 for(const [label,body]of Object.entries({missing:{},missingRuns:{streamToFuto:false,includePaths:false},stringRuns:{remainingRuns:'1',streamToFuto:false,includePaths:false},negative:{remainingRuns:-1,streamToFuto:false,includePaths:false},fraction:{remainingRuns:1.5,streamToFuto:false,includePaths:false},over:{remainingRuns:21,streamToFuto:false,includePaths:false},unsafe:{remainingRuns:1e20,streamToFuto:false,includePaths:false},wrongBoolean:{remainingRuns:1,streamToFuto:1,includePaths:null},array:[]}))await action('invalid-'+label,'PUT',400,body);
 for(const value of [null,false,{}, {remainingRuns:2,extra1970:'preserve'}]){putConfig(value);const got=await action('legacy-'+JSON.stringify(value),'GET',200);assert.equal(got.streamingAvailable,false);assert.equal(got.remainingRuns,value?.remainingRuns??0);if(value?.extra1970)assert.equal(got.extra1970,'preserve');}
 const localDTO={remainingRuns:20,streamToFuto:false,includePaths:true};assert.deepEqual(await action('save-local-max','PUT',200,{...localDTO,ignored1970:true}),{...localDTO,streamingAvailable:false});assert.deepEqual(JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='support-mode';")),localDTO);
 await action('stream-without-account','PUT',403,{remainingRuns:1,streamToFuto:true,includePaths:false});assert.deepEqual(JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='support-mode';")),localDTO);
 sql(`INSERT INTO futo_backups_backends(id,configuration)VALUES(${uuid(cloudID)},${valueSQL({type:'yucca',url:providerRoot,accessToken:cookie})});`);cloudOwned=true;
 for(const value of [false,'true',1,true]){feature=value;const got=await action('feature-'+JSON.stringify(value),'GET',200);assert.equal(got.streamingAvailable,value===true);}
 authStatus=503;assert.equal((await action('provider-failure','GET',200)).streamingAvailable,false);await action('provider-failure-reject-stream','PUT',403,{remainingRuns:1,streamToFuto:true,includePaths:false});authStatus=200;feature=true;
 files("const fs=require('fs'),r=process.argv[1];if(fs.existsSync(r))throw Error('Owned fixture collision');fs.mkdirSync(r);fs.mkdirSync(r+'/source');fs.mkdirSync(r+'/store');fs.writeFileSync(r+'/source/a1970.jpg','Synthetic support 1970');fs.utimesSync(r+'/source/a1970.jpg',86400,86400);console.log('true');");filesOwned=true;
 backendID=(await request('create-local-backend','POST','/api/futo-backups/backend/local',201,{path:root+'/store'},adminToken)).body.backend.id;
 repositoryID=(await request('create-repository','POST',rp+'?backend='+backendID,201,{name:runID,worm:false,paths:[root+'/source'],retentionPolicy:null},adminToken)).body.repository.id;remoteID=sql('SELECT "remoteId" FROM futo_backups_repositories WHERE id='+uuid(repositoryID)+';');
 const secret=JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='encryption-key';")).key,password=Buffer.from(hkdfSync('sha256',Buffer.from(secret,'hex'),Buffer.alloc(32),Buffer.from('repository-'+remoteID),32)).toString('hex');cacheID=files("const fs=require('fs'),cp=require('child_process'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));const out=cp.spawnSync('restic',['--no-cache','cat','config'],{env:{...process.env,RESTIC_PASSWORD:v.password,RESTIC_REPOSITORY:r+'/store/'+v.remote},encoding:'utf8'});if(out.status!==0)throw Error('Owned config check failed');console.log(JSON.stringify(JSON.parse(out.stdout).id));",{remote:remoteID,password});assert.match(cacheID,/^[a-f0-9]{64}$/);
 await backup('local',false,false);await backup('redacted-cloud',true,false);await backup('paths-cloud',true,true);
 const tasks=(await request('final-job-list','GET',jp+'?repositoryId='+repositoryID,200,undefined,adminToken)).body.jobs;const metrics=tasks.filter(j=>j.name==='repository-sync-metrics');assert(metrics.length>0);assert(metrics.every(j=>!j.outcome?.support));proofs.push({metricsDoNotConsumeOrCreateSupport:true,actualSupportBackups:3,actualCloudSessions:2});
}catch(error){failure??={message:error.message,stack:error.stack};}
finally{
 try{if(failure||unknownOutcome)throw Error('Validation failed or outcome unknown; fixtures and private recovery retained');if(repositoryID){await idle();const rows=JSON.parse(sql('SELECT coalesce(json_agg(t),\'[]\')FROM(SELECT id,"logFilePath" FROM futo_backups_jobs WHERE "repositoryId"='+uuid(repositoryID)+')t;'));for(const row of rows){assert(!['queued','running'].includes(sql('SELECT status FROM futo_backups_jobs WHERE id='+uuid(row.id)+';')));logPaths.push(row.logFilePath);}sql('DELETE FROM futo_backups_jobs WHERE "repositoryId"='+uuid(repositoryID)+';DELETE FROM futo_backups_repositories WHERE id='+uuid(repositoryID)+';');}if(backendID)sql('DELETE FROM futo_backups_backends WHERE id='+uuid(backendID)+';');if(cloudOwned)sql('DELETE FROM futo_backups_backends WHERE id='+uuid(cloudID)+';');if(filesOwned)files("const fs=require('fs'),p=require('path'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));for(const name of new Set(v.logs)){const f=p.resolve('/data/backups/yucca',name);if(!f.startsWith('/data/backups/yucca/logs/')||!f.endsWith('.jsonl'))throw Error('Owned log boundary');for(const x of[f,f.replace(/\\.jsonl$/,'.support.jsonl')])if(fs.existsSync(x))fs.unlinkSync(x);}if(v.cache){if(!/^[a-f0-9]{64}$/.test(v.cache))throw Error('Owned cache boundary');const c='/data/restic-cache/'+v.cache;if(fs.existsSync(c))fs.rmSync(c,{recursive:true});}fs.rmSync(r,{recursive:true});console.log('true');",{logs:logPaths,cache:cacheID});if(configTouched){sql("DELETE FROM futo_backups_config WHERE key='support-mode';");for(const row of savedConfig)putConfig(row.value);unlinkSync(resolve(output,'private-config-restore.json'));}for(const key of keys)await request('cleanup-key','DELETE','/api/api-keys/'+key,204,undefined,adminToken);for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await until(()=>sql('SELECT count(*)FROM "user" WHERE id='+uuid(user.id)+';'),v=>v==='0','owned user deletion');}cleanup={remainingFixtures:0,originalConfigurationRestored:true,ownedLogsFilesCacheRemoved:true,privateRecoveryRemoved:true};}catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 await new Promise(resolve=>server.close(resolve));const stable=records.filter(r=>!r.label.startsWith('poll-'));for(const[file,value]of Object.entries({'proofs.json':proofs,'provider.json':calls,'sessions.json':sessions,'uploads.json':uploads}))writeFileSync(resolve(output,file),JSON.stringify(value,null,2));const summary={kind:'futo_support_mode_native_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,stableRequests:stable.length,stablePassed:stable.filter(r=>r.result==='passed').length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Actual control validation, three verbose backups, local logs and two mock-cloud gzip streams; no real account, full fault/concurrency/overflow or other handler acceptance claim'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
