/** 验证主API受控HTTPS拓扑、pack选项与未知代码拒绝，只操作合成仓库；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync,spawn} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';

// 可选20跳专项复用相同真实备份/恢复闭环，默认原两跳场景保持不变。
const flags=process.argv.slice(3);assert(new Set(flags).size===flags.length&&flags.every(v=>['--redirects=20','--encoding=stacked'].includes(v)),'Invalid topology mode');
const redirectCount=flags.includes('--redirects=20')?20:0,encodingMode=flags.includes('--encoding=stacked')?'stacked':'';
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
const runID=`futotopology1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
import {hkdfSync}from'node:crypto';import {rmSync}from'node:fs';
const root='/data/'+runID,fixture=output+'/provider',providerName=identity.project+'-'+runID,composeFile=state+'/compose.json',originalText=readFileSync(composeFile,'utf8'),originalCompose=JSON.parse(originalText),jobIDs=new Set(),proofs=[],observed=[],aliases={};
const peers=Object.fromEntries(['worker','database','redis'].map(role=>[role,JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0]]));
let providerStarted=false,configured=false,owned=false,backendID,repositoryID,remoteID,cacheID,stage='setup';
writeFileSync(output+'/original-compose.json',originalText,{mode:0o600});assert.equal(originalCompose.name,identity.project);
/** files 只处理本轮固定目录和stdin输入，不打印凭据、证书或文件原字节。 */
function files(script,input){return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',script,root],{input:input===undefined?undefined:JSON.stringify(input),encoding:'utf8'}));}
/** until 只观察真实状态，超时失败，不重放业务动作。 */
async function until(read,check,label,timeout=90000){const end=Date.now()+timeout;while(Date.now()<end){const value=await read();if(check(value))return value;await new Promise(r=>setTimeout(r,80));}throw Error(label+' timed out');}
/** configure 仅重建所属API，trusted仅设置NODE_EXTRA_CA_CERTS，故意不使用SSL_CERT_FILE替代信任路径。 */
async function configure(trusted,restore=false){
 const next=structuredClone(originalCompose);if(!restore){delete next.services.api.environment.SSL_CERT_FILE;if(trusted)next.services.api.environment.NODE_EXTRA_CA_CERTS=root+'/ca.pem';else delete next.services.api.environment.NODE_EXTRA_CA_CERTS;}
 writeFileSync(composeFile,restore?originalText:JSON.stringify(next,null,2),{mode:0o600});configured=true;execFileSync('docker',['compose','-p',identity.project,'-f',composeFile,'up','-d','--no-deps','--force-recreate','api'],{stdio:'pipe'});
 await until(async()=>{const c=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(c.Image,identity.api);base='http://'+c.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';try{return(await fetch(base+'/api/server/ping',{signal:AbortSignal.timeout(1000)})).status;}catch{return 0;}},v=>v===200,'API readiness',60000);
 for(const[role,before]of Object.entries(peers)){const c=JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0];assert.equal(c.Id,before.Id);assert.equal(c.State.StartedAt,before.State.StartedAt);}
}
/** password 仅在内存依原远端ID派生仓库密钥，绝不保存或置入argv。 */
function password(){const master=JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='encryption-key';")).key;return Buffer.from(hkdfSync('sha256',Buffer.from(master,'hex'),Buffer.alloc(32),Buffer.from('repository-'+remoteID),32)).toString('hex');}
/** tool 在独立原worker打开真实本地仓库，返回公开JSON，失败不输出命令环境或stderr。 */
function tool(args){return files(`const fs=require('fs'),cp=require('child_process'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));const out=cp.spawnSync('restic',['--no-cache',...v.args],{env:{PATH:process.env.PATH,HOME:process.env.HOME??'',RESTIC_PASSWORD:v.password,RESTIC_REPOSITORY:r+'/store/'+v.remote},encoding:'utf8',timeout:30000});if(out.status!==0)throw Error('Independent Restic failed');let result;try{result=JSON.parse(out.stdout)}catch{result=JSON.parse(out.stdout.trim().split(String.fromCharCode(10)).at(-1))}console.log(JSON.stringify(result));`,{args,password:password(),remote:remoteID});}
/** observe 从所属API进程表中只提取实际Restic命令与pack选项；原argv/环境不保存。 */
function observe(){const lines=execFileSync('docker',['top',identity.project+'-api-1','-eo','pid,args'],{encoding:'utf8'}).trim().split('\n').slice(1);for(const line of lines){const args=line.trim().split(/\s+/);if(args[1]?.split('/').at(-1)!=='restic')continue;const command=args.find(v=>['backup','prune'].includes(v));if(!command)continue;const index=args.indexOf('--pack-size'),equal=args.find(v=>v.startsWith('--pack-size=')),pack=index>=0?Number(args[index+1]):equal?Number(equal.split('=')[1]):null;if(!observed.some(v=>v.pid===args[0]))observed.push({stage,pid:args[0],command,pack});}}
/** pollIdle 通过公开任务列表等待终态并采样真实进程参数；轮询数单列，不当作额外场景。 */
async function pollIdle(label){return until(async()=>{observe();const jobs=(await request('poll-'+label,'GET','/api/futo-backups/jobs?repositoryId='+repositoryID,200,undefined,adminToken)).body.jobs;for(const j of jobs)jobIDs.add(j.id);return jobs;},jobs=>jobs.length>0&&jobs.every(j=>!['queued','running'].includes(j.status)),'job completion');}
/** placement 只更新本轮仓库放置夹具，不替换HTTP成功证据；代码来自固定测试表。 */
function placement(site,cluster){const literal=value=>value===null?'NULL':"'"+value+"'";sql(`UPDATE futo_backups_repositories SET "siteCode"=${literal(site)},"storageClusterCode"=${literal(cluster)} WHERE id=${uuid(repositoryID)};`);}
try{
 for(const table of['futo_backups_jobs','futo_backups_repositories','futo_backups_backends'])assert.equal(sql('SELECT count(*)FROM '+table+';'),'0');assert.equal(sql("SELECT count(*)FROM futo_backups_config WHERE key='restic-o-rest-connections';"),'0');
 assert.equal(files("console.log(JSON.stringify(require('fs').existsSync(process.argv[1])));"),false);owned=true;files("const f=require('fs'),r=process.argv[1];f.mkdirSync(r,{mode:0o700});f.mkdirSync(r+'/store');f.mkdirSync(r+'/source');console.log('true');");
 mkdirSync(fixture+'/private',{recursive:true});mkdirSync(fixture+'/out');writeFileSync(fixture+'/server.mjs',readFileSync(repository+'/server/test/compatibility/fixtures/futo-topology-provider.mjs'));
 const topology={api_root:'https://meta.futo.cloud/api',config:{connections_math:'2',restic_pack_size_mib:4},default_site:'site1970',sites:[{code:'site1970',display_name:'Site 1970',description:'',rest_url:'https://meta.futo.cloud',default_cluster:'cluster1970',site_config:{connections_math:'3',restic_pack_size_mib:8},clusters:[{code:'cluster1970',display_name:'Cluster 1970',cluster_config:{connections_math:'4',restic_pack_size_mib:16}}]}]};writeFileSync(fixture+'/topology.json',JSON.stringify(topology));writeFileSync(fixture+'/redirects.json',JSON.stringify(redirectCount));writeFileSync(fixture+'/encoding.json',JSON.stringify(encodingMode));
 execFileSync('/bin/openssl',['req','-x509','-newkey','rsa:2048','-nodes','-keyout',fixture+'/private/key.pem','-out',fixture+'/private/cert.pem','-subj','/CN=meta.futo.cloud','-addext','subjectAltName=DNS:meta.futo.cloud','-days','1'],{stdio:'pipe'});files("const fs=require('fs'),v=JSON.parse(fs.readFileSync(0,'utf8'));fs.writeFileSync(process.argv[1]+'/ca.pem',v.cert,{mode:0o600});console.log('true');",{cert:readFileSync(fixture+'/private/cert.pem','utf8')});
 execFileSync('docker',['run','-d','--name',providerName,'--label','unimich.fixture='+runID,'--network',identity.project+'_default','--network-alias','meta.futo.cloud','--entrypoint','node','--read-only','--no-healthcheck','--memory','256m','--cpu-shares','256','--tmpfs','/data:rw,nosuid,nodev,size=16m','--tmpfs','/tmp:rw,nosuid,nodev,size=16m','-v',fixture+':/fixture:ro','-v',fixture+'/out:/observations:rw',identity.worker,'/fixture/server.mjs','/fixture'],{stdio:'pipe'});providerStarted=true;await until(()=>existsSync(fixture+'/out/ready.json'),v=>v,'HTTPS fixture readiness',10000);
 await configure(false);adminToken=(await request('untrusted-login','POST','/api/auth/login',201,JSON.parse(readFileSync(state+'/admin.json','utf8')))).body.accessToken;const untrusted=(await request('untrusted-config','GET','/api/futo-backups/config',200,undefined,adminToken)).body;assert.equal(untrusted.connections.placements[0].source,'cores');await until(()=>JSON.parse(readFileSync(fixture+'/out/tls-errors.json')).length,v=>v>0,'Provider TLS rejection receipt',10000);assert.equal(JSON.parse(readFileSync(fixture+'/out/requests.json')).length,0);
 await configure(true);adminToken=(await request('trusted-login','POST','/api/auth/login',201,JSON.parse(readFileSync(state+'/admin.json','utf8')))).body.accessToken;const trusted=(await request('trusted-config','GET','/api/futo-backups/config',200,undefined,adminToken)).body;assert.equal(trusted.connections.placements[0].source,'well-known');assert.equal(trusted.connections.placements[0].automatic,2);
 backendID=(await request('create-local-backend','POST','/api/futo-backups/backend/local',201,{path:root+'/store'},adminToken)).body.backend.id;aliases[backendID]='<backend>';repositoryID=(await request('create-local-repository','POST','/api/futo-backups/repository?backend='+backendID,201,{name:runID,worm:false,paths:[root+'/source'],retentionPolicy:null},adminToken)).body.repository.id;aliases[repositoryID]='<repository>';remoteID=sql(`SELECT "remoteId" FROM futo_backups_repositories WHERE id=${uuid(repositoryID)};`);aliases[remoteID]='<remote>';cacheID=tool(['cat','config']).id;
 for(const[index,test]of[{site:null,cluster:null,pack:4,connections:2},{site:'site1970',cluster:null,pack:8,connections:3},{site:'site1970',cluster:'cluster1970',pack:16,connections:4}].entries()){
  stage='backup-'+(index+1);placement(test.site,test.cluster);const expected=files(`const fs=require('fs'),c=require('crypto'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8')),cipher=c.createCipheriv('aes-256-ctr',Buffer.alloc(32,v.stage),Buffer.alloc(16)),bytes=cipher.update(Buffer.alloc(32*1024*1024));fs.writeFileSync(r+'/source/synthetic1970.bin',bytes);fs.utimesSync(r+'/source/synthetic1970.bin',v.stage*86400,v.stage*86400);fs.utimesSync(r+'/source',86400,86400);console.log(JSON.stringify({bytes:bytes.length,sha256:c.createHash('sha256').update(bytes).digest('hex')}));`,{stage:index+1});
  const config=(await request('config-'+stage,'GET','/api/futo-backups/config',200,undefined,adminToken)).body;assert.equal(config.connections.placements[0].automatic,test.connections);assert.equal(config.connections.placements[0].source,'well-known');
  const id=(await request('start-'+stage,'POST','/api/futo-backups/repository/'+repositoryID,201,undefined,adminToken)).body.jobId;jobIDs.add(id);aliases[id]='<backup:'+(index+1)+'>';await pollIdle(stage);const job=(await request('complete-'+stage,'GET','/api/futo-backups/jobs/'+id,200,undefined,adminToken)).body;assert.equal(job.status,'complete');assert.deepEqual(job.outcome.errors,[]);assert(observed.some(v=>v.stage===stage&&v.command==='backup'&&v.pack===test.pack),'Actual API Restic pack option not observed');
  const snapshot=job.outcome.summary.snapshotId;aliases[snapshot]='<snapshot:'+(index+1)+'>';tool(['restore',snapshot,'--target',root+'/restored-'+(index+1),'--json']);const restored=files(`const fs=require('fs'),c=require('crypto'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8')),b=fs.readFileSync(r+'/restored-'+v.stage+r+'/source/synthetic1970.bin');console.log(JSON.stringify({bytes:b.length,sha256:c.createHash('sha256').update(b).digest('hex')}));`,{stage:index+1});assert.deepEqual(restored,expected);const stats=tool(['stats','--json','--mode','raw-data']);assert.equal(Number(sql(`SELECT "sizeBytes" FROM futo_backups_local_metrics WHERE "repositoryId"=${uuid(repositoryID)};`)),stats.total_size);proofs.push({stage,pack:test.pack,connections:test.connections,expected,restored,rawRepositorySize:stats.total_size,actualPackArgObserved:true});
 }
 for(const[index,test]of[{site:'absent1970',cluster:null,error:"Unknown site 'absent1970'"},{site:'site1970',cluster:'absent1970',error:"Unknown cluster 'absent1970' for site 'site1970'"},{site:null,cluster:'cluster1970',error:"Cluster 'cluster1970' was provided without a site"}].entries()){
  stage='unknown-'+(index+1);placement(test.site,test.cluster);await request(stage+'-snapshots','GET','/api/futo-backups/repository/'+repositoryID+'/snapshots',500,undefined,adminToken);const id=(await request(stage+'-backup','POST','/api/futo-backups/repository/'+repositoryID,201,undefined,adminToken)).body.jobId;jobIDs.add(id);aliases[id]='<'+stage+'>';await pollIdle(stage);const job=(await request(stage+'-complete','GET','/api/futo-backups/jobs/'+id,200,undefined,adminToken)).body;assert.equal(job.status,'failed');assert(job.outcome.errors.some(error=>error.includes(test.error)));assert.equal(tool(['snapshots','--json','--no-lock']).length,3);assert(!observed.some(v=>v.stage===stage&&v.command==='backup'));
 }
 placement(null,null);await request('retention-policy','PATCH','/api/futo-backups/repository/'+repositoryID,200,{retentionPolicy:{keepLast:1}},adminToken);stage='prune';const prune=(await request('start-prune','POST','/api/futo-backups/repository/'+repositoryID+'/snapshots/prune',201,undefined,adminToken)).body.jobId;jobIDs.add(prune);aliases[prune]='<prune>';await pollIdle(stage);const pruned=(await request('complete-prune','GET','/api/futo-backups/jobs/'+prune,200,undefined,adminToken)).body;assert.equal(pruned.status,'complete');assert.deepEqual(pruned.outcome.errors,[]);assert.equal(tool(['snapshots','--json','--no-lock']).length,1);
 const calls=JSON.parse(readFileSync(fixture+'/out/requests.json'));if(encodingMode)assert(calls.every(v=>v.acceptEncoding==='br, gzip, deflate'));assert.equal(calls.length,2+2*redirectCount);assert(calls.every(v=>v.credentialHeadersAbsent));assert.deepEqual(calls.map(v=>v.path),['/.well-known/yucca.json',...Array.from({length:redirectCount},(_,i)=>'/redirect/pointer/'+(i+1)),'/topology.json',...Array.from({length:redirectCount},(_,i)=>'/redirect/metadata/'+(i+1))]);
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{if(unknownOutcome)throw Error('Unknown transport outcome requires reconciliation');if(repositoryID){await until(()=>sql(`SELECT count(*)FROM futo_backups_jobs WHERE "repositoryId"=${uuid(repositoryID)}AND status IN('queued','running');`),v=>v==='0','owned jobs terminal');jobIDs.clear();for(const id of JSON.parse(sql(`SELECT coalesce(json_agg(id),'[]')FROM futo_backups_jobs WHERE "repositoryId"=${uuid(repositoryID)};`)))jobIDs.add(id);sql(`DELETE FROM futo_backups_jobs WHERE "repositoryId"=${uuid(repositoryID)};DELETE FROM futo_backups_repositories WHERE id=${uuid(repositoryID)};`);}if(backendID)sql(`DELETE FROM futo_backups_backends WHERE id=${uuid(backendID)};`);if(configured){await configure(false,true);assert(readFileSync(composeFile,'utf8')===originalText,'Original Compose bytes not restored');}if(owned)files(`const fs=require('fs'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));if(!r.startsWith('/data/futotopology1970-'))throw Error('Invalid owned root');fs.rmSync(r,{recursive:true,force:true});if(v.cache){if(!/^[a-f0-9]{64}$/.test(v.cache))throw Error('Invalid cache');fs.rmSync('/data/restic-cache/'+v.cache,{recursive:true,force:true});}for(const id of v.jobs){if(!/^[a-f0-9-]{36}$/.test(id))throw Error('Invalid job');fs.rmSync('/data/backups/yucca/logs/jobs/'+id+'.jsonl',{force:true});}console.log('true');`,{cache:cacheID,jobs:[...jobIDs]});cleanup={rowsRemoved:true,originalComposeRestored:true,ownedRootRemoved:true,ownedCacheRemoved:!!cacheID,jobLogsRemoved:jobIDs.size,peersUnchanged:true};}catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 try{if(providerStarted){const c=JSON.parse(execFileSync('docker',['inspect',providerName]))[0];assert.equal(c.Config.Labels['unimich.fixture'],runID);assert.equal(c.Image,identity.worker);execFileSync('docker',['stop','--time','5',providerName],{stdio:'pipe'});assert(existsSync(fixture+'/out/stopped.json'));execFileSync('docker',['rm',providerName],{stdio:'pipe'});cleanup.providerRemoved=true;}rmSync(fixture+'/private',{recursive:true,force:true});cleanup.privateTLSFilesRemoved=true;}catch(error){failure??={message:error.message,stack:error.stack};cleanup.providerError=error.message;}
 writeFileSync(output+'/proofs.json',JSON.stringify(proofs,null,2));writeFileSync(output+'/observed-commands.json',JSON.stringify(observed.map(({pid,...value})=>value),null,2));writeFileSync(output+'/aliases.json',JSON.stringify({runID,redirectCount,encodingMode,ids:aliases,cacheID,jobs:[...jobIDs],providerName},null,2));const stable=records.filter(v=>!v.label.startsWith('poll-')),summary={kind:'futo_main_api_https_topology',apiImage:identity.api,runID,requests:records.length,stableRequests:stable.length,pollRequests:records.length-stable.length,failed:records.filter(v=>v.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Main API HTTPS discovery with NODE_EXTRA_CA_CERTS only; actual global/site/cluster pack args, backups, independent restores, unknown topology and prune; isolated synthetic data only'};writeFileSync(output+'/summary.json',JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
