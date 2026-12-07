/** 通过独立 HTTP 客户端验证原数据库恢复、单事务失败和恢复点回滚；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {gzipSync,gunzipSync} from 'node:zlib';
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
const runID=`restore1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let cleanup;let adminToken;

/** redact 隐藏 value 内的认证字符串；保留错误、目录和字节摘要供对照。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

/** request 从隔离容器外发送 method/path；body 为 DTO 或 FormData，token/headers 仅在内存使用。
 * 严格核对 expected；返回实际 bytes/headers/解析正文，证据不保存 SQL 文件正文或凭据。
 */
async function request(label,method,path,expected,body,token,headers={}){
 const h={...headers};if(token)h.Authorization='Bearer '+token;
 if(body!==undefined&&!(body instanceof FormData))h['content-type']='application/json';
 const response=await fetch(base+path,{method,headers:h,body:body===undefined?undefined:body instanceof FormData?body:JSON.stringify(body),redirect:'manual',signal:AbortSignal.timeout(15000)});
 const bytes=Buffer.from(await response.arrayBuffer());const json=response.headers.get('content-type')?.includes('application/json');const value=json&&bytes.length?JSON.parse(bytes.toString()):null;
 records.push({label,method,path,status:response.status,expectedStatus:expected,result:response.status===expected?'passed':'failed',response:redact(value),bytes:bytes.length,sha256:json?undefined:createHash('sha256').update(bytes).digest('hex'),headers:Object.fromEntries(['content-type','content-disposition','cache-control','content-range','accept-ranges'].map(k=>[k,response.headers.get(k)]))});
 writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,expected,label);return {body:value,bytes,headers:response.headers};
}

/** sql 在本栈数据库强制只读，返回 statement 的纯文本结果，不写业务夹具。 */
function sql(statement){return execFileSync('docker',['exec','-i','-e','PGOPTIONS=-c default_transaction_read_only=on',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}

/** uuid 将本次 HTTP 返回的 UUID 验证后转为只读 SQL 常量。 */
function uuid(value){assert.match(value,/^[a-f0-9-]{36}$/i);return "'"+value+"'";}

/** waitFor 等待 predicate 真正成立，最多一分钟；label 标识失败，不伪造清理终态。 */
async function waitFor(label,predicate){const deadline=Date.now()+60000;while(!predicate()){assert(Date.now()<deadline,label);await new Promise(resolve=>setTimeout(resolve,150));}}

const root='/api/admin/maintenance',backups='/api/admin/database-backups',ownedFiles=new Set(),originalFiles=[],timelines=[];let cookie,stopped=false,adminName,asset,user;const protocolEvidence=[];

/** waitReady 等待本栈 API 真正返回目标模式；允许实际服务重建期间连接短暂拒绝，不伪造成功。 */
async function waitReady(active){const deadline=Date.now()+180000;while(true){try{const response=await fetch(base+root+'/status',{signal:AbortSignal.timeout(1500)});if(response.status===200&&(await response.json()).active===active)return;}catch{}assert(Date.now()<deadline,'Restore API readiness timed out');await new Promise(resolve=>setTimeout(resolve,200));}}

/** restoreAction 发起 label 的真实异步恢复；filename 是本轮上传的备份，Cookie 留在内存，期望终态由 awaitRestore 核验。 */
async function restoreAction(label,filename){return request(label,'POST',root,201,{action:'restore_database',restoreBackupFilename:filename},undefined,{Cookie:cookie});}

/** awaitRestore 以真实状态等待 label 终态，保存 task/progress/error 时间线，成功还必须观察退出维护。
 * expectedError 是私有错误的稳定子串；匿名错误脱敏、文件/数据库终态分别独立核验。
 */
async function awaitRestore(label,expectedError){const deadline=Date.now()+180000,observed=[];while(true){try{const response=await fetch(base+root+'/status',{headers:{Cookie:cookie},signal:AbortSignal.timeout(2000)});if(response.status===200){const status=await response.json();if(!observed.length||JSON.stringify(observed.at(-1).status)!==JSON.stringify(status))observed.push({at:new Date().toISOString(),status});if(expectedError&&status.task==='error'){assert.equal(status.active,true);assert(status.error.includes(expectedError),label+': '+status.error);const publicStatus=(await request(label+'-public-error','GET',root+'/status',200)).body;assert.equal(publicStatus.error,'Something went wrong, see logs!');assert(!publicStatus.error.includes(expectedError));timelines.push({label,expected:'error',observed});return status;}if(!expectedError&&!status.active){timelines.push({label,expected:'normal_mode',observed});return status;}if(!expectedError&&status.task==='error')assert.fail(label+': '+status.error);}}catch(error){if(error.code==='ERR_ASSERTION')throw error;}assert(Date.now()<deadline,'Restore terminal timed out: '+label);await new Promise(resolve=>setTimeout(resolve,150));}}

/** restartMaintenance 在已归属的 API 上实际重启，释放原实现错误后持有的 session advisory lock；不触碰其他栈。 */
async function restartMaintenance(label){execFileSync('docker',['restart','-t','15',identity.project+'-api-1'],{stdio:'pipe'});const actual=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1'],{encoding:'utf8'}))[0];assert.equal(actual.Image,identity.api);assert.equal(actual.Config.Labels['com.docker.compose.project'],identity.project);base='http://'+actual.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';await waitReady(true);assert.equal((await request(label,'GET',root+'/status',200,undefined,undefined,{Cookie:cookie})).body.action,'start');}

/** uploadBackup 通过原 multipart 上传本轮 bytes/name，记录精确归属文件名，避免清理已有备份。 */
async function uploadBackup(label,name,bytes){const form=new FormData();form.set('file',new Blob([bytes]),name);ownedFiles.add('uploaded-'+name);await request(label,'POST',backups+'/upload',201,form,adminToken,cookie?{Cookie:cookie}:{});return 'uploaded-'+name;}

/** metadataReady 等待本轮资产的真实原 worker 元数据和文件路径，不直接插入或伪造数据库任务状态。 */
async function metadataReady(id){await waitFor('Metadata did not finish',()=>sql('SELECT count(*) FROM fork_asset_task_status WHERE "assetId"='+uuid(id)+" AND \"taskName\"='metadata-extraction' AND status='completed';")==='1');const path=sql('SELECT "originalPath" FROM asset WHERE id='+uuid(id)+';');originalFiles.push(path);return path;}

/** assertFixtureName 只读检查本轮 user 名称，维护模式下不借普通 API 越过原独立路由边界。 */
function assertFixtureName(name){assert.equal(sql('SELECT name FROM "user" WHERE id='+uuid(user.id)+';'),name);}

/** restorePoints 查询真实备份目录，并验证新恢复点可经 HTTP 完整下载且 gzip 校验通过；不执行下载 SQL。 */
async function restorePoints(label){const list=(await request(label+'-list','GET',backups,200,undefined,adminToken,cookie?{Cookie:cookie}:{})).body.backups;const points=list.filter(f=>f.filename.startsWith('restore-point-'));for(const point of points){ownedFiles.add(point.filename);const response=await request(label+'-download-'+points.indexOf(point),'GET',backups+'/'+point.filename,200,undefined,adminToken,cookie?{Cookie:cookie}:{});assert.equal(response.bytes.length,point.filesize);assert(gunzipSync(response.bytes).includes(Buffer.from('CREATE TABLE public.')));}return points;}

try{
 await waitReady(false);const file=resolve(state,'admin.json');const credentials=existsSync(file)?JSON.parse(readFileSync(file,'utf8')):{email:'restore-admin@example.invalid',password:randomBytes(24).toString('hex'),name:'1970 restore admin'};
 if(!existsSync(file)){await request('fixture-admin-signup','POST','/api/auth/admin-sign-up',201,credentials);writeFileSync(file,JSON.stringify(credentials),{mode:0o600});chmodSync(file,0o600);}
 const admin=(await request('admin-login','POST','/api/auth/login',201,credentials)).body;adminToken=admin.accessToken;adminName=admin.name;
 const c={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:'1970 snapshot state A',shouldChangePassword:false};user=(await request('fixture-user-create','POST','/api/admin/users',201,c,adminToken)).body;users.push(user);const userToken=(await request('fixture-user-login','POST','/api/auth/login',201,c)).body.accessToken;
 const image=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="#2474c4"/><desc>${runID}</desc></svg>`);const media=new FormData();media.set('fileCreatedAt','1970-01-02T12:00:00.000Z');media.set('fileModifiedAt','1970-01-02T12:00:00.000Z');media.set('assetData',new Blob([image]),'1970-restore.svg');asset=(await request('fixture-upload','POST','/api/assets',201,media,userToken)).body;const originalPath=await metadataReady(asset.id);
 assert.equal(sql('SELECT count(*) FROM asset WHERE id='+uuid(asset.id)+" AND \"fileCreatedAt\">='1970-01-01T00:00:00Z' AND \"fileCreatedAt\"<'1971-01-01T00:00:00Z';"),'1');
 const snapshot=execFileSync('docker',['exec',identity.project+'-database-1','pg_dump','-U','postgres','--clean','--if-exists','immich'],{maxBuffer:128*1024*1024});assert(snapshot.includes(Buffer.from(user.id)));writeFileSync(resolve(output,'input-dump.sha256'),createHash('sha256').update(snapshot).digest('hex')+'\n');
 const sqlName=await uploadBackup('backup-upload-sql',runID+'.sql',snapshot),gzipName=await uploadBackup('backup-upload-gzip',runID+'.sql.gz',gzipSync(snapshot));
 const invalidName=await uploadBackup('backup-upload-sql-error',runID+'-error.sql',Buffer.concat([snapshot,Buffer.from('\nSELECT 1 / 0;\n')]));
 const noAdminName=await uploadBackup('backup-upload-no-admin',runID+'-no-admin.sql',Buffer.concat([snapshot,Buffer.from('\nSET search_path = public, pg_catalog;\nDELETE FROM public."user" WHERE "isAdmin"=true;\n')]));
 const badCRC=gzipSync(snapshot);badCRC[badCRC.length-8]^=0xff;const corruptName=await uploadBackup('backup-upload-bad-crc',runID+'-bad-crc.sql.gz',badCRC);
 await request('fixture-change-state-B','PUT','/api/users/me',200,{name:'1970 current state B'},userToken);assertFixtureName('1970 current state B');
 execFileSync('docker',['stop','-t','15',identity.project+'-worker-1'],{stdio:'pipe'});stopped=true;
 const entered=await request('maintenance-enter','POST',root,201,{action:'start'},adminToken);const token=entered.headers.get('set-cookie')?.match(/immich_maintenance_token=([^;]+)/)?.[1];assert(token);cookie='immich_maintenance_token='+token;await waitReady(true);
 const before=(await request('backups-before-errors','GET',backups,200,undefined,undefined,{Cookie:cookie})).body.backups;assert(!before.some(f=>f.filename.startsWith('restore-point-')),'Use a fresh dedicated restore stack');
 await restoreAction('restore-invalid-name','../escape.sql');await awaitRestore('invalid-name','Invalid backup file format!');assertFixtureName('1970 current state B');assert.equal((await restorePoints('invalid-name')).length,0);await restartMaintenance('restart-after-invalid-name');
 await restoreAction('restore-missing-file',runID+'-missing.sql');await awaitRestore('missing-file','ENOENT');assertFixtureName('1970 current state B');assert.equal((await restorePoints('missing-file')).length,0);await restartMaintenance('restart-after-missing-file');
 await restoreAction('restore-sql-error',invalidName);await awaitRestore('sql-error','non-zero exit code (3)');assertFixtureName('1970 current state B');assert((await restorePoints('sql-error')).length>=1);await restartMaintenance('restart-after-sql-error');
 await restoreAction('restore-gzip-crc-error',corruptName);await awaitRestore('gzip-crc-error','check');assertFixtureName('1970 current state B');await restartMaintenance('restart-after-gzip-error');
 await restoreAction('restore-health-no-admin',noAdminName);await awaitRestore('no-admin','Server health check failed, no admin exists.');assertFixtureName('1970 current state B');assert.equal(sql('SELECT count(*) FROM "user" WHERE "isAdmin"=true;'),'1');assert((await restorePoints('no-admin')).length>=2);await restartMaintenance('restart-after-rollback');
 await restoreAction('restore-gzip-success',gzipName);await awaitRestore('gzip-success');cookie=undefined;await waitReady(false);assertFixtureName('1970 snapshot state A');assert.equal((await request('user-after-gzip','GET','/api/users/me',200,undefined,userToken)).body.name,'1970 snapshot state A');
 await request('fixture-change-state-C','PUT','/api/users/me',200,{name:'1970 current state C'},userToken);
 const direct=await request('normal-direct-restore-sql','POST',root,201,{action:'restore_database',restoreBackupFilename:sqlName},adminToken);const directToken=direct.headers.get('set-cookie')?.match(/immich_maintenance_token=([^;]+)/)?.[1];assert(directToken);cookie='immich_maintenance_token='+directToken;await waitReady(true);await awaitRestore('sql-success');cookie=undefined;assertFixtureName('1970 snapshot state A');
 const restored=(await request('asset-original-after-restore','GET','/api/assets/'+asset.id+'/original',200,undefined,userToken)).bytes;assert.deepEqual(restored,image);
 assert.equal(execFileSync('docker',['exec',identity.project+'-database-1','psql','-XAtq','-U','postgres','-d','immich','-c','SELECT count(*) FROM kysely_migrations'],{encoding:'utf8'}).trim(),'130');
 // 可选旧结构必须来自冻结原版迁移harness；只在本轮独立栈恢复，完成后恢复原快照供清理。
 if(process.env.CONTRACT_RESTORE_MIGRATION_FIXTURE){
  const fixture=resolve(process.env.CONTRACT_RESTORE_MIGRATION_FIXTURE);assert(fixture.startsWith('/')&&!fixture.startsWith(repository+'/'));
  const proof=JSON.parse(readFileSync(resolve(fixture,'summary.json')));assert.equal(proof.assertionsPassed,true);assert.equal(proof.sourceWorkerImage,identity.worker);
  const oldSQL=readFileSync(resolve(fixture,'original-old-schema.sql')),legacyAdmin=JSON.parse(readFileSync(resolve(fixture,'fixture-admin.json')));assert(oldSQL.includes(Buffer.from('CREATE TABLE public.users')));
  const future=await uploadBackup('backup-upload-future-migration',runID+'-future.sql',Buffer.concat([snapshot,Buffer.from("\nINSERT INTO public.kysely_migrations(name,timestamp)VALUES('9999999999999-FutureMigration','2099-01-01T00:00:00Z');\n")]));
  const futureAction=await request('future-migration-enter','POST',root,201,{action:'restore_database',restoreBackupFilename:future},adminToken);cookie='immich_maintenance_token='+futureAction.headers.get('set-cookie').match(/immich_maintenance_token=([^;]+)/)[1];await waitReady(true);await awaitRestore('future-migration','Downgrades are not supported');assertFixtureName('1970 snapshot state A');await request('future-migration-exit','POST',root,201,{action:'end'},undefined,{Cookie:cookie});cookie=undefined;await waitReady(false);
  for(const cluster of[false,true]){
   // 包装真实旧schema导出，集群分支真实删除/重建本栈immich库；不包含角色或其他数据库。
   const bytes=cluster?Buffer.concat([Buffer.from('DROP DATABASE IF EXISTS immich;\nCREATE DATABASE immich;\n\\connect immich\n'),oldSQL]):oldSQL;
   const name=await uploadBackup(cluster?'backup-upload-old-cluster':'backup-upload-old-schema',runID+(cluster?'-v2.4.0-pg17.sql':'-v3.0.0-pg17.sql'),bytes);
   const action=await request(cluster?'old-cluster-enter':'old-schema-enter','POST',root,201,{action:'restore_database',restoreBackupFilename:name},adminToken);cookie='immich_maintenance_token='+action.headers.get('set-cookie').match(/immich_maintenance_token=([^;]+)/)[1];await waitReady(true);await awaitRestore(cluster?'old-cluster-success':'old-schema-success');cookie=undefined;
   assert.equal(sql('SELECT count(*)FROM kysely_migrations'),'130');assert.equal(sql('SELECT name FROM "user" WHERE id=\'11111111-1111-4111-8111-111111111111\''),'Restore 1970');assert.equal(sql('SELECT "originalPath" FROM asset WHERE id=\'22222222-2222-4222-8222-222222222222\''),'/usr/src/app/upload/restore1970.svg');
   const legacyToken=(await request('migrated-admin-login-'+cluster,'POST','/api/auth/login',201,legacyAdmin)).body.accessToken;assert.equal((await request('migrated-admin-me-'+cluster,'GET','/api/users/me',200,undefined,legacyToken)).body.name,'Restore 1970');
   const back=await request('restore-fixture-snapshot-'+cluster,'POST',root,201,{action:'restore_database',restoreBackupFilename:sqlName},legacyToken);cookie='immich_maintenance_token='+back.headers.get('set-cookie').match(/immich_maintenance_token=([^;]+)/)[1];await waitReady(true);await awaitRestore('original-snapshot-restored-'+cluster);cookie=undefined;assertFixtureName('1970 snapshot state A');
  }
  protocolEvidence.push({actualOldTypeORMSchemaRestore:true,pending130Migrations:true,legacyDatabaseDropRecreate:true,futureMigrationRejectedAndActualRollback:true,migratedAdminHTTPLogin:true,originalSnapshotRecoveredAfterBothOldRestores:true});
 }
 const points=await restorePoints('final');assert(points.length>=3);assert.equal((await request('admin-after-restore','GET','/api/users/me',200,undefined,adminToken)).body.name,adminName);
 protocolEvidence.push({realPostgreSQLDumpFixture:true,HTTPBackupUpload:true,modernSQLFailureSingleTransactionPreservedStateB:true,gzipCRCFailurePreservedStateB:true,postRestoreNoAdminTriggeredRealRestorePointRollback:true,gzipAndPlainSQLSuccessfulRestore:true,normalModeDirectRestoreResumedAfterServiceRebuild:true,originalHTTPMedia1970BytesUnchanged:true,migrationLedgerCount:130,actualNormalAPIHealthBeforeSuccess:true,restorePointsDownloadAndGzipVerified:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{
 if(cookie){const response=await request('cleanup-maintenance-exit','POST',root,201,{action:'end'},undefined,{Cookie:cookie});assert.equal(response.bytes.length,0);cookie=undefined;await waitReady(false);}
 if(stopped){execFileSync('docker',['start',identity.project+'-worker-1'],{stdio:'pipe'});stopped=false;}
 if(adminToken){const list=(await request('cleanup-backup-list','GET',backups,200,undefined,adminToken)).body.backups;for(const file of list)if(file.filename.startsWith('restore-point-'))ownedFiles.add(file.filename);const names=list.filter(f=>ownedFiles.has(f.filename)).map(f=>f.filename);if(names.length)await request('cleanup-backups','DELETE',backups,200,{backups:names},adminToken);
 for(const u of users){await request('cleanup-user','DELETE','/api/admin/users/'+u.id,200,{force:true},adminToken);await waitFor('User cleanup timed out',()=>sql('SELECT count(*) FROM "user" WHERE id='+uuid(u.id)+';')==='0');}}
 if(asset)assert.equal(sql('SELECT count(*) FROM asset WHERE id='+uuid(asset.id)+';'),'0');for(const path of originalFiles)execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -f "$1"','restore-file-check',path]);
 const remaining=(await request('cleanup-final-backup-list','GET',backups,200,undefined,adminToken)).body.backups;assert(!remaining.some(f=>ownedFiles.has(f.filename)));
 cleanup={normalModeRestored:true,workerRunning:true,remainingScenarioUsers:0,remainingScenarioAssets:0,remainingCapturedOriginals:0,remainingOwnedBackups:0,retainedSyntheticFixtureAdmin:1};
 }catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};if(stopped)execFileSync('docker',['start',identity.project+'-worker-1'],{stdio:'pipe'});}
 writeFileSync(resolve(output,'restore-timelines.json'),JSON.stringify(timelines,null,2));
 const summary={kind:'actual_database_restore_http_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(x=>x.result==='passed').length,failed:records.filter(x=>x.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Dedicated synthetic database: actual .sql/.sql.gz restore, SQL/gzip failures, restore point and failed admin health rollback, direct normal-mode restore and exact original media bytes. Optional frozen TypeORM fixture proves pending migrations and cluster database drop/recreate when listed in protocolEvidence. Full historical dumps, FUTO rollback and complete concurrency/fault corpus remain open.',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}

