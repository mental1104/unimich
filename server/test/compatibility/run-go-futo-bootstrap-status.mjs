/** 在归属明确的空隔离栈中注入单条未知迁移账本，验证真实启动失败可观察及修复后的 ready；不使用真实图库。
 * 输入为绝对私有 state 路径。会重启该栈 API 两次；失败/未知结果保留夹具与账本恢复资料，不自动重复操作。
 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes} from 'node:crypto';
import {readFileSync,writeFileSync,mkdirSync,chmodSync} from 'node:fs';
import {resolve} from 'node:path';

const state=resolve(process.argv[2]??'');assert(process.argv[2]?.startsWith('/'));
const identity=JSON.parse(readFileSync(resolve(state,'identity.json'),'utf8'));
assert.equal(identity.project,'immich-contract-'+createHash('sha256').update(state).digest('hex').slice(0,10));
const apiName=identity.project+'-api-1',databaseName=identity.project+'-database-1';
/** inspect 只读取指定归属容器，调用方核对镜像/卷/网络后才允许重启或查询。 */
function inspect(name){return JSON.parse(execFileSync('docker',['inspect',name],{encoding:'utf8'}))[0];}
const api=inspect(apiName),database=inspect(databaseName);
for(const [container,image] of [[api,identity.api],[database,identity.postgres]]){assert.equal(container.Image,image);assert.equal(container.Config.Labels['com.docker.compose.project'],identity.project);assert(container.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));}
const network=api.NetworkSettings.Networks[identity.project+'_default'];assert(network?.IPAddress);assert(JSON.parse(execFileSync('docker',['network','inspect',network.NetworkID]))[0].Internal);
const runID='futobootstrap1970-'+Date.now()+'-'+randomBytes(3).toString('hex'),output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const name='9999999999999-synthetic1970-'+randomBytes(6).toString('hex');assert.match(name,/^9999999999999-synthetic1970-[a-f0-9]{12}$/);
const records=[];let failure,passed=false,owned=false,initialDigest,firstGeneration,secondGeneration;
/** sql 仅访问本栈数据库；不输出原配置值，账本操作严格限定本轮随机名称。 */
function sql(query){return execFileSync('docker',['exec','-i',databaseName,'psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:query,encoding:'utf8'}).trim();}
/** request 经真实 HTTP 验证响应；令牌仅保留内存，证据排除登录正文。 */
async function request(label,path,token,body){const c=inspect(apiName),ip=c.NetworkSettings.Networks[identity.project+'_default'].IPAddress;const response=await fetch('http://'+ip+':2283'+path,{method:body===undefined?'GET':'POST',headers:{...(token?{Authorization:'Bearer '+token}:{}),...(body?{'content-type':'application/json'}:{})},body:body===undefined?undefined:JSON.stringify(body),signal:AbortSignal.timeout(10000)});const value=await response.json();records.push({label,status:response.status,...(body===undefined?{response:value}:{})});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,body===undefined?200:201);return value;}
/** restart 同一归属 API 只执行一次重启；短轮询仅观察启动健康，不重复重启或受理写操作。 */
async function restart(label){const c=inspect(apiName);assert.equal(c.Image,identity.api);assert.equal(c.Config.Labels['com.docker.compose.project'],identity.project);execFileSync('docker',['restart','--time','10',apiName],{stdio:'pipe'});const end=Date.now()+60000;while(Date.now()<end){const current=inspect(apiName),ip=current.NetworkSettings.Networks[identity.project+'_default']?.IPAddress;if(ip){try{const r=await fetch('http://'+ip+':2283/api/server/ping',{signal:AbortSignal.timeout(1000)});if(r.ok){const v=await r.json();assert.deepEqual(v,{res:'pong'});return current.State.StartedAt;}}catch{}}await new Promise(r=>setTimeout(r,100));}throw Error(label+' startup observation timed out');}
const digestQuery="SELECT md5(coalesce(json_agg(t ORDER BY key)::text,''))FROM futo_backups_config t;";
try {
 for(const table of ['asset','futo_backups_jobs','futo_backups_schedule','futo_backups_backends','futo_backups_repositories'])assert.equal(sql('SELECT count(*)FROM '+table+';'),'0');
 initialDigest=sql(digestQuery);assert.equal(sql('SELECT count(*)FROM futo_backups_kysely_migrations;'),'4');
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));
 let token=(await request('login-before','/api/auth/login',undefined,credentials)).accessToken;
 assert.equal((await request('ready-before','/api/futo-backups/onboarding',token)).status,'ready');
 writeFileSync(resolve(output,'intent.json'),JSON.stringify({project:identity.project,apiImage:identity.api,ownedMigration:name,initialDigest}),{mode:0o600});
 sql(`INSERT INTO futo_backups_kysely_migrations(name,timestamp)VALUES('${name}','1970-01-01T00:00:00.000Z');`);owned=true;
 firstGeneration=await restart('failed');assert.notEqual(firstGeneration,api.State.StartedAt);
 token=(await request('login-failed-bootstrap','/api/auth/login',undefined,credentials)).accessToken;
 const failed=await request('failed-bootstrap-status','/api/futo-backups/onboarding',token);assert.equal(failed.status,'error');assert.equal(typeof failed.error,'string');assert(failed.error.length>0);assert.equal(failed.hasTelemetry,'none');for(const field of ['hasBackend','hasBackup','hasSchedule','hasOnboardedKey','hasSkippedExtraConfig','requiresAuthentication','isAuthenticated'])assert.equal(failed[field],false);assert(!('restoreJobId' in failed));assert.equal(sql(digestQuery),initialDigest);
 sql(`DELETE FROM futo_backups_kysely_migrations WHERE name='${name}';`);owned=false;
 secondGeneration=await restart('recovered');assert.notEqual(secondGeneration,firstGeneration);
 token=(await request('login-recovered','/api/auth/login',undefined,credentials)).accessToken;
 const recovered=await request('recovered-bootstrap-status','/api/futo-backups/onboarding',token);assert.equal(recovered.status,'ready');assert(!('error' in recovered));assert.equal(sql(digestQuery),initialDigest);assert.equal(sql('SELECT count(*)FROM futo_backups_jobs;'),'0');assert.equal(sql('SELECT count(*)FROM futo_backups_kysely_migrations;'),'4');passed=true;
}catch(error){failure={message:error.message,stack:error.stack};}
finally {
 const fd=resolve(output,'api.log');try{writeFileSync(fd,execFileSync('docker',['logs',apiName],{encoding:'utf8',stdio:['ignore','pipe','pipe']}),{mode:0o600});}catch{}
 const summary={kind:'futo_actual_bootstrap_status',runID,apiImage:identity.api,assertionsPassed:passed&&!failure,requests:records.length,failedBootstrapObserved:passed,mainAPIUsableAfterBootstrapFailure:passed,readyAfterLedgerRepair:passed,configurationUnchanged:passed,cleanup:{ownedMigrationRetained:owned,noJobsCreated:passed},failure,evidence:output,scope:'Actual cold startup failure/recovery only; no SQLite import or in-flight restore failure parity claim'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(!summary.assertionsPassed)process.exitCode=1;
}
