/** 用独立 curl 客户端核验专用冷恢复探针，证明它不初始化 FUTO schema、身份或模块锁。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes} from 'node:crypto';
import {chmodSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';

const state=resolve(process.argv[2]??'');assert(process.argv[2]?.startsWith('/'),'Absolute private probe state is required');
const repository=resolve(dirname(fileURLToPath(import.meta.url)),'../../..');assert(state!==repository&&!state.startsWith(repository+'/'));
const identity=JSON.parse(readFileSync(resolve(state,'identity.json'),'utf8'));assert.equal(identity.project,'immich-contract-'+createHash('sha256').update(state).digest('hex').slice(0,10));
const container=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(container.Image,identity.api);assert.deepEqual(container.Config.Cmd,['--restore-health-check']);assert.equal(container.Config.Labels['com.docker.compose.project'],identity.project);assert(container.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
const network=container.NetworkSettings.Networks[identity.project+'_default'];assert.equal(JSON.parse(execFileSync('docker',['network','inspect',network.NetworkID]))[0].Internal,true);assert(!container.HostConfig.PortBindings||!Object.keys(container.HostConfig.PortBindings).length);
const database=JSON.parse(execFileSync('docker',['inspect',identity.project+'-database-1']))[0];assert.equal(database.Image,identity.postgres);assert.equal(database.Config.Labels['com.docker.compose.project'],identity.project);assert(database.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
const runID='futoprobe1970-'+Date.now()+'-'+randomBytes(3).toString('hex'),output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);

/** sql 在已证明归属的库只查询目录和临时会话锁；不修改 schema 或保存密钥。 */
function sql(query){return execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-U','postgres','-d','immich','-v','ON_ERROR_STOP=1'],{input:query,encoding:'utf8'}).trim();}

let failure,summary;
try{
 const body=execFileSync('docker',['run','--rm','--name',identity.project+'-probe-client-'+runID,'--label','com.docker.compose.project='+identity.project,'--network','container:'+identity.project+'-api-1','--entrypoint','curl',identity.worker,'--retry','40','--retry-connrefused','--retry-delay','1','--max-time','2','-fsS','http://127.0.0.1:33001/api/server/ping'],{encoding:'utf8',stdio:['ignore','pipe','pipe']});
 assert.deepEqual(JSON.parse(body),{res:'pong'});writeFileSync(resolve(output,'http-body.json'),body);
 const futoTables=Number(sql("SELECT count(*)FROM pg_tables WHERE tablename LIKE 'futo_backups_%';"));assert.equal(futoTables,0);assert.equal(sql("SELECT pg_try_advisory_lock(hashtext('futo_backups_module_config'));"),'t');
 summary={httpPing:JSON.parse(body),futoTables,backupIdentityNotCreated:true,moduleLockNotAcquired:true};
}catch(error){failure={message:error.message};}
const report={kind:'futo_cold_restore_probe_subset',runID,apiImage:identity.api,assertionsPassed:!failure,...summary,failure,evidence:output,scope:'Independent curl container, shared probe loopback only; no client volumes or DB credentials'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(report,null,2));console.log(JSON.stringify(report,null,2));if(failure)process.exitCode=1;
