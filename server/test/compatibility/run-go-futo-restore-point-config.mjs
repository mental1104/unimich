/** 验证原恢复点配置合并、过滤、模式、符号链接和缺失源拒绝；只接受专属合成栈，不代表数据库恢复验收。 */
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
const runID=`futocfg1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

import {hkdfSync} from 'node:crypto';
const root='/data/'+runID,rp='/api/futo-backups/repository',jp='/api/futo-backups/jobs',jobs=[],aliases={},proofs=[];
const stateNames=[runID+'-settings.json',runID+'-nested',runID+'.sqlite3',runID+'-skip.sqlite3',runID+'-upper.SQLITE3',runID+'-link',runID+'-keep.txt'];
let owned=false,backendID,repositoryID,remoteID,cacheID;
/** files 仅在已核验的所属 worker 中处理本轮新合成根，秘密只经 stdin 传入。 */
function files(script,input){return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',script,root],{input:input===undefined?undefined:JSON.stringify(input),encoding:'utf8'}));}
/** until 等待实际 HTTP/数据库终态，超时不自动重启、重试未知写入或清理活动任务。 */
async function until(read,check,label){const end=Date.now()+90000;while(Date.now()<end){const v=await read();if(check(v))return v;await new Promise(r=>setTimeout(r,80));}throw Error(label+' timed out');}
/** password 独立按原远端 ID 派生密钥，仅传给工具环境，不保存或输出。 */
function password(){const key=JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='encryption-key';")).key;return Buffer.from(hkdfSync('sha256',Buffer.from(key,'hex'),Buffer.alloc(32),Buffer.from('repository-'+remoteID),32)).toString('hex');}
/** idle 对指定远端/本地 repository 实际读取公开任务，保留全部轮询响应。 */
async function idle(id,label){return until(async()=>{const r=await request('poll-'+label,'GET',jp+'?repositoryId='+id,200,undefined,adminToken);return r.body.jobs;},v=>v.length>0&&v.every(j=>!['queued','running'].includes(j.status)),label);}
try{
 for(const t of['futo_backups_jobs','futo_backups_repositories','futo_backups_backends','futo_backups_schedule'])assert.equal(sql('SELECT count(*)FROM '+t+';'),'0');
 assert.equal(sql("SELECT count(*)FROM futo_backups_config WHERE key='restore-awaiting-continue';"),'0');
 assert.equal(files("console.log(JSON.stringify(require('fs').existsSync(process.argv[1])));"),false);
 files("const fs=require('fs'),r=process.argv[1];fs.mkdirSync(r);fs.mkdirSync(r+'/source');fs.mkdirSync(r+'/store');for(const[n,t]of[['a1970.txt','Synthetic point 1970'],['b1970.txt','Synthetic second 1970']]){fs.writeFileSync(r+'/source/'+n,t);fs.utimesSync(r+'/source/'+n,86400,86400);}console.log('true');");owned=true;
 // 只在本轮独有名字下建立配置文件和既有目标，不读取/改写任何已有安装文件。
 const setup=files("const fs=require('fs'),p=require('path'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8')),base='/data/backups/yucca',src=r+'/state1970';for(const n of v.names)if(fs.existsSync(base+'/'+n))throw Error('Owned target collision');fs.mkdirSync(src);fs.writeFileSync(src+'/'+v.names[0],'Synthetic config 1970');fs.chmodSync(src+'/'+v.names[0],416);fs.mkdirSync(src+'/'+v.names[1]);fs.chmodSync(src+'/'+v.names[1],457);fs.writeFileSync(src+'/'+v.names[1]+'/nested1970.txt','Nested config 1970');fs.writeFileSync(src+'/'+v.names[2],'Ignore SQLite 1970');fs.mkdirSync(src+'/'+v.names[3]);fs.writeFileSync(src+'/'+v.names[3]+'/ignored1970.txt','Ignored directory 1970');fs.writeFileSync(src+'/'+v.names[4],'Uppercase copied 1970');fs.symlinkSync(v.names[0],src+'/'+v.names[5]);fs.writeFileSync(base+'/'+v.names[0],'Old target 1970');fs.chmodSync(base+'/'+v.names[0],384);fs.writeFileSync(base+'/'+v.names[2],'Existing SQLite stays 1970');fs.writeFileSync(base+'/'+v.names[6],'Extra target stays 1970');function stamp(d){for(const e of fs.readdirSync(d,{withFileTypes:true})){const f=p.join(d,e.name);if(e.isDirectory())stamp(f);if(!e.isSymbolicLink())fs.utimesSync(f,86400,86400);}}stamp(src);console.log(JSON.stringify({stateMode:fs.statSync(base).mode&4095}));",{names:stateNames});

 adminToken=(await request('administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 backendID=(await request('create-backend','POST','/api/futo-backups/backend/local',201,{path:root+'/store'},adminToken)).body.backend.id;aliases[backendID]='<backend>';
 repositoryID=(await request('create-repository','POST',rp+'?backend='+backendID,201,{name:runID,worm:false,paths:[root+'/source',root+'/state1970'],retentionPolicy:null},adminToken)).body.repository.id;aliases[repositoryID]='<repository>';
 remoteID=sql('SELECT "remoteId" FROM futo_backups_repositories WHERE id='+uuid(repositoryID)+';');aliases[remoteID]='<remote>';
 cacheID=files("const fs=require('fs'),cp=require('child_process'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));const o=cp.spawnSync('restic',['--no-cache','cat','config'],{env:{...process.env,RESTIC_PASSWORD:v.password,RESTIC_REPOSITORY:r+'/store/'+v.remote},encoding:'utf8'});if(o.status!==0)throw Error('Independent config failed');console.log(JSON.stringify(JSON.parse(o.stdout).id));",{password:password(),remote:remoteID});assert.match(cacheID,/^[0-9a-f]{64}$/);
 const backup=(await request('create-backup','POST',rp+'/'+repositoryID,201,undefined,adminToken)).body.jobId;jobs.push(backup);aliases[backup]='<backup>';
 const completed=await idle(repositoryID,'backup');for(const j of completed){if(j.name==='repository-sync-metrics'){jobs.push(j.id);aliases[j.id]='<metrics>';}}const b=(await request('backup-done','GET',jp+'/'+backup,200,undefined,adminToken)).body;assert.equal(b.status,'complete');
 const snapshot=b.outcome.summary.snapshotId;aliases[snapshot]='<snapshot>';
 const expected=files("const fs=require('fs'),cp=require('child_process'),c=require('crypto'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));const o=cp.spawnSync('restic',['--no-cache','restore',v.snapshot,'--target',r+'/independent'],{env:{...process.env,RESTIC_PASSWORD:v.password,RESTIC_REPOSITORY:r+'/store/'+v.remote},encoding:'utf8'});if(o.status!==0)throw Error('Independent restore failed');const hashes={};for(const n of['a1970.txt','b1970.txt']){const original=fs.readFileSync(r+'/source/'+n),restored=fs.readFileSync(r+'/independent'+r+'/source/'+n);if(!original.equals(restored))throw Error('Independent bytes mismatch');hashes[n]=c.createHash('sha256').update(restored).digest('hex');}console.log(JSON.stringify(hashes));",{password:password(),remote:remoteID,snapshot});
 const url=rp+'/'+remoteID+'/snapshots/'+snapshot+'/restore-from-point?backend='+backendID;
 await request('point-anonymous','POST',url,401,{});
 for(const[label,body]of[['invalid-config',{yuccaConfig:null}],['invalid-include',{include:null}],['invalid-both',{yuccaConfig:1,include:[1,null]}],['array-body',[]],['null-body',null]])await request(label,'POST',url,400,body,adminToken);
 assert.equal(sql("SELECT count(*)FROM futo_backups_jobs WHERE name='repository-restore-from-point';"),'0');
 for(const status of['queued','running']){
  const id=randomUUID();sql("INSERT INTO futo_backups_jobs(id,name,data,\"repositoryId\",status,\"logFilePath\")VALUES("+uuid(id)+",'repository-restore-from-point','{}','unrelated1970','"+status+"','logs/jobs/"+id+".jsonl');");
  await request('global-active-'+status,'POST',url,400,{},adminToken);assert.equal(sql("SELECT status FROM futo_backups_jobs WHERE id="+uuid(id)+';'),status);assert.equal(sql("SELECT count(*)FROM futo_backups_jobs WHERE name='repository-restore-from-point';"),'1');sql('DELETE FROM futo_backups_jobs WHERE id='+uuid(id)+';');
 }
 for(const mode of['initial','repeat']){
  if(mode==='repeat')files("const fs=require('fs'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));fs.chmodSync('/data/backups/yucca/'+v.name,448);console.log('true');",{name:stateNames[1]});
  const options={include:[root+'/source'],yuccaConfig:root+'/state1970'};
  const id=(await request('config-'+mode,'POST',url,201,options,adminToken)).body.jobId;jobs.push(id);aliases[id]='<config:'+mode+'>';await idle(remoteID,'config-'+mode);
  const value=(await request('config-done-'+mode,'GET',jp+'/'+id,200,undefined,adminToken)).body;assert.equal(value.status,'complete');assert.deepEqual(value.outcome.errors,[]);assert.equal(value.outcome.summary.type,'restore');
  const proof=files("const fs=require('fs'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8')),base='/data/backups/yucca';if(fs.readFileSync(base+'/'+v.names[0],'utf8')!=='Synthetic config 1970')throw Error('Config overwrite mismatch');if(fs.readFileSync(base+'/'+v.names[1]+'/nested1970.txt','utf8')!=='Nested config 1970')throw Error('Nested config mismatch');if(fs.readFileSync(base+'/'+v.names[2],'utf8')!=='Existing SQLite stays 1970')throw Error('SQLite overwritten');if(fs.existsSync(base+'/'+v.names[3]))throw Error('SQLite directory was copied');if(fs.readFileSync(base+'/'+v.names[4],'utf8')!=='Uppercase copied 1970')throw Error('Case-sensitive filter mismatch');if(fs.readFileSync(base+'/'+v.names[6],'utf8')!=='Extra target stays 1970')throw Error('Extra target deleted');console.log(JSON.stringify({mode:v.mode,stateMode:fs.statSync(base).mode&4095,fileMode:fs.statSync(base+'/'+v.names[0]).mode&4095,nestedMode:fs.statSync(base+'/'+v.names[1]).mode&4095,link:fs.readlinkSync(base+'/'+v.names[5]),sqlitePreserved:true,sqliteDirectorySkipped:true,uppercaseCopied:true,extraTargetPreserved:true}));",{names:stateNames,mode});
  assert.equal(proof.stateMode,setup.stateMode);assert.equal(proof.fileMode,0o640);assert.equal(proof.nestedMode,mode==='initial'?0o711:0o700);assert(proof.link.endsWith(root+'/state1970/'+stateNames[0]));const temporary=proof.link.match(/^\/tmp\/yucca[A-Za-z0-9]+/);assert(temporary);aliases[temporary[0]]='<temp:'+mode+'>';
  const tempListing=(await request('config-staged-'+mode,'GET','/api/futo-backups/fs?path='+encodeURIComponent(proof.link.slice(0,proof.link.lastIndexOf('/'))),200,undefined,adminToken)).body;assert(tempListing.items.some(n=>n.path.endsWith('/'+stateNames[0])));assert(tempListing.items.some(n=>n.path.endsWith('/'+stateNames[2])));proofs.push(proof);
  assert.deepEqual(JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='restore-awaiting-continue';")),{isAwaiting:true,databaseRestored:false});assert.deepEqual((await request('config-continue-'+mode,'POST','/api/futo-backups/onboarding/restore/continue',201,undefined,adminToken)).body,{databaseRestored:false});assert.equal(sql("SELECT count(*)FROM futo_backups_config WHERE key='restore-awaiting-continue';"),'0');
 }
 const bad=(await request('config-missing','POST',url,201,{include:[root+'/source'],yuccaConfig:root+'/missing1970'},adminToken)).body.jobId;jobs.push(bad);aliases[bad]='<config:missing>';await idle(remoteID,'config-missing');const rejected=(await request('config-missing-done','GET',jp+'/'+bad,200,undefined,adminToken)).body;assert.equal(rejected.status,'failed');assert(rejected.outcome.errors.length>0);const failureText=JSON.stringify(rejected.outcome.errors);assert(failureText.includes('ENOENT')&&failureText.includes('lstat')&&failureText.includes('/missing1970'));const badTemporary=failureText.match(/\/tmp\/yucca[A-Za-z0-9]+/);assert(badTemporary);aliases[badTemporary[0]]='<temp:missing>';assert.equal(sql("SELECT count(*)FROM futo_backups_config WHERE key='restore-awaiting-continue';"),'0');assert.equal(sql("SELECT count(*)FROM futo_backups_jobs WHERE name='repository-sync-metrics';"),'1');

}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{
  if(unknownOutcome)throw Error('Unknown operation outcome; owned fixtures retained');
  for(const id of jobs)assert.equal(sql('SELECT count(*)FROM futo_backups_jobs WHERE id='+uuid(id)+" AND status IN('queued','running');"),'0');
  if(jobs.length)sql('DELETE FROM futo_backups_jobs WHERE id IN('+jobs.map(uuid).join(',')+');');
  if(repositoryID)sql('DELETE FROM futo_backups_repositories WHERE id='+uuid(repositoryID)+';');
  if(backendID)sql('DELETE FROM futo_backups_backends WHERE id='+uuid(backendID)+';');
  if(owned)files("const fs=require('fs'),r=process.argv[1],names=JSON.parse(fs.readFileSync(0,'utf8'));for(const n of names){if(!n.startsWith(r.split('/').at(-1)))throw Error('Invalid owned state name');fs.rmSync('/data/backups/yucca/'+n,{recursive:true,force:true});}console.log('true');",stateNames);
  if(owned)sql("DELETE FROM futo_backups_config WHERE key='restore-awaiting-continue';");
  if(owned)assert(files("const fs=require('fs'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));if(!r.startsWith('/data/futocfg1970-'))throw Error('Owned root required');fs.rmSync(r,{recursive:true,force:true});for(const id of v.jobs){if(!/^[0-9a-f-]{36}$/.test(id))throw Error('Invalid job');fs.rmSync('/data/backups/yucca/logs/jobs/'+id+'.jsonl',{force:true});}if(v.cache){if(!/^[0-9a-f]{64}$/.test(v.cache))throw Error('Invalid cache');fs.rmSync('/data/restic-cache/'+v.cache,{recursive:true,force:true});}console.log(JSON.stringify(!fs.existsSync(r)));",{jobs,cache:cacheID}));
  for(const t of['futo_backups_jobs','futo_backups_repositories','futo_backups_backends'])assert.equal(sql('SELECT count(*)FROM '+t+';'),'0');
  cleanup={remainingFixtures:0,ownedFilesLogsAndCacheRemoved:true,continueMarkerRemoved:true,ownedStateEntriesRemoved:true,temporaryDirectoriesRetainedAsOriginal:true};
 }catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 writeFileSync(resolve(output,'aliases.json'),JSON.stringify({ids:aliases,runID},null,2));writeFileSync(resolve(output,'proofs.json'),JSON.stringify(proofs,null,2));
 const stable=records.filter(r=>!r.label.startsWith('poll-')),summary={kind:'futo_restore_point_configuration_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,stableRequests:stable.length,stablePassed:stable.filter(r=>r.result==='passed').length,pollRequests:records.length-stable.length,assertionsPassed:!failure,failure,unknownOutcome,cleanup,evidence:output,scope:'Real configuration merge/filter/modes/links and missing-source rejection; database hook and rebootstrap remain unaccepted'};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}

/** 验证 value 是本轮可安全用于精确 SQL 清理的 UUID，返回单引号包裹的 SQL UUID 常量。 */
function uuid(value){assert.match(value,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);return `'${value}'`;}
