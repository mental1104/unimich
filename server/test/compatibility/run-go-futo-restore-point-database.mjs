/** 验证远端恢复点文件阶段、全局活动门禁和独立文件哈希；只接受归属明确的合成栈，不代表数据库恢复验收。 */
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
const runID=`futodbrecover1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let unknownOutcome;let cleanup;let adminToken;

/** redact 递归隐藏 value 中的会话和密钥字符串，保留正文结构供独立评审；布尔密码状态保留。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

/** 对 method/path 发起实际请求并严格核对 status；body 为协议 DTO，token 为本次内存会话。
 * 返回解析正文和响应头；只保存状态、标签与正文摘要，不把登录或密钥凭据写入证据。
 */
async function request(label,method,path,status,body,token,headers={}){
 const h={connection:"close",...headers};if(token)h.Authorization=`Bearer ${token}`;if(body!==undefined)h['content-type']='application/json';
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

import {hkdfSync} from'node:crypto';
const root='/data/'+runID,rp='/api/futo-backups/repository',jp='/api/futo-backups/jobs',cp='/api/futo-backups/config',sp='/api/futo-backups/schedule',aliases={},knownJobs=[],ownedBackups=[],proofs=[];
const table='contract_point1970_'+randomBytes(6).toString('hex'),stateName=runID+'-config1970.txt';let owned=false,tableOwned=false,backendID,repositoryID,remoteID,cacheID,planID,afterPlanID,pointID,createdTag=false,originalBandwidth,originalThrottle,originalDigest,sqlTransientReads=0;
/** uuid 仅允许本轮随机 UUID 出现在精确核验和清理 SQL 中。 */
function uuid(v){assert.match(v,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);return "'"+v+"'";}
/** files 只在所属 worker 操作本轮新根、具名配置/备份，密码经 stdin 进入独立工具环境。 */
function files(script,input){return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',script,root],{input:input===undefined?undefined:JSON.stringify(input),encoding:'utf8'}));}
/** until 等待明确状态；超时保留仍可能执行的资源，不重启或重新提交恢复。 */
async function until(read,check,label,timeout=180000){const end=Date.now()+timeout;while(Date.now()<end){const v=await read();if(check(v))return v;await new Promise(r=>setTimeout(r,120));}throw Error(label+' timed out');}
/** password 只在内存使用真实远端 ID 派生原密码，不保存或输出。 */
function password(){const key=JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='encryption-key';")).key;return Buffer.from(hkdfSync('sha256',Buffer.from(key,'hex'),Buffer.alloc(32),Buffer.from('repository-'+remoteID),32)).toString('hex');}
/** pointState 独立只读观察实际恢复期间的当前任务；SQL 断连只记录，不重试任何写入或重启进程。 */
function pointState(){try{return sql('SELECT status FROM futo_backups_jobs WHERE id='+uuid(pointID)+';');}catch{sqlTransientReads++;return undefined;}}
try{
 for(const t of['futo_backups_jobs','futo_backups_repositories','futo_backups_backends','futo_backups_schedule','futo_backups_integrations_immich_config','asset'])assert.equal(sql('SELECT count(*)FROM '+t+';'),'0');
 assert.equal(sql("SELECT count(*)FROM futo_backups_config WHERE key='restore-awaiting-continue';"),'0');
 originalDigest=sql("SELECT md5(coalesce(json_agg(t ORDER BY key)::text,''))FROM futo_backups_config t;");originalThrottle=sql("SELECT value::text FROM futo_backups_config WHERE key='throttle';");
 createdTag=files("const fs=require('fs'),p=require('path'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));function walk(d){return fs.readdirSync(d,{withFileTypes:true}).flatMap(e=>e.isDirectory()?walk(p.join(d,e.name)):[p.join(d,e.name)]);}if(fs.existsSync(r)||walk('/data/backups').some(n=>!n.endsWith('/.immich')&&!n.endsWith('/CACHEDIR.TAG')))throw Error('Existing data prevents isolated database restore fixture');if(fs.existsSync('/data/backups/yucca/'+v.name))throw Error('State name collision');fs.mkdirSync(r);fs.mkdirSync(r+'/source');fs.mkdirSync(r+'/store');fs.writeFileSync(r+'/source/a1970.txt','Synthetic point database 1970');fs.utimesSync(r+'/source/a1970.txt',86400,86400);fs.mkdirSync('/data/backups/yucca/logs',{recursive:true});fs.writeFileSync('/data/backups/yucca/'+v.name,'Original config 1970');const tag='/data/backups/yucca/logs/CACHEDIR.TAG',made=!fs.existsSync(tag);if(made)fs.writeFileSync(tag,'Signature: 8a477f597d28d172789f06886806bc55'+String.fromCharCode(10));console.log(JSON.stringify(made));",{name:stateName});owned=true;
 assert.match(table,/^contract_point1970_[a-f0-9]{12}$/);sql('CREATE TABLE '+table+"(id integer PRIMARY KEY,value text NOT NULL);INSERT INTO "+table+" VALUES(1970,'original1970');");tableOwned=true;
 adminToken=(await request('administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 originalBandwidth=(await request('original-config','GET',cp,200,undefined,adminToken)).body.bandwidth;
 await request('snapshot-bandwidth','PUT',cp,200,{bandwidth:{bytesPerSec:104857600}},adminToken);
 backendID=(await request('create-backend','POST','/api/futo-backups/backend/local',201,{path:root+'/store'},adminToken)).body.backend.id;aliases[backendID]='<backend>';
 repositoryID=(await request('create-repository','POST',rp+'?backend='+backendID,201,{name:runID,worm:false,paths:[root+'/source','/data/backups'],retentionPolicy:null},adminToken)).body.repository.id;aliases[repositoryID]='<repository>';
 remoteID=sql('SELECT "remoteId" FROM futo_backups_repositories WHERE id='+uuid(repositoryID)+';');aliases[remoteID]='<remote>';
 cacheID=files("const fs=require('fs'),cp=require('child_process'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));const out=cp.spawnSync('restic',['--no-cache','cat','config'],{env:{...process.env,RESTIC_PASSWORD:v.password,RESTIC_REPOSITORY:r+'/store/'+v.remote},encoding:'utf8'});if(out.status!==0)throw Error('Independent config read failed');console.log(JSON.stringify(JSON.parse(out.stdout).id));",{password:password(),remote:remoteID});assert.match(cacheID,/^[0-9a-f]{64}$/);
 planID=(await request('create-restorable-plan','POST',sp,201,{name:runID,cron:'* * * * * *',paused:false,repositories:[]},adminToken)).body.schedule.id;aliases[planID]='<plan>';
 const backup=(await request('create-database-backup','POST',rp+'/'+repositoryID,201,undefined,adminToken)).body.jobId;knownJobs.push(backup);aliases[backup]='<backup>';
 const jobs=await until(async()=>{const r=await request('poll-backup','GET',jp+'?repositoryId='+repositoryID,200,undefined,adminToken);return r.body.jobs;},v=>v.length>=2&&v.every(j=>!['queued','running'].includes(j.status)),'real database backup');
 for(const j of jobs)if(j.id!==backup){knownJobs.push(j.id);aliases[j.id]='<metrics>';}
 const done=(await request('database-backup-done','GET',jp+'/'+backup,200,undefined,adminToken)).body;assert.equal(done.status,'complete');assert.deepEqual(done.outcome.errors,[]);const snapshot=done.outcome.summary.snapshotId;aliases[snapshot]='<snapshot>';
 const dump=files("const fs=require('fs'),cp=require('child_process'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));const o=cp.spawnSync('restic',['--no-cache','snapshots','--json','--no-lock',v.snapshot],{env:{...process.env,RESTIC_PASSWORD:v.password,RESTIC_REPOSITORY:r+'/store/'+v.remote},encoding:'utf8'});if(o.status!==0)throw Error('Independent snapshot failed');const tag=JSON.parse(o.stdout)[0].tags.find(t=>t.startsWith('yucca.v1.immichBackupFileName='));if(!tag)throw Error('Actual database dump tag missing');console.log(JSON.stringify(tag.slice(tag.indexOf('=')+1)));",{password:password(),remote:remoteID,snapshot});
 assert.match(dump,/^\/data\/backups\/immich-db-backup-[A-Za-z0-9_.-]+\.sql\.gz$/);ownedBackups.push(dump.split('/').at(-1));aliases[dump]='<database-dump>';aliases[dump.split('/').at(-1)]='<database-dump-name>';
 await request('pause-live-plan','PATCH',sp+'/'+planID,200,{paused:true},adminToken);
 afterPlanID=(await request('create-post-snapshot-plan','POST',sp,201,{name:runID+'-after',cron:'0 0 1 1 *',paused:true,repositories:[]},adminToken)).body.schedule.id;aliases[afterPlanID]='<after-plan>';
 await request('change-bandwidth','PUT',cp,200,{bandwidth:{bytesPerSec:209715200}},adminToken);
 sql("UPDATE "+table+" SET value='changed1970' WHERE id=1970;");
 files("const fs=require('fs'),v=JSON.parse(fs.readFileSync(0,'utf8'));fs.writeFileSync('/data/backups/yucca/'+v.name,'Changed config 1970');console.log('true');",{name:stateName});
 const started=Date.now(),beforeAPI=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0],beforeFiles=files("console.log(JSON.stringify(require('fs').readdirSync('/data/backups')));");
 pointID=(await request('restore-point-database','POST',rp+'/'+remoteID+'/snapshots/'+snapshot+'/restore-from-point?backend='+backendID,201,{include:[root+'/source',dump],yuccaConfig:'/data/backups/yucca'},adminToken)).body.jobId;knownJobs.push(pointID);aliases[pointID]='<point>';
 await until(pointState,s=>s!==undefined&&s!==''&&!['queued','running'].includes(s),'actual point database terminal');
 const restored=(await request('restored-point-job','GET',jp+'/'+pointID,200,undefined,adminToken)).body;assert.equal(restored.status,'complete');assert.deepEqual(restored.outcome.errors,[]);assert.equal(restored.outcome.summary.type,'restore');
 // 真实数据库替换并完成核心重建后，ready 必须来自新一代初始化结果，继续提示必须关联当前任务。
 const onboarding=(await request('onboarding-after-database-rebootstrap','GET','/api/futo-backups/onboarding',200,undefined,adminToken)).body;assert.equal(onboarding.status,'ready');assert.equal(onboarding.restoreJobId,pointID);assert(!('error' in onboarding));
 assert.equal(sql('SELECT value FROM '+table+' WHERE id=1970;'),'original1970');assert.equal(files("const fs=require('fs'),v=JSON.parse(fs.readFileSync(0,'utf8'));console.log(JSON.stringify(fs.readFileSync('/data/backups/yucca/'+v.name,'utf8')));",{name:stateName}),'Original config 1970');
 assert.deepEqual(JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='restore-awaiting-continue';")),{isAwaiting:true,databaseRestored:true});
 const backupRestored=(await request('reconciled-backup','GET',jp+'/'+backup,200,undefined,adminToken)).body;assert.equal(backupRestored.status,'incomplete');
 assert.equal(sql('SELECT count(*) FROM futo_backups_schedule WHERE id='+uuid(afterPlanID)+';'),'0');
 const config=(await request('restored-bandwidth','GET',cp,200,undefined,adminToken)).body;assert.equal(config.bandwidth.bytesPerSec,104857600);
 await until(()=>sql('SELECT extract(epoch FROM "lastRun")*1000 FROM futo_backups_schedule WHERE id='+uuid(planID)+';'),s=>Number(s)>started,'restored schedule actual tick');
 const plans=(await request('restored-plan-list','GET',sp,200,undefined,adminToken)).body;assert(plans.schedules.some(p=>p.id===planID&&!p.paused&&Date.parse(p.lastRun)>started));assert(!plans.schedules.some(p=>p.id===afterPlanID));
 const afterAPI=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(afterAPI.State.StartedAt,beforeAPI.State.StartedAt);assert.equal(afterAPI.Image,identity.api);assert.equal(afterAPI.State.Status,'running');
 const filesAfter=files("const fs=require('fs');console.log(JSON.stringify(fs.readdirSync('/data/backups').filter(n=>fs.statSync('/data/backups/'+n).isFile())));");
 const restorePoints=filesAfter.filter(n=>!beforeFiles.includes(n)&&/^restore-point-immich-db-backup-[A-Za-z0-9_.-]+\.sql\.gz$/.test(n));assert.equal(restorePoints.length,1);ownedBackups.push(...restorePoints);
 assert.deepEqual((await request('continue-database-restore','POST','/api/futo-backups/onboarding/restore/continue',201,undefined,adminToken)).body,{databaseRestored:true});assert.equal(sql("SELECT count(*)FROM futo_backups_config WHERE key='restore-awaiting-continue';"),'0');
 proofs.push({actualDatabaseSeedRestored:true,actualConfigurationRestored:true,runningPointPersistedAndCompleted:true,snapshotBackupReconciledIncomplete:true,postSnapshotPlanRemoved:true,restoredPlanClockRan:true,bandwidthCacheRebootstrapped:true,databaseContinueReturnedTrue:true,realPreRestorePointCreated:true,apiGenerationUnchanged:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{
  if(unknownOutcome)throw Error('Unknown HTTP operation outcome; owned artifacts retained');
  if(failure)throw Error('Validation failed; owned database restore artifacts retained for reconciliation');
  if(pointID){const state=pointState();assert(state&&!['queued','running'].includes(state),'Point must be terminal before teardown');}
  for(const id of[planID,afterPlanID].filter(Boolean))if(sql('SELECT count(*)FROM futo_backups_schedule WHERE id='+uuid(id)+';')==='1')await request(id===planID?'cleanup-restored-plan':'cleanup-after-plan','DELETE',sp+'/'+id,200,undefined,adminToken);
  if(knownJobs.length)sql('DELETE FROM futo_backups_jobs WHERE id IN('+knownJobs.map(uuid).join(',')+');');
  if(repositoryID)sql('DELETE FROM futo_backups_repositories WHERE id='+uuid(repositoryID)+';');if(backendID)sql('DELETE FROM futo_backups_backends WHERE id='+uuid(backendID)+';');if(tableOwned)sql('DROP TABLE IF EXISTS '+table+';');
  if(originalBandwidth){await request('restore-original-bandwidth','PUT',cp,200,{bandwidth:originalBandwidth},adminToken);if(originalThrottle==='')sql("DELETE FROM futo_backups_config WHERE key='throttle';");else sql("UPDATE futo_backups_config SET value=convert_from(decode('"+Buffer.from(originalThrottle).toString('hex')+"','hex'),'UTF8')::jsonb WHERE key='throttle';");}
  if(owned)sql("DELETE FROM futo_backups_config WHERE key='restore-awaiting-continue';");
  if(owned)files("const fs=require('fs'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));if(!r.startsWith('/data/futodbrecover1970-')||!v.name.startsWith(r.split('/').at(-1)))throw Error('Owned root required');fs.rmSync(r,{recursive:true,force:true});fs.rmSync('/data/backups/yucca/'+v.name,{force:true});for(const n of v.backups){if(!/^(immich-db-backup-|restore-point-immich-db-backup-)[A-Za-z0-9_.-]+\\.sql\\.gz$/.test(n))throw Error('Invalid owned backup');fs.rmSync('/data/backups/'+n,{force:true});}for(const id of v.jobs){if(!/^[0-9a-f-]{36}$/.test(id))throw Error('Invalid job');fs.rmSync('/data/backups/yucca/logs/jobs/'+id+'.jsonl',{force:true});}if(v.cache){if(!/^[0-9a-f]{64}$/.test(v.cache))throw Error('Invalid cache');fs.rmSync('/data/restic-cache/'+v.cache,{recursive:true,force:true});}if(v.tag)fs.rmSync('/data/backups/yucca/logs/CACHEDIR.TAG',{force:true});console.log('true');",{name:stateName,jobs:knownJobs,backups:ownedBackups,cache:cacheID,tag:createdTag});
  if(originalDigest)assert.equal(sql("SELECT md5(coalesce(json_agg(t ORDER BY key)::text,''))FROM futo_backups_config t;"),originalDigest);
  for(const t of['futo_backups_jobs','futo_backups_repositories','futo_backups_backends','futo_backups_schedule','asset'])assert.equal(sql('SELECT count(*)FROM '+t+';'),'0');
  cleanup={remainingFixtures:0,originalConfigurationRestored:true,ownedFilesBackupsLogsAndCacheRemoved:true,continueMarkerRemoved:true};
 }catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 writeFileSync(resolve(output,'aliases.json'),JSON.stringify({ids:aliases,runID},null,2));writeFileSync(resolve(output,'proofs.json'),JSON.stringify(proofs,null,2));writeFileSync(resolve(output,'observations.json'),JSON.stringify({sqlTransientReads,ownedBackups},null,2));
 const stable=records.filter(r=>!r.label.startsWith('poll-')),summary={kind:'futo_real_restore_point_database_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,stableRequests:stable.length,stablePassed:stable.filter(r=>r.result==='passed').length,pollRequests:records.length-stable.length,assertionsPassed:!failure,failure,unknownOutcome,cleanup,evidence:output,scope:'Real tagged PostgreSQL snapshot restore, core runtime rebootstrap and positive ready status on exclusive synthetic stack; not full legacy/fault/bootstrap acceptance'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
