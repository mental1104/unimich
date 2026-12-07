/** 验证恢复探针不改已有 FUTO 目录登记；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync,spawnSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync,unlinkSync} from 'node:fs';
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
const runID='futoconfiguredprobe1970-'+Date.now()+'-'+randomBytes(3).toString('hex'),output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);const ids={backend:randomUUID(),repository:randomUUID(),schedule:randomUUID()},probeName=identity.project+'-readonly-'+runID;const envFile=resolve(output,'probe-private.env');let probeCreated=false,failure,summary;
/** sql 只在专属数据库中读/写明确的新 UUID 夹具，不输出配置或密钥值。 */
function sql(query){return execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:query,encoding:'utf8'}).trim();}
/** uuid 限定所有 SQL 清理目标为本轮随机 v4 身份。 */
function uuid(id){assert.match(id,/^[a-f0-9-]{36}$/);return `'${id}'`;}
/** snapshot 返回既有 FUTO 行摘要与精确合成路径，只保存不可反推随机密钥的整体指纹。 */
function snapshot(){return{configDigest:sql("SELECT md5(coalesce(json_agg(t ORDER BY key)::text,''))FROM futo_backups_config t;"),paths:JSON.parse(sql(`SELECT coalesce(json_agg(path),'[]')FROM futo_backups_repository_path WHERE "repositoryId"=${uuid(ids.repository)};`)),rows:sql('SELECT(SELECT count(*)FROM futo_backups_repositories),(SELECT count(*)FROM futo_backups_backends),(SELECT count(*)FROM futo_backups_jobs),(SELECT count(*)FROM futo_backups_schedule);')};}
try{
 assert.deepEqual(container.Config.Entrypoint,['/immich-api']);for(const table of ['futo_backups_repositories','futo_backups_backends','futo_backups_jobs','futo_backups_schedule','futo_backups_integrations_immich_config'])assert.equal(sql('SELECT count(*)FROM '+table+';'),'0');
 sql(`INSERT INTO futo_backups_backends(id,configuration)VALUES(${uuid(ids.backend)},'{"type":"local","path":"/data/probe-missing1970"}');INSERT INTO futo_backups_repositories(id,"remoteId","backendId",name)VALUES(${uuid(ids.repository)},'probe1970',${uuid(ids.backend)},'Probe 1970');INSERT INTO futo_backups_schedule(id,name,paused,cron)VALUES(${uuid(ids.schedule)},'Probe 1970',true,'0 0 * * *');INSERT INTO futo_backups_integrations_immich_config("repositoryId","scheduleId",configuration)VALUES(${uuid(ids.repository)},${uuid(ids.schedule)},'{"dataFolders":["upload"],"backupConfiguration":true,"libraries":[]}');INSERT INTO futo_backups_repository_path("repositoryId",path)VALUES(${uuid(ids.repository)},'/data/probe-stale1970');`);
 const before=snapshot();assert.deepEqual(before.paths,['/data/probe-stale1970']);assert(container.Config.Env.every(v=>!v.includes('\n')));writeFileSync(envFile,container.Config.Env.join('\n')+'\n',{mode:0o600});const args=['create','--name',probeName,'--label','com.docker.compose.project='+identity.project,'--network',identity.project+'_default','--env-file',envFile];for(const mount of container.Mounts)args.push('--mount','type=volume,source='+mount.Name+',target='+mount.Destination);args.push(identity.api,'--restore-health-check');execFileSync('docker',args,{stdio:'pipe'});probeCreated=true;const own=JSON.parse(execFileSync('docker',['inspect',probeName]))[0];assert.equal(own.Image,identity.api);assert.deepEqual(own.Config.Cmd,['--restore-health-check']);assert.equal(own.Config.Labels['com.docker.compose.project'],identity.project);assert(!own.HostConfig.PortBindings||!Object.keys(own.HostConfig.PortBindings).length);execFileSync('docker',['start',probeName],{stdio:'pipe'});
 const body=execFileSync('docker',['run','--rm','--label','com.docker.compose.project='+identity.project,'--network','container:'+probeName,'--entrypoint','curl',identity.worker,'--retry','30','--retry-connrefused','--retry-delay','1','--max-time','2','-fsS','http://127.0.0.1:33001/api/server/ping'],{encoding:'utf8',stdio:['ignore','pipe','pipe']});assert.deepEqual(JSON.parse(body),{res:'pong'});writeFileSync(resolve(output,'http-body.json'),body);
 // 使用内存中的合成管理员会话，令牌不进入 argv、公开证据或文件。
 const parentIP=container.NetworkSettings.Networks[identity.project+'_default'].IPAddress;
 const login=await fetch('http://'+parentIP+':2283/api/auth/login',{method:'POST',headers:{'content-type':'application/json'},body:readFileSync(resolve(state,'admin.json'),'utf8'),signal:AbortSignal.timeout(10000)});assert.equal(login.status,201);const token=(await login.json()).accessToken;
 assert.match(token,/^[a-zA-Z0-9._-]+$/);
 const rawStatus=execFileSync('docker',['run','--rm','-i','--label','com.docker.compose.project='+identity.project,'--network','container:'+probeName,'--entrypoint','curl',identity.worker,'--config','-','--fail-with-body','--silent','--show-error','--max-time','10','http://127.0.0.1:33001/api/futo-backups/onboarding'],{input:'header = "Authorization: Bearer '+token+'"\n',encoding:'utf8',stdio:['pipe','pipe','pipe']});const status=JSON.parse(rawStatus);assert.equal(status.status,'not-ready');assert.equal(status.hasTelemetry,'none');for(const field of ['hasBackend','hasBackup','hasSchedule','hasOnboardedKey','hasSkippedExtraConfig'])assert.equal(status[field],false);assert(!('error' in status));assert(!('restoreJobId' in status));writeFileSync(resolve(output,'onboarding-body.json'),JSON.stringify(status,null,2));
 const after=snapshot();assert.deepEqual(after,before);summary={apiImage:identity.api,runID,assertionsPassed:true,configuredProbePreservedPaths:true,onboardingNotReady:true,configurationUnchanged:true,noJobsCreated:true,evidence:output};
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 if(probeCreated){recordProbeLogs();execFileSync('docker',['stop','--time','10',probeName],{stdio:'pipe'});execFileSync('docker',['rm',probeName],{stdio:'pipe'});}
 try{if(existsSync(envFile))unlinkSync(envFile);sql(`DELETE FROM futo_backups_integrations_immich_config WHERE "repositoryId"=${uuid(ids.repository)};DELETE FROM futo_backups_repositories WHERE id=${uuid(ids.repository)};DELETE FROM futo_backups_schedule WHERE id=${uuid(ids.schedule)};DELETE FROM futo_backups_backends WHERE id=${uuid(ids.backend)};`);for(const table of ['futo_backups_repositories','futo_backups_backends','futo_backups_jobs','futo_backups_schedule','futo_backups_integrations_immich_config'])assert.equal(sql('SELECT count(*)FROM '+table+';'),'0');}catch(error){failure??={message:error.message,stack:error.stack};}if(failure)summary={apiImage:identity.api,runID,assertionsPassed:false,failure,evidence:output};summary.cleanup={probeRemoved:probeCreated,remainingFixtures:0};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
/** recordProbeLogs 保存已登记探针的私有日志，不读取生产或输出内部配置。 */
function recordProbeLogs(){const r=spawnSync('docker',['logs',probeName],{encoding:'utf8'});writeFileSync(resolve(output,'probe-stdout.log'),r.stdout,{mode:0o600});writeFileSync(resolve(output,'probe-stderr.log'),r.stderr,{mode:0o600});}
