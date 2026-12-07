/** 验证真实本地快照查询、按策略清理与同步删除；只接受归属明确的隔离栈。 */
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
const runID=`futosnapshots1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
import {hkdfSync} from'node:crypto';import{createRequire}from'node:module';const require=createRequire(resolve(repository,'e2e/package.json'));const{io}=require('socket.io-client');
const root='/data/'+runID,path='/api/futo-backups/repository',jobPath='/api/futo-backups/jobs',keys=[],aliases={},observations=[],proofs=[],snapshotProofs=[],frames=[],sockets=[],knownJobs=[];let owned=false,backendID,repositoryID,remoteID,cacheID;
/** files 只在所属 worker 中操作本轮根目录，脚本不能接触真实图库。 */
function files(script,input){return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',script,root],{input:input===undefined?undefined:JSON.stringify(input),encoding:'utf8'}));}
/** until 按实际协议或 SQL 终态等待，超时保留证据，不推断服务已停止。 */
async function until(read,check,label,timeout=90000){const end=Date.now()+timeout;while(Date.now()<end){const value=await read();if(check(value))return value;await new Promise(r=>setTimeout(r,80));}throw Error(label+' timed out');}
/** capture 记录真实任务/统计生命周期；进度原样保留，后续比较不强行要求跨机器相同速率。 */
async function capture(label,channel='/api/futo-backups/socket.io'){const socket=io(base,{path:channel,transports:['websocket'],extraHeaders:{Authorization:'Bearer '+adminToken},reconnection:false,timeout:5000});sockets.push(socket);socket.onAny((name,...args)=>{if(name.startsWith('{"type":"Job')||name.startsWith('{"type":"Repository'))frames.push({label,name,args});});await until(()=>socket.connected,v=>v,'socket '+label);}
/** pollIdle 通过公开任务查询等待真实终态；所有轮询响应保留，但单独统计，不强求两端轮询次数相同。 */
async function pollIdle(label){const result=await until(async()=>{const value=(await request('poll-'+label,'GET',jobPath+'?repositoryId='+repositoryID,200,undefined,adminToken)).body;return value.jobs;},jobs=>jobs.length>0&&jobs.every(j=>!['queued','running'].includes(j.status)),'actual job completion');return result;}
/** secretPassword 只在内存读取隔离密钥，按原远端 ID 做独立 Node HKDF，不保存结果。 */
function secretPassword(){const secret=JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='encryption-key';")).key;return Buffer.from(hkdfSync('sha256',Buffer.from(secret,'hex'),Buffer.alloc(32),Buffer.from('repository-'+remoteID),32)).toString('hex');}
/** verifyArtifact 在独立原 worker 中以真实工具打开快照并恢复到本轮目标，密码经 stdin/环境传递。 */
function verifyArtifact(stage,snapshot,expected){const proof=files(`const fs=require('fs'),cp=require('child_process'),c=require('crypto'),p=require('path'),r=process.argv[1],input=JSON.parse(fs.readFileSync(0,'utf8'));if(!r.startsWith('/data/futosnapshots1970-'))throw Error('Invalid owned root');const env={...process.env,RESTIC_PASSWORD:input.password,RESTIC_REPOSITORY:r+'/store/'+input.remote};function run(args){const v=cp.spawnSync('restic',['--no-cache',...args],{env,encoding:'utf8'});if(v.status!==0)throw Error('Independent Restic failed');return v.stdout;}const snaps=JSON.parse(run(['snapshots','--json','--no-lock',input.snapshot]));if(!snaps.some(s=>s.id===input.snapshot))throw Error('Snapshot missing');const target=r+'/restored-'+input.stage;run(['restore',input.snapshot,'--target',target,'--json']);let hashes={};for(const name of Object.keys(input.expected)){const original=r+'/source/'+name,destination=target+original;if(!fs.existsSync(destination))throw Error('Restored file missing');hashes[name]=c.createHash('sha256').update(fs.readFileSync(destination)).digest('hex');if(hashes[name]!==input.expected[name])throw Error('Restored file hash mismatch');}const stats=JSON.parse(run(['stats','--json','--mode','raw-data']));console.log(JSON.stringify({stage:input.stage,snapshotPresent:true,restoredFiles:Object.keys(hashes).length,restoredHashes:hashes,rawRepositorySize:stats.total_size}));`,{stage,snapshot,expected,password:secretPassword(),remote:remoteID});proofs.push(proof);return proof;}
/** ownJobAliases 将实际任务 ID 对应到生命周期标签，保留列表的原时间/sequence 顺序。 */
function ownJobAliases(jobs,stage){for(const j of jobs){if(!aliases[j.id]){const name=j.name==='repository-sync-metrics'?'metrics':j.name;aliases[j.id]='<'+name+':'+stage+'>';knownJobs.push(j.id);}}}
/** publicJob 核验原公开 DTO 没有内部数据；真实终态不能只靠进度 100%。 */
function publicJob(j){if(['repository-prune','repository-snapshot-forget'].includes(j.name))assert.equal(j.status,'complete');for(const k of['data','logFilePath','sequence'])assert(!Object.hasOwn(j,k));assert(!JSON.stringify(j).includes('not-executed1970'));if(j.status==='complete'){assert(j.end);assert.deepEqual(j.outcome.errors,[]);}}
/** verifySnapshots 在原 worker 用真实只读工具核对 rows 的完整公开投影和原表大小；stage 标识独立观察阶段。 */
function verifySnapshots(rows,stage){const proof=files(`const fs=require('fs'),cp=require('child_process'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));const env={...process.env,RESTIC_PASSWORD:v.password,RESTIC_REPOSITORY:r+'/store/'+v.remote};function tool(args){const out=cp.spawnSync('restic',['--no-cache',...args],{env,encoding:'utf8'});if(out.status!==0)throw Error('Independent snapshots read failed');return JSON.parse(out.stdout);}console.log(JSON.stringify({snapshots:tool(['snapshots','--json','--no-lock']),rawRepositorySize:tool(['stats','--json','--mode','raw-data']).total_size}));`,{remote:remoteID,password:secretPassword()});
 const projected=proof.snapshots.map(({summary,...snapshot})=>{const out={};for(const k of['time','parent','tree','paths','hostname','username','uid','gid','excludes','tags','program_version','id','short_id'])if(Object.hasOwn(snapshot,k))out[k]=snapshot[k];out.time=new Date(out.time).toISOString();if(summary)out.summary={filesNew:summary.files_new,filesChanged:summary.files_changed,filesUnmodified:summary.files_unmodified,totalFiles:summary.total_files_processed,totalBytes:summary.total_bytes_processed,dataAdded:summary.data_added};return out;});assert.deepEqual(rows,projected);
 assert.equal(Number(sql(`SELECT "sizeBytes" FROM futo_backups_local_metrics WHERE "repositoryId"=${uuid(repositoryID)};`)),proof.rawRepositorySize);for(const snapshot of rows){aliases[snapshot.tree]??='<tree:'+aliases[snapshot.id]+'>';aliases[snapshot.short_id]=aliases[snapshot.id];if(snapshot.hostname)aliases[snapshot.hostname]='<hostname>';if(snapshot.summary)aliases['dataAdded:'+snapshot.summary.dataAdded]='<added:'+aliases[snapshot.id]+'>';}
 snapshotProofs.push({stage,...proof});
}
try{
 for(const table of['futo_backups_jobs','futo_backups_repositories','futo_backups_backends','futo_backups_schedule'])assert.equal(sql('SELECT count(*)FROM '+table+';'),'0');assert.equal(files("console.log(JSON.stringify(require('fs').existsSync(process.argv[1])));"),false);owned=true;
 let expected=files(`const fs=require('fs'),c=require('crypto'),r=process.argv[1];fs.mkdirSync(r);fs.mkdirSync(r+'/store');fs.mkdirSync(r+'/source');fs.mkdirSync(r+'/source/nested');const entries={'a1970.txt':Buffer.from('Synthetic backup 1970'),'照片1970.bin':Buffer.alloc(512*1024,71),'nested/zero1970.bin':Buffer.alloc(0)};let hashes={};for(const[name,value]of Object.entries(entries)){const p=r+'/source/'+name;fs.writeFileSync(p,value);fs.utimesSync(p,86400,86400);hashes[name]=c.createHash('sha256').update(value).digest('hex');}for(const p of[r+'/source/nested',r+'/source'])fs.utimesSync(p,86400,86400);console.log(JSON.stringify(hashes));`);
 adminToken=(await request('administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 backendID=(await request('create-backend','POST','/api/futo-backups/backend/local',201,{path:root+'/store'},adminToken)).body.backend.id;aliases[backendID]='<backend>';const repo=(await request('create-repository','POST',path+'?backend='+backendID,201,{name:runID,worm:false,paths:[root+'/source'],retentionPolicy:null},adminToken)).body.repository;repositoryID=repo.id;aliases[repositoryID]='<repository>';remoteID=sql(`SELECT "remoteId" FROM futo_backups_repositories WHERE id=${uuid(repositoryID)};`);aliases[remoteID]='<remote>';
 // 在执行前读取实际加密仓库配置的公开 ID，之后仅清理它对应的缓存，不清空共享缓存根。
 cacheID=files("const fs=require('fs'),cp=require('child_process'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));const out=cp.spawnSync('restic',['--no-cache','cat','config'],{env:{...process.env,RESTIC_PASSWORD:v.password,RESTIC_REPOSITORY:r+'/store/'+v.remote},encoding:'utf8'});if(out.status!==0)throw Error('Independent repository config read failed');console.log(JSON.stringify(JSON.parse(out.stdout).id));",{remote:remoteID,password:secretPassword()});assert.match(cacheID,/^[0-9a-f]{64}$/);aliases[cacheID]='<restic-repository>';

 const credentials={email:runID+'@example.invalid',password:'SyntheticExecute1970!',name:'Execute 1970'},memberUser=(await request('create-user','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(memberUser);const member=(await request('login-user','POST','/api/auth/login',201,credentials)).body.accessToken;const min=(await request('minimal-key','POST','/api/api-keys',201,{name:runID,permissions:['user.read']},adminToken)).body;keys.push(min.apiKey.id);
 for(const [method,url]of[['POST',path+'/'+repositoryID],['GET',jobPath+'?repositoryId='+repositoryID],['GET',jobPath+'/'+randomUUID()],['DELETE',jobPath+'/'+randomUUID()]]){await request('anonymous-'+method+(url.includes('?')?'-list':url.startsWith(jobPath)?'-job':'-backup'),method,url,401);await request('member-'+method,method,url,403,undefined,member);await request('minimum-key-'+method,method,url,403,undefined,undefined,{'x-api-key':min.secret});}
 await request('missing-query','GET',jobPath,400,undefined,adminToken);assert.deepEqual((await request('empty-repository-query','GET',jobPath+'?repositoryId=',200,undefined,adminToken)).body,{jobs:[]});await request('duplicate-query','GET',jobPath+'?repositoryId=a&repositoryId=b',400,undefined,adminToken);await request('invalid-job-id','GET',jobPath+'/not-uuid',400,undefined,adminToken);await request('missing-job','GET',jobPath+'/'+randomUUID(),404,undefined,adminToken);await request('missing-repository','POST',path+'/'+randomUUID(),404,undefined,adminToken);
 await capture('admin');await capture('photos','/api/socket.io');
 for(const stage of[1,2]){if(stage===2){expected=files(`const fs=require('fs'),c=require('crypto'),r=process.argv[1];fs.writeFileSync(r+'/source/a1970.txt','Updated synthetic backup 1970');fs.utimesSync(r+'/source/a1970.txt',172800,172800);let h={};for(const name of['a1970.txt','照片1970.bin','nested/zero1970.bin'])h[name]=c.createHash('sha256').update(fs.readFileSync(r+'/source/'+name)).digest('hex');console.log(JSON.stringify(h));`);}const job=(await request('manual-backup-'+stage,'POST',path+'/'+repositoryID,201,undefined,adminToken)).body.jobId;aliases[job]='<backup:'+stage+'>';knownJobs.push(job);const jobs=await pollIdle('backup-'+stage);ownJobAliases(jobs,stage);const done=(await request('completed-backup-'+stage,'GET',jobPath+'/'+job,200,undefined,adminToken)).body;publicJob(done);assert.equal(done.status,'complete');assert.equal(done.outcome.summary.type,'backup');assert.equal(done.outcome.summary.totalFilesProcessed,3);assert.match(done.outcome.summary.snapshotId,/^[0-9a-f]{64}$/);aliases[done.outcome.summary.snapshotId]='<snapshot:'+stage+'>';assert.equal(done.outcome.summary.filesNew,stage===1?3:0);assert.equal(done.outcome.summary.filesChanged,stage===1?0:1);for(const item of jobs)publicJob(item);assert.equal(jobs.filter(j=>j.name==='repository-sync-metrics').length,stage);const artifact=verifyArtifact(stage,done.outcome.summary.snapshotId,expected);const metrics=JSON.parse(sql(`SELECT json_build_object('size',"sizeBytes",'status',"lastBackupStatus",'duration',"lastBackupDuration")FROM futo_backups_local_metrics WHERE "repositoryId"=${uuid(repositoryID)};`));assert.equal(metrics.size,artifact.rawRepositorySize);assert.equal(metrics.status,'complete');assert(metrics.duration>=0);await until(()=>frames.some(f=>{try{const e=JSON.parse(f.name);return e.type==='JobUpdate'&&e.job?.status==='complete'&&aliases[e.jobId]==='<metrics:'+stage+'>';}catch{return false}}),v=>v,'metrics lifecycle event');}
 const listed=(await request('finished-job-list','GET',jobPath+'?repositoryId='+repositoryID,200,undefined,adminToken)).body.jobs;assert.equal(listed.length,4);for(const j of listed)publicJob(j);assert.equal(frames.filter(f=>f.label==='photos').length,0);

 // 两次真实快照已经独立恢复；现在使用原公开查询，核对工具投影并只删除本轮仓库快照。
 await request('prune-missing-policy','POST',path+'/'+repositoryID+'/snapshots/prune',400,undefined,adminToken);
 await request('snapshots-missing-repository','GET',path+'/'+randomUUID()+'/snapshots',404,undefined,adminToken);
 await request('prune-missing-repository','POST',path+'/'+randomUUID()+'/snapshots/prune',404,undefined,adminToken);
 const initial=(await request('snapshots-before-prune','GET',path+'/'+repositoryID+'/snapshots',200,undefined,adminToken)).body.snapshots;assert.equal(initial.length,2);verifySnapshots(initial,'initial');
 await request('set-retention','PATCH',path+'/'+repositoryID,200,{retentionPolicy:{keepLast:1}},adminToken);
 const prune=(await request('prune-one','POST',path+'/'+repositoryID+'/snapshots/prune',201,undefined,adminToken)).body.jobId;aliases[prune]='<prune>';knownJobs.push(prune);
 let jobs=await pollIdle('prune');ownJobAliases(jobs,'prune');publicJob((await request('completed-prune','GET',jobPath+'/'+prune,200,undefined,adminToken)).body);
 assert.equal(jobs.filter(j=>j.name==='repository-sync-metrics').length,3);
 const retained=(await request('snapshots-after-prune','GET',path+'/'+repositoryID+'/snapshots',200,undefined,adminToken)).body.snapshots;assert.equal(retained.length,1);assert.equal(aliases[retained[0].id],'<snapshot:2>');verifySnapshots(retained,'pruned');
 const snapshots=path+'/'+repositoryID+'/snapshots';
 await request('forget-retained','DELETE',snapshots+'/'+retained[0].id,200,undefined,adminToken);const atReturn=(await request('forget-status-at-http-return','GET',jobPath+'?repositoryId='+repositoryID,200,undefined,adminToken)).body.jobs;assert.equal(atReturn.find(j=>j.name==='repository-snapshot-forget')?.status,'complete','DELETE must wait for actual terminal before returning');jobs=await pollIdle('forget');ownJobAliases(jobs,'forget');assert.equal(jobs.filter(j=>j.name==='repository-sync-metrics').length,4);const forgotten=jobs.find(j=>j.name==='repository-snapshot-forget');publicJob((await request('completed-forget','GET',jobPath+'/'+forgotten.id,200,undefined,adminToken)).body);
 assert.deepEqual((await request('snapshots-after-forget','GET',snapshots,200,undefined,adminToken)).body,{snapshots:[]});verifySnapshots([],'empty');
 // 非管理员、无权限密钥和匿名不得接触快照读取或修改。
 for(const [method,url]of[['GET',snapshots],['POST',snapshots+'/prune'],['DELETE',snapshots+'/'+retained[0].id]]){await request('snapshots-anonymous-'+method,method,url,401);await request('snapshots-member-'+method,method,url,403,undefined,member);await request('snapshots-minimal-key-'+method,method,url,403,undefined,undefined,{'x-api-key':min.secret});}
 await until(()=>frames.some(f=>{try{const e=JSON.parse(f.name);return e.type==='JobUpdate'&&e.job?.status==='complete'&&aliases[e.jobId]==='<metrics:forget>';}catch{return false}}),v=>v,'final metric lifecycle');
 assert.equal(frames.filter(f=>f.label==='photos').length,0);observations.push({realBackups:2,independentlyRestoredFiles:6,retentionKeptNewest:true,retentionRemovedOlder:true,deleteWaitedForActualTerminal:true,remainingSnapshots:0,actualSyncMetricJobs:4});

}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{for(const socket of sockets)socket.disconnect();if(unknownOutcome)throw Error('Unknown transport outcome; owned artifacts retained for reconciliation');if(repositoryID){await until(()=>sql(`SELECT count(*)FROM futo_backups_jobs WHERE "repositoryId"=${uuid(repositoryID)}AND status IN('queued','running');`),v=>v==='0','all owned jobs terminal');sql(`DELETE FROM futo_backups_jobs WHERE "repositoryId"=${uuid(repositoryID)};DELETE FROM futo_backups_repositories WHERE id=${uuid(repositoryID)};`);}if(backendID)sql(`DELETE FROM futo_backups_backends WHERE id=${uuid(backendID)};`);if(cacheID){assert.match(cacheID,/^[0-9a-f]{64}$/);files("const fs=require('fs'),id=JSON.parse(fs.readFileSync(0,'utf8'));if(!/^[0-9a-f]{64}$/.test(id))throw Error('Invalid owned cache');const base='/data/restic-cache';fs.rmSync(base+'/'+id,{recursive:true,force:true});if(fs.existsSync(base)&&fs.readdirSync(base).every(n=>n==='CACHEDIR.TAG'))fs.rmSync(base+'/CACHEDIR.TAG',{force:true});console.log(JSON.stringify(!fs.existsSync(base+'/'+id)));",cacheID);}if(owned){assert(root.startsWith('/data/futosnapshots1970-'));assert.equal(files("const fs=require('fs');fs.rmSync(process.argv[1],{recursive:true,force:true});console.log(JSON.stringify(fs.existsSync(process.argv[1])));"),false);}if(knownJobs.length)files(`const fs=require('fs'),ids=JSON.parse(fs.readFileSync(0,'utf8'));for(const id of ids){if(!/^[0-9a-f-]{36}$/.test(id))throw Error('Invalid owned log ID');fs.rmSync('/data/backups/yucca/logs/jobs/'+id+'.jsonl',{force:true});}console.log('true');`,knownJobs);for(const id of keys)await request('cleanup-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await until(()=>sql(`SELECT count(*)FROM "user"WHERE id=${uuid(user.id)};`),v=>v==='0','worker user deletion');}cleanup={remainingFixtures:0,remainingUsers:0,remainingKeys:0,syntheticDirectoryRemoved:true,ownedJobLogsRemoved:true,ownedCacheRemoved:true};}catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 writeFileSync(resolve(output,'aliases.json'),JSON.stringify({ids:aliases,runID,proofs,snapshotProofs},null,2));writeFileSync(resolve(output,'events.json'),JSON.stringify(frames,null,2));writeFileSync(resolve(output,'proofs.json'),JSON.stringify(proofs,null,2));writeFileSync(resolve(output,'observations.json'),JSON.stringify(observations,null,2));const stable=records.filter(r=>!r.label.startsWith('poll-')),summary={kind:'futo_local_snapshot_execution_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,stableRequests:stable.length,stablePassed:stable.filter(r=>r.result==='passed').length,pollRequests:records.length-stable.length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Real local snapshots, keep-last retention and synchronous deletion; all files owned synthetic artifacts'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
