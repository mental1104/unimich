/** 通过独立 HTTP 客户端验证 FUTO 配置读写、权限、持久化与仓库放置；只接受归属明确的隔离栈。 */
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
const runID=`futoconfig1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

const configPath='/api/futo-backups/config';
const configKeys="'throttle','restic-o-rest-connections'";
const preserved=sql(`SELECT COALESCE(json_agg(row_to_json(c)),'[]'::json)FROM(SELECT key,value FROM futo_backups_config WHERE key IN(${configKeys})ORDER BY key)c;`);
writeFileSync(resolve(output,'config-baseline.json'),preserved,{mode:0o600});
const repositoryIds=[];const backendId=randomUUID();let fixtureBackend=false;const observations=[];const adminKeys=[];

/** stored 只读取本专项拥有的两个公开设置，其他安装秘密既不读取也不写入运行证据。 */
function stored(){return JSON.parse(sql(`SELECT COALESCE(json_agg(row_to_json(c)),'[]'::json)FROM(SELECT key,value FROM futo_backups_config WHERE key IN(${configKeys})ORDER BY key)c;`));}

/** invariant 检查原配置完整结构和真实自动值，不用空列表或固定假 CPU 数代替来源。 */
function invariant(value,override){
 assert.deepEqual(Object.keys(value).sort(),['bandwidth','connections']);
 assert.equal(value.connections.override,override);assert.equal(value.connections.min,1);assert.equal(value.connections.max,128);
 assert(value.connections.placements.length>0);
 for(const p of value.connections.placements){assert.equal(Number.isInteger(p.automatic),true);assert(p.automatic>=1);assert.equal(p.effective,override??p.automatic);assert(['cores','well-known','override'].includes(p.source));if(override!==null)assert.equal(p.source,'override');}
 return value;
}

/** waitFor 等待原 worker 精确删除本次 HTTP 创建用户，超时不能当作清理成功。 */
async function waitFor(predicate){const deadline=Date.now()+30000;while(!predicate()){assert(Date.now()<deadline,'Original worker cleanup timed out');await new Promise(resolve=>setTimeout(resolve,250));}}
try{
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 const initial=(await request('initial-get','GET',configPath,200,undefined,adminToken)).body;
 const credentials={email:runID+'@example.invalid',password:'SyntheticFuto1970!',name:'Futo configuration 1970'};
 const user=(await request('create-user','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);
 const token=(await request('login-user','POST','/api/auth/login',201,credentials)).body.accessToken;
 const adminKey=(await request('admin-minimal-key','POST','/api/api-keys',201,{name:runID,permissions:['user.read']},adminToken)).body;
 adminKeys.push(adminKey.apiKey.id);
 const adminAll=(await request('admin-all-key','POST','/api/api-keys',201,{name:runID,permissions:['all']},adminToken)).body;adminKeys.push(adminAll.apiKey.id);
 const memberKey=(await request('member-all-key','POST','/api/api-keys',201,{name:runID,permissions:['all']},token)).body;
 for(const method of ['GET','PUT']){
  const body=method==='PUT'?{}:undefined;
  await request('anonymous-'+method,method,configPath,401,body);
  await request('member-'+method,method,configPath,403,body,token);
  await request('member-key-'+method,method,configPath,403,body,undefined,{'x-api-key':memberKey.secret});
  await request('admin-minimal-key-'+method,method,configPath,403,body,undefined,{'x-api-key':adminKey.secret});
  await request('admin-all-key-'+method,method,configPath,200,body,undefined,{'x-api-key':adminAll.secret});
 }
 const baseline=await request('unknown-fields-ignored','PUT',configPath,200,{extra:true},adminToken);assert.deepEqual(baseline.body,initial);
 for(const value of [1,128,7]){const response=(await request('override-'+value,'PUT',configPath,200,{connections:value},adminToken)).body;invariant(response,value);assert.equal(sql("SELECT value->>'connections'FROM futo_backups_config WHERE key='restic-o-rest-connections';"),String(value));}
 invariant((await request('override-reset','PUT',configPath,200,{connections:null},adminToken)).body,null);assert.equal(sql("SELECT count(*)FROM futo_backups_config WHERE key='restic-o-rest-connections';"),'0');
 const bandwidth={bytesPerSec:123456,quietHours:'23:59-00:00'};
 const changed=(await request('bandwidth-set','PUT',configPath,200,{bandwidth:{...bandwidth,ignored:true},connections:3},adminToken)).body;invariant(changed,3);assert.deepEqual(changed.bandwidth,bandwidth);assert.deepEqual(stored(),[{key:'restic-o-rest-connections',value:{connections:3}},{key:'throttle',value:bandwidth}]);
 assert.deepEqual((await request('bandwidth-readback','GET',configPath,200,undefined,adminToken)).body,changed);

 execFileSync('docker',['restart',identity.project+'-api-1'],{stdio:'pipe'});
 const restarted=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(restarted.Image,identity.api);base='http://'+restarted.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';
 const readyDeadline=Date.now()+60000;let ready=false;
 while(Date.now()<readyDeadline){try{const response=await fetch(base+'/api/server/ping',{signal:AbortSignal.timeout(1000)});if(response.status===200){ready=true;break;}}catch{}await new Promise(resolve=>setTimeout(resolve,250));}assert(ready,'Owned API did not become ready after restart');
 assert.deepEqual((await request('restart-config-persistence','GET',configPath,200,undefined,adminToken)).body,changed);
 const simplified=(await request('bandwidth-replace','PUT',configPath,200,{bandwidth:{bytesPerSec:0}},adminToken)).body;assert.deepEqual(simplified.bandwidth,{bytesPerSec:0});assert.equal(simplified.connections.override,3);
 const before=JSON.stringify(stored());
 const invalid=[['array',[]],['null-bandwidth',{bandwidth:null}],['missing-rate',{bandwidth:{}}],['rate-string',{bandwidth:{bytesPerSec:'4'}}],['rate-null',{bandwidth:{bytesPerSec:null}}],['rate-negative',{bandwidth:{bytesPerSec:-1}}],['rate-fraction',{bandwidth:{bytesPerSec:1.5}}],['rate-unsafe',{bandwidth:{bytesPerSec:9007199254740992}}],['quiet-invalid',{bandwidth:{bytesPerSec:1,quietHours:'24:00-00:00'}}],['quiet-null',{bandwidth:{bytesPerSec:1,quietHours:null}}],['connections-zero',{connections:0}],['connections-large',{connections:129}],['connections-string',{connections:'4'}],['connections-fraction',{connections:1.5}],['connections-null-array',{connections:[]}],['all-invalid',{bandwidth:{bytesPerSec:-1,quietHours:'bad'},connections:129}]];
 for(const[label,body]of invalid){await request('invalid-'+label,'PUT',configPath,400,body,adminToken);assert.equal(JSON.stringify(stored()),before);}
 await request('after-invalid','GET',configPath,200,undefined,adminToken);
 // 以下只是受控 SQL 仓库放置夹具，不声称完成后端注册、云连接或真实备份生命周期。
 assert.equal(sql('SELECT count(*)FROM futo_backups_repositories;'),'0');
 sql(`INSERT INTO futo_backups_backends(id,configuration)VALUES(${uuid(backendId)},'{}');`);fixtureBackend=true;
 for(const[site,cluster]of [[null,null],['unknown-1970',null],['unknown-1970','unknown-cluster-1970'],['unknown-1970','unknown-cluster-1970']]){const id=randomUUID();repositoryIds.push(id);const encode=value=>value===null?'NULL':`convert_from(decode('${Buffer.from(value).toString('hex')}','hex'),'UTF8')`;sql(`INSERT INTO futo_backups_repositories(id,"remoteId","backendId","siteCode","storageClusterCode",name)VALUES(${uuid(id)},'synthetic-placement',${uuid(backendId)},${encode(site)},${encode(cluster)},'${runID}');`);}
 const placed=invariant((await request('repository-placements','GET',configPath,200,undefined,adminToken)).body,3);assert.deepEqual(placed.connections.placements.map(p=>[p.siteCode,p.storageClusterCode]),[[null,null],['unknown-1970',null],['unknown-1970','unknown-cluster-1970']]);
 invariant((await request('repository-automatic','PUT',configPath,200,{connections:null},adminToken)).body,null);
 observations.push({restartPreservedConfig:true,invalidRequestsPersistedNoChanges:true,bandwidthWholeReplacement:true,overrideNullDeletesOriginalKey:true,placementsDeduplicated:3,administratorAllScopeRequired:true,memberAllScopeDenied:true});

}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{
  for(const id of adminKeys)await request('cleanup-admin-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);
  if(repositoryIds.length)sql(`DELETE FROM futo_backups_repositories WHERE id IN(${repositoryIds.map(uuid).join(',')});`);
  if(fixtureBackend)sql(`DELETE FROM futo_backups_backends WHERE id=${uuid(backendId)};`);
  const saved=JSON.parse(preserved);for(const row of saved)assert(['throttle','restic-o-rest-connections'].includes(row.key));
  sql(`DELETE FROM futo_backups_config WHERE key IN(${configKeys});`);
  for(const row of saved){const hex=Buffer.from(JSON.stringify(row.value)).toString('hex');sql(`INSERT INTO futo_backups_config(key,value)VALUES('${row.key}',convert_from(decode('${hex}','hex'),'UTF8')::jsonb);`);}
  // 原进程带宽是缓存状态；通过公开 PUT 恢复，再精确还原缺失键，保证两种基线同时恢复。
  const throttle=saved.find(r=>r.key==='throttle')?.value??{bytesPerSec:0};if(adminToken)await request('restore-bandwidth-cache','PUT',configPath,200,{bandwidth:throttle},adminToken);
  if(!saved.some(r=>r.key==='throttle'))sql("DELETE FROM futo_backups_config WHERE key='throttle';");
  for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor(()=>sql(`SELECT count(*)FROM "user"WHERE id=${uuid(user.id)};`)==='0');}
  assert.deepEqual(stored(),JSON.parse(preserved));assert.equal(sql(`SELECT count(*)FROM futo_backups_repositories WHERE "backendId"=${uuid(backendId)};`),'0');assert.equal(sql(`SELECT count(*)FROM futo_backups_backends WHERE id=${uuid(backendId)};`),'0');
  cleanup={remainingUsers:0,remainingRepositoryFixtures:0,remainingBackendFixtures:0,originalConfigRestored:true};
 }catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 writeFileSync(resolve(output,'observations.json'),JSON.stringify(observations,null,2));
 const summary={kind:'futo_configuration_http_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
