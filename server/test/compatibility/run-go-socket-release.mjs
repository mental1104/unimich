/** 通过独立 HTTP 客户端验证真实 Socket.IO 连接、用户房间、原 worker 广播与撤权；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {createRequire} from 'node:module';
import {fileURLToPath} from 'node:url';

const state=resolve(process.argv[2]??'');
assert(process.argv.length===3,'Only owned state argument is accepted');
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
const base=`http://${network.IPAddress}:2283`;
const runID=`releasesocket1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

const require=createRequire(resolve(repository,'e2e/package.json')),{io}=require('socket.io-client');const sockets=[],frames=[],cases=[];const compose=readFileSync(state+'/compose.json','utf8');let config;const configRow=sql("SELECT coalesce((SELECT json_build_object('present',true,'value',value)FROM system_metadata WHERE key='system-config'),'{\"present\":false}'::json)");const metadataRow=sql("SELECT coalesce((SELECT json_build_object('present',true,'value',value)FROM system_metadata WHERE key='version-check-state'),'{\"present\":false}'::json)");writeFileSync(output+'/private-config-before.json',configRow,{mode:0o600});writeFileSync(output+'/metadata-before.json',metadataRow);const reference=JSON.parse(readFileSync(repository+'/server/go-api/internal/application/testdata-release-reference.json'));
/** metadata 只修改所属测试库的公开版本状态；undefined删除该行，其余值按JSON原样写入。 */
function metadata(value){if(value===undefined)sql("DELETE FROM system_metadata WHERE key='version-check-state'");else sql(`INSERT INTO system_metadata(key,value)VALUES('version-check-state',convert_from(decode('${Buffer.from(JSON.stringify(value)).toString('base64')}','base64'),'UTF8')::jsonb)ON CONFLICT(key)DO UPDATE SET value=excluded.value`);}
/** open 在连接前记录所有通知及错误/断开，token只留在内存，不写入证据。 */
function open(role,token){const peer=io(base,{path:'/api/socket.io',transports:['websocket'],forceNew:true,reconnection:false,autoConnect:false,extraHeaders:{Authorization:'Bearer '+token}});peer.onAny((event,...args)=>frames.push({role,event,args:redact(args)}));peer.on('disconnect',reason=>frames.push({role,event:'disconnect',reason}));sockets.push(peer);return peer;}
/** until 有界等待实际帧，不重试任何写入或连接；失败时保留原始已收到通知。 */
async function until(test,label){const end=Date.now()+5000;while(!test()){assert(Date.now()<end,'Missing release event: '+label);await new Promise(resolve=>setTimeout(resolve,20));}}
/** configure 经公开管理API更新开关/渠道，先放入新鲜元数据让原worker跳过外部版本检查。 */
async function configure(enabled,channel='stable'){metadata({checkedAt:new Date().toISOString(),releaseVersion:'3.4.3'});await request('configure-'+enabled+'-'+channel,'PUT','/api/admin/config',200,{...config,newVersionCheck:{...config.newVersionCheck,enabled,channel}},adminToken);await new Promise(resolve=>setTimeout(resolve,80));}
/** connectCase 新建本人连接，原既有本人连接也应收到版本/发布；其他用户不应收到任何一帧。 */
async function connectCase(label,actor,other,metadataValue,expected){metadata(metadataValue);const start=frames.length,peer=open(label,actor.accessToken);peer.connect();await until(()=>frames.slice(start).some(v=>v.role===label&&v.event==='on_server_version'),label+' version');if(expected==='error'){await until(()=>frames.slice(start).some(v=>v.role===label&&v.event==='disconnect'),label+' disconnect');assert.deepEqual(frames.slice(start).find(v=>v.role===label&&v.event==='error').args,['unauthorized']);}else if(expected){await until(()=>frames.slice(start).filter(v=>v.event==='on_new_release'&&[label,actor.role].includes(v.role)).length===2,label+' notification');}await new Promise(resolve=>setTimeout(resolve,120));const observed=frames.slice(start).filter(v=>['on_server_version','on_new_release','error'].includes(v.event));assert(!observed.some(v=>v.role===other.role),'Cross-user version notification leak');const released=observed.filter(v=>v.event==='on_new_release');if(expected&&expected!=='error'){assert.equal(released.length,2);for(const event of released)assert.deepEqual(event.args,[expected]);}else assert.equal(released.length,0);const incoming=observed.filter(v=>v.role===label);assert.equal(incoming[0].event,'on_server_version');if(expected==='error')assert.equal(incoming[1].event,'error');else assert(!incoming.some(v=>v.event==='error'));cases.push({label,metadata:metadataValue??null,expectedError:expected==='error',notification:expected&&expected!=='error'?expected:null,events:observed,otherUserIsolated:true});writeFileSync(output+'/cases.json',JSON.stringify(cases,null,2));peer.disconnect();}
try{
 assert.equal(sql('SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM album),(SELECT count(*)FROM public."user"WHERE NOT "isAdmin")'),'0|0|0');adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(state+'/admin.json')))).body.accessToken;config=(await request('baseline-config','GET','/api/admin/config',200,undefined,adminToken)).body;const actors=[];
 for(const role of['owner','other']){const credentials={email:runID+'-'+role+'@example.invalid',password:randomBytes(24).toString('hex'),name:role,shouldChangePassword:false};const user=(await request('create-'+role,'POST','/api/admin/users',201,credentials,adminToken)).body;user.group=sql(`SELECT "clusterGroupId" FROM public."user"WHERE id=${uuid(user.id)}`);uuid(user.group);users.push({id:user.id,group:user.group});actors.push({role,...(await request('login-'+role,'POST','/api/auth/login',201,credentials)).body});}const[a,b]=actors;await configure(false);for(const actor of actors){const peer=open(actor.role,actor.accessToken);peer.connect();await until(()=>frames.some(v=>v.role===actor.role&&v.event==='on_server_version'),actor.role+' initial');}await connectCase('disabled-with-state',a,b,{checkedAt:new Date().toISOString(),releaseVersion:'4.0.0'},null);
 for(const channel of['stable','releaseCandidate']){await configure(true,channel);await connectCase(channel+'-no-state',a,b,undefined,null);for(const version of['3.4.1','3.4.2','3.4.3','3.4.2-rc.1','3.4.3-rc.1','3.5.0-beta.2','4.0.0-rc.1','v4.0.0','3.4.3-rc.foo','broken']){const sample=reference.cases.find(v=>v.channel===channel&&v.releaseVersion===version);assert(sample);const checkedAt=new Date().toISOString(),value={checkedAt,releaseVersion:version},expected=sample.accepted?{...sample.value,checkedAt}:'error';await connectCase(channel+'-'+version,a,b,value,expected);}}
 await connectCase('empty-metadata',a,b,{},'error');for(const[label,value]of [['null-state',null],['false-state',false],['zero-state',0],['empty-string-state',''],['array-state',[]]])await connectCase(label,a,b,value,label==='array-state'?'error':null);const checkedAtMissing=reference.cases.find(v=>v.channel==='releaseCandidate'&&v.releaseVersion==='3.4.3').value,missingExpected={...checkedAtMissing};delete missingExpected.checkedAt;await connectCase('checkedAt-missing',a,b,{releaseVersion:'3.4.3'},missingExpected);await connectCase('checkedAt-null',a,b,{releaseVersion:'3.4.3',checkedAt:null},{...missingExpected,checkedAt:null});writeFileSync(output+'/user-fixtures.json',JSON.stringify(users,null,2));
}catch(error){failure={message:error.message};}
finally{for(const socket of sockets)socket.disconnect();writeFileSync(output+'/socket-frames.json',JSON.stringify(frames,null,2));try{if(adminToken&&config)await request('restore-config','PUT','/api/admin/config',200,config,adminToken);for(const[key,saved]of [['system-config',JSON.parse(configRow)],['version-check-state',JSON.parse(metadataRow)]]){if(saved.present)sql(`INSERT INTO system_metadata(key,value)VALUES('${key}',convert_from(decode('${Buffer.from(JSON.stringify(saved.value)).toString('base64')}','base64'),'UTF8')::jsonb)ON CONFLICT(key)DO UPDATE SET value=excluded.value`);else sql(`DELETE FROM system_metadata WHERE key='${key}'`);}for(const user of users)await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);if(users.length){const ids=users.map(v=>uuid(v.id)).join(',');await until(()=>sql(`SELECT count(*)FROM public."user"WHERE id IN(${ids})`)==='0','owned user cleanup');for(const user of users)sql(`DELETE FROM cluster_group g WHERE g.id=${uuid(user.group)}AND NOT EXISTS(SELECT 1 FROM public."user"u WHERE u."clusterGroupId"=g.id)AND NOT EXISTS(SELECT 1 FROM person_group p WHERE p."clusterGroupId"=g.id)`);}assert.equal(readFileSync(state+'/compose.json','utf8'),compose);assert.equal(sql("SELECT coalesce((SELECT json_build_object('present',true,'value',value)FROM system_metadata WHERE key='system-config'),'{\"present\":false}'::json)"),configRow);assert.equal(sql("SELECT coalesce((SELECT json_build_object('present',true,'value',value)FROM system_metadata WHERE key='version-check-state'),'{\"present\":false}'::json)"),metadataRow);cleanup={usersRemaining:0,configRestored:true,metadataRestored:true,composeUnchanged:true};}catch(error){failure??={message:error.message};cleanup={error:error.message};}writeFileSync(output+'/user-fixtures.json',JSON.stringify(users,null,2));const summary={kind:'socket_connect_release_notification',runID,apiImage:identity.api,clientSHA256:createHash('sha256').update(readFileSync(fileURLToPath(import.meta.url))).digest('hex'),requests:records.length,cases:cases.length,frames:frames.length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Connect-time release/version notifications, selected metadata/semver/config/error/isolation cases; heartbeat/load/multi-API and full Socket.IO gate remain incomplete'};writeFileSync(output+'/summary.json',JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;}
