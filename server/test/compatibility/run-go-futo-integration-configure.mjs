/** 验证真实 FUTO 集成配置、仓库初始化、计划关联和失败后状态；只接受归属明确的隔离栈。 */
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
const runID=`futointegrationconfigure1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 const bytes=Buffer.from(await response.arrayBuffer());const value=bytes.length?(response.headers.get("content-type")?.includes("json")?JSON.parse(bytes.toString()):bytes.toString()):null;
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
import{createRequire}from'node:module';import{hkdfSync}from'node:crypto';const require=createRequire(resolve(repository,'e2e/package.json')),{io}=require('socket.io-client');
const api='/api/futo-backups/integrations',endpoint=api+'/immich',dataRoot='/data/'+runID,backendPath='/api/futo-backups/backend/local',repoPath='/api/futo-backups/repository',sockets=[],frames=[],keys=[],libraryIDs=[],aliases={},observations=[];let backendID,owned=false;
const baselineDigest=sql("SELECT md5(coalesce(json_agg(t ORDER BY key)::text,''))FROM futo_backups_config t;");
/** files 只执行固定合成根目录的准备/核验；input 通过 stdin 传递，密钥不进入 argv。 */
function files(script,input){return execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',script],{input:input===undefined?undefined:JSON.stringify(input),encoding:'utf8'}).trim();}
/** until 等待真实异步事件或 worker 清理；超时即失败，不能以停止观察当完成。 */
async function until(read,check,label,timeout=15000){const end=Date.now()+timeout;while(Date.now()<end){const value=await read();if(check(value))return value;await new Promise(r=>setTimeout(r,50));}throw Error(label+' timed out');}
/** capture 接收实际零参数事件名；普通照片通道用于隔离断言。 */
async function capture(label,channel='/api/futo-backups/socket.io'){const socket=io(base,{path:channel,transports:['websocket'],extraHeaders:{Authorization:'Bearer '+adminToken},reconnection:false,timeout:5000});sockets.push(socket);socket.onAny((name,...args)=>frames.push({label,name,args}));await until(()=>socket.connected,Boolean,'socket '+label);}
/** rows 只查询本轮唯一后端的仓库，避免意外清理其他后端。 */
function rows(){if(!backendID)return[];return JSON.parse(sql(`SELECT coalesce(json_agg(t),'[]'::json)FROM(SELECT id,"remoteId",name,"retentionPolicy" FROM futo_backups_repositories WHERE "backendId"=${uuid(backendID)})t;`));}
/** integration 读取原唯一集成登记，返回 JSON 或 null；只是独立持久化观察，不替代 HTTP。 */
function integration(){return JSON.parse(sql(`SELECT coalesce((SELECT row_to_json(t)FROM(SELECT "repositoryId","scheduleId",configuration FROM futo_backups_integrations_immich_config LIMIT 1)t),'null'::json);`));}
/** paths 返回原路径插入顺序，调用者可核验目录过滤/集合差分，不扫描媒体。 */
function paths(id){return JSON.parse(sql(`SELECT coalesce(json_agg(path),'[]'::json)FROM futo_backups_repository_path WHERE "repositoryId"=${uuid(id)};`));}
/** metadata 独立读取真实远端元信息，remote 必须属于本轮 UUID。 */
function metadata(remote){uuid(remote);return JSON.parse(files("const fs=require('node:fs'),p=JSON.parse(fs.readFileSync(0,'utf8'));console.log(fs.readFileSync(p,'utf8'));",dataRoot+'/store/'+remote+'/futo-backups.json'));}
/** resticOpen 使用原主密钥和远端 ID 独立派生密码，通过冻结工具读取原生 Go 产物。 */
function resticOpen(row){const master=JSON.parse(sql("SELECT value FROM futo_backups_config WHERE key='encryption-key';")).key,password=Buffer.from(hkdfSync('sha256',Buffer.from(master,'hex'),Buffer.alloc(32),Buffer.from('repository-'+row.remoteId),32)).toString('hex');const value=JSON.parse(files("const fs=require('node:fs'),cp=require('node:child_process'),v=JSON.parse(fs.readFileSync(0,'utf8'));const r=cp.spawnSync('restic',['snapshots','--json','--no-lock','--no-cache'],{env:{...process.env,RESTIC_PASSWORD:v.password,RESTIC_REPOSITORY:v.endpoint},encoding:'utf8',timeout:30000});console.log(JSON.stringify({status:r.status,stdout:r.stdout}));",{password,endpoint:dataRoot+'/store/'+row.remoteId}));assert.equal(value.status,0);assert.deepEqual(JSON.parse(value.stdout),[]);}
/** configured 通过真实入口写入，等待两位管理员收到 IntegrationUpdate；映射独立生成的身份。 */
async function configured(label,body,headers={}){const before=frames.filter(f=>f.name.startsWith('{"type":"IntegrationUpdate"')).length;const value=(await request(label,'POST',endpoint,201,body,headers['x-api-key']?undefined:adminToken,headers)).body;const row=rows().find(r=>r.id===value.repositoryId);assert(row);if(!aliases[row.id])aliases[row.id]='<repository:'+label+'>';if(!aliases[row.remoteId])aliases[row.remoteId]='<remote:'+label+'>';const current=integration();assert.equal(current.repositoryId,row.id);if(!aliases[current.scheduleId])aliases[current.scheduleId]='<schedule:'+label+'>';await until(()=>frames.filter(f=>f.name.startsWith('{"type":"IntegrationUpdate"')).length,n=>n===before+2,'integration event '+label);return{row,current};}
try{
 for(const table of ['futo_backups_backends','futo_backups_repositories','futo_backups_schedule','futo_backups_jobs','futo_backups_integrations_immich_config'])assert.equal(sql('SELECT count(*)FROM '+table+';'),'0');
 files("const fs=require('node:fs'),root=JSON.parse(fs.readFileSync(0,'utf8'));if(fs.existsSync(root))throw Error('Synthetic root already exists');fs.mkdirSync(root);fs.mkdirSync(root+'/libraries');fs.mkdirSync(root+'/libraries/a');fs.mkdirSync(root+'/libraries/b');",dataRoot);owned=true;
 adminToken=(await request('administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 const admin=(await request('current-administrator','GET','/api/users/me',200,undefined,adminToken)).body;
 const credentials={email:runID+'@example.invalid',password:'SyntheticIntegrationConfigure1970!',name:'Integration configuration 1970'},memberUser=(await request('create-member','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(memberUser);const member=(await request('member-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const minimal=(await request('minimal-key','POST','/api/api-keys',201,{name:runID,permissions:['user.read']},adminToken)).body;keys.push(minimal.apiKey.id);const all=(await request('all-key','POST','/api/api-keys',201,{name:runID,permissions:['all']},adminToken)).body;keys.push(all.apiKey.id);const memberKey=(await request('member-key','POST','/api/api-keys',201,{name:runID,permissions:['all']},member)).body;
 for(const[label,t,h,status]of [['anonymous',undefined,{},401],['member',member,{},403],['member-key',undefined,{'x-api-key':memberKey.secret},403],['minimal-key',undefined,{'x-api-key':minimal.secret},403]])await request('boundary-'+label,'POST',endpoint,status,{},t,h);
 const dto={name:'1970 相册 <backup> '+runID,worm:true,cron:'0 0 1 1 *',dataFolders:['upload','upload','unknown1970','../escape1970','backups'],backupConfiguration:true,libraries:[],retentionPolicy:null,paused:true};
 for(const[label,body]of [['missing',{}],['all-invalid',{name:null,worm:'false',cron:1970,dataFolders:null,backupConfiguration:0,libraries:[1970,null],retentionPolicy:{keepLast:1.5,keepWithin:null},paused:null,repositoryId:[]}],['array-items',{...dto,dataFolders:[1,false],libraries:['all',{}]}],['retention-type',{...dto,retentionPolicy:[]}],['retention-unsafe',{...dto,retentionPolicy:{keepLast:9007199254740992}}]])await request('dto-'+label,'POST',endpoint,400,body,adminToken);
 const missing='00000000-0000-4000-8000-000000001970';await request('missing-explicit-repository','POST',endpoint,404,{...dto,repositoryId:missing},adminToken);await request('invalid-explicit-repository','POST',endpoint,500,{...dto,repositoryId:'bad'},adminToken);await request('no-backend','POST',endpoint,500,dto,adminToken);
 backendID=(await request('create-local-backend','POST',backendPath,201,{path:dataRoot+'/store'},adminToken)).body.backend.id;aliases[backendID]='<backend>';await capture('admin-one');await capture('admin-two');await capture('photo-channel','/api/socket.io');
 await request('invalid-cron-after-real-writes','POST',endpoint,500,{...dto,name:'Invalid cron '+runID,cron:'invalid 1970'},adminToken);assert.equal(rows().length,1);resticOpen(rows()[0]);assert.equal(integration(),null);const partialSchedule=JSON.parse(sql(`SELECT row_to_json(t)FROM(SELECT id,cron FROM futo_backups_schedule LIMIT 1)t;`));assert.equal(partialSchedule.cron,'invalid 1970');aliases[partialSchedule.id]='<schedule:invalid-cron>';aliases[rows()[0].id]='<repository:invalid-cron>';aliases[rows()[0].remoteId]='<remote:invalid-cron>';sql(`DELETE FROM futo_backups_schedule WHERE id=${uuid(partialSchedule.id)};DELETE FROM futo_backups_repositories WHERE id=${uuid(rows()[0].id)};`);
 const first=await configured('create-integration',dto);resticOpen(first.row);assert.deepEqual(paths(first.row.id),['/data/upload','/data/backups','/data/backups/yucca']);assert.deepEqual(first.current.configuration,{dataFolders:dto.dataFolders,backupConfiguration:true,libraries:[]});assert.deepEqual(metadata(first.row.remoteId),{name:dto.name});assert.equal(rows().length,1);
 await request('read-created-integration','GET',api,200,undefined,adminToken);await request('managed-schedule-cannot-edit-name','PATCH','/api/futo-backups/schedule/'+first.current.scheduleId,400,{name:'Rejected'},adminToken);
 const update={name:'Updated '+runID,worm:false,cron:'0 1 1 1 *',dataFolders:[],backupConfiguration:false,libraries:[],retentionPolicy:{keepLast:3,unknown1970:true}};const second=await configured('update-same-integration',update);assert.equal(second.row.id,first.row.id);assert.equal(second.current.scheduleId,first.current.scheduleId);assert.deepEqual(paths(first.row.id),[]);assert.deepEqual(second.row.retentionPolicy,{keepLast:3});assert.equal(sql(`SELECT paused FROM futo_backups_schedule WHERE id=${uuid(first.current.scheduleId)};`),'t');await request('read-updated-integration','GET',api,200,undefined,adminToken);
 const bound=(await request('create-bound-repository','POST',repoPath,201,{name:'Bound '+runID,worm:false,paths:['/synthetic1970/replace'],retentionPolicy:{keepWithin:'7d'}},adminToken)).body.repository;const boundRow=rows().find(r=>r.id===bound.id);aliases[bound.id]='<repository:bound>';aliases[boundRow.remoteId]='<remote:bound>';
 const rebound=await configured('rebind-existing-repository',{...dto,name:'',worm:false,repositoryId:bound.id,retentionPolicy:undefined,dataFolders:['profile'],backupConfiguration:false});assert.equal(rebound.current.scheduleId,first.current.scheduleId);assert.deepEqual(paths(bound.id),['/data/profile']);assert.deepEqual(rebound.row.retentionPolicy,{keepWithin:'7d'});assert.equal(rows().length,2);assert.deepEqual(metadata(boundRow.remoteId),{name:''});assert.deepEqual(JSON.parse(sql(`SELECT json_agg("repositoryId")FROM futo_backups_repository_schedule WHERE "scheduleId"=${uuid(first.current.scheduleId)};`)),[bound.id]);
 const lib=(await request('create-library','POST','/api/libraries',201,{ownerId:admin.id,name:runID,importPaths:[dataRoot+'/libraries/a'],exclusionPatterns:[]},adminToken)).body;libraryIDs.push(lib.id);aliases[lib.id]='<library>';
 await until(async()=>(await fetch(base+api,{headers:{Authorization:'Bearer '+adminToken}})).json(),v=>v.immichState.libraries.some(x=>x.id===lib.id),'original library snapshot');
 await configured('all-library-paths',{...dto,repositoryId:bound.id,libraries:['all',lib.id,'missing1970'],dataFolders:['profile','profile'],backupConfiguration:true});assert.deepEqual(paths(bound.id),['/data/profile','/data/backups/yucca',dataRoot+'/libraries/a']);await request('read-library-selection','GET',api,200,undefined,adminToken);
 await request('update-library-imports','PUT','/api/libraries/'+lib.id,200,{importPaths:['/tmp']},adminToken);await until(()=>paths(bound.id),v=>v.includes('/tmp')&&!v.includes(dataRoot+'/libraries/a'),'config event path refresh');await request('read-refreshed-library-selection','GET',api,200,undefined,adminToken);
 // 集成 upsert 失败：先前仓库/计划写入已提交，集成配置仍保留旧值；不伪称整请求回滚。
 const beforeFailure=integration();sql(`CREATE FUNCTION integration_config_failure_1970()RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'Synthetic integration failure 1970';END $$;CREATE TRIGGER integration_config_failure_1970 BEFORE INSERT ON futo_backups_integrations_immich_config FOR EACH ROW EXECUTE FUNCTION integration_config_failure_1970();`);
 try{await request('integration-upsert-failure','POST',endpoint,500,{...dto,name:'Persisted before failure '+runID,repositoryId:first.row.id,cron:'0 2 1 1 *',dataFolders:[],backupConfiguration:false,libraries:[]},adminToken);assert.deepEqual(integration(),beforeFailure);assert.equal(rows().find(r=>r.id===first.row.id).name,'Persisted before failure '+runID);assert.equal(sql(`SELECT cron FROM futo_backups_schedule WHERE id=${uuid(first.current.scheduleId)};`),'0 2 1 1 *');assert(paths(bound.id).includes('/tmp'));}finally{sql('DROP TRIGGER integration_config_failure_1970 ON futo_backups_integrations_immich_config;DROP FUNCTION integration_config_failure_1970();');}
 await configured('recover-after-upsert-failure',{...dto,repositoryId:bound.id,libraries:[],dataFolders:['upload'],backupConfiguration:false});assert.deepEqual(paths(bound.id),['/data/upload']);await request('read-recovered-integration','GET',api,200,undefined,adminToken);
 // 空字符串绑定采用原 nullish 选择，创建新仓库但复用已有计划，不把它当作沿用旧仓库。
 const emptyBinding=await configured('empty-binding-creates-repository',{name:'Empty binding '+runID,worm:false,cron:'0 3 1 1 *',dataFolders:[],backupConfiguration:false,libraries:[],repositoryId:''});assert.notEqual(emptyBinding.row.id,bound.id);assert.equal(emptyBinding.current.scheduleId,first.current.scheduleId);assert.deepEqual(emptyBinding.row.retentionPolicy,{keepWithin:'60d'});assert.equal(rows().length,3);resticOpen(emptyBinding.row);
 // 模拟没有集成登记的既有实例，保留旧仓库/计划；缺省 paused=false 只注册下一年计划，不立即备份。
 sql(`DELETE FROM futo_backups_integrations_immich_config WHERE "repositoryId"=${uuid(emptyBinding.row.id)};`);
 const defaultConfig=await configured('default-paused-false-with-all-key',{name:'Default pause '+runID,worm:false,cron:'0 4 1 1 *',dataFolders:[],backupConfiguration:false,libraries:[]},{'x-api-key':all.secret});assert.notEqual(defaultConfig.current.scheduleId,first.current.scheduleId);assert.equal(sql(`SELECT paused FROM futo_backups_schedule WHERE id=${uuid(defaultConfig.current.scheduleId)};`),'f');assert.deepEqual(defaultConfig.row.retentionPolicy,{keepWithin:'60d'});assert.equal(rows().length,4);resticOpen(defaultConfig.row);await request('read-default-config','GET',api,200,undefined,adminToken);
 assert(frames.filter(f=>f.label==='photo-channel').every(f=>!/^\{"type":"(?:Integration|Repository|Schedule)/.test(f.name)));assert(frames.filter(f=>/^\{"type":"(?:Integration|Repository|Schedule)/.test(f.name)).every(f=>f.args.length===0));assert.equal(sql('SELECT count(*)FROM futo_backups_jobs;'),'0');observations.push({realEncryptedRepositoryInitialized:true,invalidCronRetainsOriginalPartialWrites:true,managedScheduleInternalUpdateAllowed:true,pausedOmissionPreserved:true,rebindKeepsOldRepositoryAndScheduleIdentity:true,folderWhitelistAndSetDifference:true,allLibrarySelectionRefreshesPaths:true,upsertFailureRetainsEarlierWrites:true,deleteOtherIntegrationRollbackRestoresPreviousBinding:true,recoveryAfterFailure:true,emptyBindingCreatesNewRepository:true,missingPausedDefaultsFalse:true,allPermissionKeyAccepted:true,noBackupJobsCreated:true,ordinaryPhotoChannelIsolated:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 for(const socket of sockets)socket.disconnect();
 try{if(unknownOutcome)throw Error('Unknown HTTP outcome; owned fixtures retained');const ownedRows=rows();const schedules=JSON.parse(sql(`SELECT coalesce(json_agg(id),'[]'::json)FROM futo_backups_schedule;`));const known=new Set(Object.keys(aliases));assert(schedules.every(id=>known.has(id)));for(const id of schedules)sql(`DELETE FROM futo_backups_integrations_immich_config WHERE "scheduleId"=${uuid(id)};DELETE FROM futo_backups_schedule WHERE id=${uuid(id)};`);for(const row of ownedRows)sql(`DELETE FROM futo_backups_repositories WHERE id=${uuid(row.id)} AND "backendId"=${uuid(backendID)};`);if(backendID)sql(`DELETE FROM futo_backups_backends WHERE id=${uuid(backendID)};`);for(const id of libraryIDs){await request('cleanup-library','DELETE','/api/libraries/'+id,204,undefined,adminToken);await until(()=>sql(`SELECT count(*)FROM library WHERE id=${uuid(id)};`),v=>v==='0','library deletion',30000);}for(const id of keys)await request('cleanup-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);for(const user of users){await request('cleanup-member','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await until(()=>sql(`SELECT count(*)FROM "user" WHERE id=${uuid(user.id)};`),v=>v==='0','member deletion',30000);}if(owned)files("const fs=require('node:fs'),root=JSON.parse(fs.readFileSync(0,'utf8'));if(!root.startsWith('/data/futointegrationconfigure1970-'))throw Error('Invalid owned root');fs.rmSync(root,{recursive:true,force:true});if(fs.existsSync(root))throw Error('Owned root remains');",dataRoot);for(const table of ['futo_backups_backends','futo_backups_repositories','futo_backups_schedule','futo_backups_jobs','futo_backups_integrations_immich_config'])assert.equal(sql('SELECT count(*)FROM '+table+';'),'0');assert.equal(sql("SELECT md5(coalesce(json_agg(t ORDER BY key)::text,''))FROM futo_backups_config t;"),baselineDigest);cleanup={remainingFixtures:0,remainingUsers:0,remainingLibraries:0,remainingKeys:0,configurationUnchanged:true,syntheticDirectoryRemoved:true};}catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 writeFileSync(resolve(output,'aliases.json'),JSON.stringify({ids:aliases,runID},null,2));writeFileSync(resolve(output,'frames.json'),JSON.stringify(frames,null,2));writeFileSync(resolve(output,'observations.json'),JSON.stringify(observations,null,2));const summary={kind:'futo_integration_configure_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,unknownOutcome,cleanup,evidence:output,scope:'Native integration configuration creates encrypted repository, manages schedule and synchronizes paths; rollback is separate and remains open'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
