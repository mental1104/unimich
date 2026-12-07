/** 验证原生 FUTO 安装状态初始化、密钥保留及失败隔离；只接受归属明确的隔离栈。 */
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
const runID=`futostate1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let cleanup;let adminToken;

/** redact 递归隐藏 value 中的会话和密钥字符串，保留正文结构供独立评审；布尔密码状态保留。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

/** 对 method/path 发起实际请求并严格核对 status；body 为协议 DTO，token 为本次内存会话。
 * 返回解析正文和响应头；只保存状态、标签与正文摘要，不把登录或密钥凭据写入证据。
 */
async function request(label,method,path,status,body,token,headers={}){
 const h={...headers};if(token)h.Authorization=`Bearer ${token}`;if(body!==undefined)h['content-type']='application/json';
 const response=await fetch(base+path,{method,headers:h,body:body===undefined?undefined:JSON.stringify(body),redirect:'manual',signal:AbortSignal.timeout(10000)});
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
const keyNames=['encryption-key','installation-id','session-secret','state-path'];
const fixtureBackendId=randomUUID();const future='9999999999999-Isolated1970Fixture';
const stateFile='/data/backups/yucca/state.sqlite3';const fileBytes=Buffer.from('Malformed synthetic SQLite state 1970\n');
let baselineConfig,baselineLedger;let touched=false;const observations=[];

/** configRows 只在内存/私有恢复文件中读取原四项身份，不将值打印或放入 HTTP 证据。 */
function configRows(){return JSON.parse(sql("SELECT COALESCE(json_agg(row_to_json(x)),'[]'::json)FROM(SELECT key,value FROM futo_backups_config ORDER BY key::text)x;"));}

/** sameIdentity 仅以不可逆摘要比较身份快照，断言失败不回显密钥。 */
function sameIdentity(actual,expected){const digest=value=>createHash('sha256').update(JSON.stringify(value)).digest('hex');assert.equal(digest(actual),digest(expected),'Installation identity changed');}

/** ledgerRows 读取原迁移名/时间，用于证明重复启动不改写账本；不是伪造迁移成功记录。 */
function ledgerRows(){return JSON.parse(sql("SELECT COALESCE(json_agg(row_to_json(x)),'[]'::json)FROM(SELECT name,timestamp FROM futo_backups_kysely_migrations ORDER BY name)x;"));}

/** restoreConfig 精确还原本隔离库的四项身份；参数已校验，无原值进入命令行或诊断。 */
function restoreConfig(rows){assert.deepEqual(rows.map(x=>x.key),keyNames);sql('DELETE FROM futo_backups_config;');for(const row of rows){const hex=Buffer.from(JSON.stringify(row.value)).toString('hex');sql(`INSERT INTO futo_backups_config(key,value)VALUES('${row.key}',convert_from(decode('${hex}','hex'),'UTF8')::jsonb);`);}}

/** mediaOperation 在归属已校验的原 worker 内管理唯一合成文件；不触及任何资产目录。 */
function mediaOperation(mode){
 assert(['absent','create','archive','remove','retained'].includes(mode));
 const script=`const fs=require('node:fs'),assert=require('node:assert/strict');const path=${JSON.stringify(stateFile)},bytes=Buffer.from('${fileBytes.toString('hex')}','hex'),mode=${JSON.stringify(mode)};if(mode==='absent'){assert(!fs.existsSync(path));assert(!fs.existsSync(path+'.imported'));}if(mode==='create'){assert(!fs.existsSync(path));assert(!fs.existsSync(path+'.imported'));fs.mkdirSync(require('node:path').dirname(path),{recursive:true});fs.writeFileSync(path,bytes,{mode:0o600,flag:'wx'});fs.utimesSync(path,0,0);}if(mode==='retained'){assert.deepEqual(fs.readFileSync(path),bytes);assert(!fs.existsSync(path+'.imported'));}if(mode==='archive'){assert(!fs.existsSync(path));assert.deepEqual(fs.readFileSync(path+'.imported'),bytes);}if(mode==='remove'){for(const p of[path,path+'.imported'])if(fs.existsSync(p)){assert.deepEqual(fs.readFileSync(p),bytes);fs.unlinkSync(p);}}`;
 execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',script],{stdio:'pipe'});
}

/** stopAPI 停止同一归属已证明的 API，以免在测试夹具变更期间存在备份操作。 */
function stopAPI(){execFileSync('docker',['stop',identity.project+'-api-1'],{stdio:'pipe'});}

/** ready 等待真实主 API ping；启动后重新读取本容器 IP，不把旧地址的超时当作终态。 */
async function ready(start=false){
 if(start)execFileSync('docker',['start',identity.project+'-api-1'],{stdio:'pipe'});
 const c=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(c.Image,identity.api);assert.equal(c.Config.Labels['com.docker.compose.project'],identity.project);base='http://'+c.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';
 const deadline=Date.now()+90000;while(Date.now()<deadline){try{const response=await fetch(base+'/api/server/ping',{signal:AbortSignal.timeout(1000)});if(response.status===200)return;}catch{}await new Promise(r=>setTimeout(r,250));}
 throw Error('Owned API readiness timeout');
}

/** keyShape 验证真实随机材料和原 JSON 形状，输出只包含通过/失败，不输出密钥或安装 ID。 */
function keyShape(rows){assert.deepEqual(rows.map(x=>x.key),keyNames);const values=Object.fromEntries(rows.map(x=>[x.key,x.value]));assert(/^[a-f0-9]{64}$/.test(values['encryption-key'].key),'Invalid master key shape');assert(/^[a-f0-9]{64}$/.test(values['session-secret'].secret),'Invalid session key shape');assert(values['encryption-key'].key!==values['session-secret'].secret,'Random keys unexpectedly equal');assert(/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i.test(values['installation-id'].id),'Invalid installation identifier shape');assert.equal(values['state-path'].path,'/data/backups/yucca');}
try{
 await ready();mediaOperation('absent');
 for(const table of ['futo_backups_backends','futo_backups_repositories','futo_backups_jobs','futo_backups_schedule'])assert.equal(sql(`SELECT count(*)FROM ${table};`),'0');
 baselineConfig=configRows();baselineLedger=ledgerRows();keyShape(baselineConfig);assert.deepEqual(baselineLedger.map(x=>x.name),['1793295581871-InitialMigration','1794492929949-InstallationId','1794502867591-MarkDefaultSchedules','1794844179560-RepositoryName']);
 writeFileSync(resolve(output,'private-bootstrap-baseline.json'),JSON.stringify({config:baselineConfig,ledger:baselineLedger}),{mode:0o600});
 assert.equal(sql("SELECT pg_try_advisory_lock(hashtext('futo_backups_module_config'));"),'f');
 const file=resolve(state,'admin.json');if(!existsSync(file)){const credentials={email:runID+'@example.invalid',password:randomBytes(24).toString('base64url'),name:'Isolated bootstrap administrator 1970'};await request('first-administrator','POST','/api/auth/admin-sign-up',201,credentials);writeFileSync(file,JSON.stringify(credentials),{mode:0o600});}
 adminToken=(await request('administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(file,'utf8')))).body.accessToken;
 await request('initial-configuration','GET','/api/futo-backups/config',200,undefined,adminToken);
 stopAPI();assert.equal(sql("SELECT pg_try_advisory_lock(hashtext('futo_backups_module_config'));"),'t');await ready(true);
 await request('after-clean-restart','GET','/api/server/ping',200);
 sameIdentity(configRows(),baselineConfig);assert.deepEqual(ledgerRows(),baselineLedger);assert.equal(sql("SELECT pg_try_advisory_lock(hashtext('futo_backups_module_config'));"),'f');

 const extended=baselineConfig.map(row=>({...row,value:{...row.value,synthetic1970:true}}));
 touched=true;stopAPI();restoreConfig(extended);await ready(true);sameIdentity(configRows(),extended);
 stopAPI();restoreConfig(baselineConfig);await ready(true);sameIdentity(configRows(),baselineConfig);
 observations.push({originalFourMigrationsApplied:true,installationKeyShapeValid:true,restartPreservedAllIdentityMaterial:true,unknownIdentityJSONFieldsPreserved:true,ledgerTimestampsUnchanged:true,moduleLockHeldAndReleased:true});
 // 已有备份状态却缺主密钥：主 API 应继续可用，不能偷偷生成替代主密钥。
 touched=true;stopAPI();sql(`DELETE FROM futo_backups_config WHERE key='encryption-key';INSERT INTO futo_backups_backends(id,configuration)VALUES(${uuid(fixtureBackendId)},'{}');`);await ready(true);
 await request('missing-key-main-api-still-available','GET','/api/server/ping',200);
 assert.equal(sql("SELECT count(*)FROM futo_backups_config WHERE key='encryption-key';"),'0');sameIdentity(configRows(),baselineConfig.filter(x=>x.key!=='encryption-key'));assert.deepEqual(ledgerRows(),baselineLedger);
 stopAPI();sql(`DELETE FROM futo_backups_backends WHERE id=${uuid(fixtureBackendId)};`);restoreConfig(baselineConfig);await ready(true);sameIdentity(configRows(),baselineConfig);
 observations.push({missingMasterKeyWithExistingBackendRefused:true,noReplacementIdentityGenerated:true,mainAPIStayedAvailable:true});
 // 未知未来迁移不能触发降级/伪造账本，且不影响主 API 继续服务。
 stopAPI();sql(`INSERT INTO futo_backups_kysely_migrations(name,timestamp)VALUES('${future}','1970-01-01T00:00:00.000Z');`);await ready(true);
 await request('unknown-ledger-main-api-still-available','GET','/api/server/ping',200);sameIdentity(configRows(),baselineConfig);assert.equal(ledgerRows().length,5);
 stopAPI();sql(`DELETE FROM futo_backups_kysely_migrations WHERE name='${future}';`);await ready(true);assert.deepEqual(ledgerRows(),baselineLedger);
 observations.push({unknownMigrationLedgerRejectedWithoutRewrite:true,identitiesPreservedAfterMigrationFailure:true});
 // 原 config 已存在时，只归档本轮文件；这不是正向 SQLite 数据导入测试。
 stopAPI();mediaOperation('create');await ready(true);await request('already-imported-legacy-main-api','GET','/api/server/ping',200);mediaOperation('archive');sameIdentity(configRows(),baselineConfig);mediaOperation('remove');
 observations.push({alreadyImportedLegacyFileArchivedByteForByte:true,existingIdentityPreserved:true});
 // 损坏旧状态且无 config 时，不得通过生成新身份掩盖导入失败。
 stopAPI();mediaOperation('create');sql('DELETE FROM futo_backups_config;');await ready(true);await request('malformed-legacy-main-api','GET','/api/server/ping',200);assert.equal(configRows().length,0,'Unexpected installation keys after legacy failure');mediaOperation('retained');
 observations.push({malformedUnimportedLegacyGeneratedNoKeys:true,legacyFileRetained:true,positiveLegacyImportClaimed:false});
 stopAPI();mediaOperation('remove');restoreConfig(baselineConfig);await ready(true);await request('recovered-configuration','GET','/api/futo-backups/config',200,undefined,adminToken);sameIdentity(configRows(),baselineConfig);assert.deepEqual(ledgerRows(),baselineLedger);
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{if(touched&&baselineConfig){stopAPI();mediaOperation('remove');sql(`DELETE FROM futo_backups_backends WHERE id=${uuid(fixtureBackendId)};DELETE FROM futo_backups_kysely_migrations WHERE name='${future}';`);restoreConfig(baselineConfig);await ready(true);sameIdentity(configRows(),baselineConfig);assert.deepEqual(ledgerRows(),baselineLedger);}mediaOperation('absent');cleanup={originalInstallationIdentityRestored:true,originalLedgerRestored:true,remainingBackendFixtures:0,remainingLegacyFixtures:0};}catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 writeFileSync(resolve(output,'observations.json'),JSON.stringify(observations,null,2));const summary={kind:'futo_state_bootstrap_http_subset',apiImage:identity.api,workerImage:identity.worker,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Original PostgreSQL migration/installation-state foundation; scheduler/jobs/valid legacy SQLite import and broader FUTO lifecycle remain incomplete'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
