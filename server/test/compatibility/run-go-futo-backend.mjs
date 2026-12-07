/** 验证真实 FUTO 后端、提供方及独立 Socket.IO；只接受归属明确的隔离栈。 */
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
const runID=`futobackend1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
import {createServer}from'node:http';import{createRequire}from'node:module';
const require=createRequire(resolve(repository,'e2e/package.json'));const{io}=require('socket.io-client');
const gateway=JSON.parse(execFileSync('docker',['network','inspect',network.NetworkID]))[0].IPAM.Config[0].Gateway;assert(gateway);
const path='/api/futo-backups/backend',cloudId='d0368cdd-39ae-40e1-91d6-d81815c65c7e';
const fixtureIds=[],adminKeys=[],sockets=[],frames=[],calls=[],observations=[],aliases={};const cookie=randomBytes(20).toString('hex');let providerRoot,redirectRoot,telemetryEnabled=false;
const savedTelemetry=sql("SELECT count(*)FROM futo_backups_config WHERE key='telemetry';");
/** waitFor 等待真实事件/worker 终态，不将观察超时记作业务成功。 */
async function waitFor(predicate,label,ms=10000){const deadline=Date.now()+ms;while(!predicate()){assert(Date.now()<deadline,label+' timed out');await new Promise(r=>setTimeout(r,25));}}
/** providerRequest 在隔离 bridge 提供真实 HTTP 替身；只记录 Cookie 是否正确，不记录凭据原值。 */
async function providerRequest(req,res){const chunks=[];for await(const c of req)chunks.push(c);const body=Buffer.concat(chunks).toString(),mode=req.url.split('/')[1];calls.push({method:req.method,path:req.url,mode,cookieValid:req.headers.cookie==='yucca-access-token='+cookie,cookieAbsent:req.headers.cookie===undefined,acceptJSON:req.headers.accept==='application/json',accept:req.headers.accept??null,body:body?JSON.parse(body):null});
 if(req.url.endsWith('/api/metrics/submit/log')){res.writeHead(mode==='telemetry-fail'?503:204,{'content-type':'application/json'});res.end(mode==='telemetry-fail'?'{"message":"Synthetic failure"}':undefined);return;}
 if(mode==='cross-back'){res.writeHead(302,{location:redirectRoot+'/bounce/api/auth'});res.end();return;}if(mode==='bounce'){res.writeHead(302,{location:providerRoot+'/return-target/api/auth'});res.end();return;}if(mode==='loop'){res.writeHead(302,{location:providerRoot+'/loop/api/auth'});res.end();return;}
 if(mode==='redirect'||mode==='cross'){res.writeHead(302,{location:(mode==='cross'?redirectRoot+'/redirect-target':providerRoot+'/ok')+'/api/auth'});res.end();return;}
 if(mode==='drop'){req.socket.destroy();return;}if(mode==='text'){res.writeHead(200,{'content-type':'text/plain'});res.end('Synthetic text');return;}if(mode==='denied-text'){res.writeHead(403,{'content-type':'text/plain'});res.end('Synthetic denied');return;}if(mode==='bad-json'){res.writeHead(200,{'content-type':'application/json'});res.end('{');return;}if(mode==='empty'){res.writeHead(204,{'content-type':'application/json'});res.end();return;}
 const status=mode==='denied'?401:mode==='partial'?206:200;res.writeHead(status,{'content-type':'application/json','x-synthetic':'original-headers-object'});res.end(JSON.stringify(status===401?{message:'Synthetic account disabled'}:status===206?{partial:true}:{features:{'support-log-streaming':false}}));}
const provider=createServer(providerRequest),redirectProvider=createServer(providerRequest);await new Promise((resolve,reject)=>{provider.once('error',reject);provider.listen(0,gateway,resolve)});providerRoot='http://'+gateway+':'+provider.address().port;await new Promise((resolve,reject)=>{redirectProvider.once('error',reject);redirectProvider.listen(0,gateway,resolve)});redirectRoot='http://'+gateway+':'+redirectProvider.address().port;
/** seed 添加明确的 SQL 配置夹具，不声称完成云授权/S3 配置/备份。 */
function seed(label,configuration,id=randomUUID()){fixtureIds.push(id);aliases[id]='<fixture:'+label+'>';const hex=Buffer.from(JSON.stringify(configuration)).toString('hex');sql(`INSERT INTO futo_backups_backends(id,configuration)VALUES(${uuid(id)},convert_from(decode('${hex}','hex'),'UTF8')::jsonb);`);return id;}
/** socketClient 使用真实 socket.io-client，HTTP 凭据只留内存，事件原名/参数进入证据。 */
async function socketClient(label,headers={},channel='/api/futo-backups/socket.io',accepted=true){const client=io(base,{path:channel,transports:['websocket'],extraHeaders:headers,reconnection:false,timeout:5000});sockets.push(client);client.onAny((name,...args)=>frames.push({label,name,args}));let connected=false,ended=false;client.on('connect',()=>{connected=true});client.on('disconnect',()=>{ended=true});client.on('connect_error',()=>{ended=true});await waitFor(()=>accepted?connected:ended,'socket '+label);assert.equal(client.connected,accepted);return client;}
/** noFiles 独立核验唯一合成根目录没有被后端创建/在线检查创建或写入。 */
function noFiles(){execFileSync('docker',['exec',identity.project+'-worker-1','node','-e',`require('node:assert/strict').equal(require('node:fs').existsSync('/data/${runID}'),false)`],{stdio:'pipe'});const changes=execFileSync('docker',['diff',identity.project+'-api-1'],{encoding:'utf8'});assert(!changes.includes(runID),'Synthetic backend path appeared in API filesystem');}
/** create 经公开 HTTP 保存原路径，独立 SQL 核验并等待两个管理员接收精确 JSON 事件名。 */
async function create(label,localPath){const b=(await request('create-'+label,'POST',path+'/local',201,{path:localPath,ignored:true},adminToken)).body.backend;fixtureIds.push(b.id);aliases[b.id]='<created:'+label+'>';assert.deepEqual(b,{type:'local',id:b.id,description:localPath,isOnline:true});assert.deepEqual(JSON.parse(sql(`SELECT configuration FROM futo_backups_backends WHERE id=${uuid(b.id)};`)),{type:'local',path:localPath});const name=JSON.stringify({type:'BackendCreate',backend:b});await waitFor(()=>['admin','admin-key'].every(label=>frames.some(f=>f.label===label&&f.name===name)),'BackendCreate '+label);for(const frame of frames.filter(f=>f.name===name))assert.deepEqual(frame.args,[]);return b;}
try{
 assert.equal(sql('SELECT count(*)FROM futo_backups_backends;'),'0');assert.equal(savedTelemetry,'0');noFiles();adminToken=(await request('administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;assert.deepEqual((await request('empty-backends','GET',path,200,undefined,adminToken)).body,{backends:[]});
 const credentials={email:runID+'@example.invalid',password:'SyntheticBackend1970!',name:'Backend isolation 1970'},user=(await request('create-user','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const token=(await request('login-user','POST','/api/auth/login',201,credentials)).body.accessToken;
 const min=(await request('administrator-minimal-key','POST','/api/api-keys',201,{name:runID,permissions:['user.read']},adminToken)).body;adminKeys.push(min.apiKey.id);const all=(await request('administrator-all-key','POST','/api/api-keys',201,{name:runID,permissions:['all']},adminToken)).body;adminKeys.push(all.apiKey.id);const memberKey=(await request('member-all-key','POST','/api/api-keys',201,{name:runID,permissions:['all']},token)).body;
 for(const[method,url]of[['GET',path],['POST',path+'/local']]){const body=method==='POST'?{path:'/data/'+runID+'/denied'}:undefined;await request('anonymous-'+method,method,url,401,body);await request('member-'+method,method,url,403,body,token);await request('member-key-'+method,method,url,403,body,undefined,{'x-api-key':memberKey.secret});await request('administrator-minimal-'+method,method,url,403,body,undefined,{'x-api-key':min.secret});}
 await socketClient('admin',{Authorization:'Bearer '+adminToken});await socketClient('admin-key',{'x-api-key':all.secret});await socketClient('anonymous',{},undefined,false);await socketClient('member',{Authorization:'Bearer '+token},undefined,false);await socketClient('minimal-key',{'x-api-key':min.secret},undefined,false);await socketClient('photo-channel',{Authorization:'Bearer '+adminToken},'/api/socket.io');
 for(const[label,localPath]of[['empty',''],['relative','../'+runID+'/relative'],['missing','/data/'+runID+'/missing'],['special','/data/'+runID+'/中文<&>\nseparator\u2028literal\\u2028']])await create(label,localPath);noFiles();
 const before=sql('SELECT count(*)FROM futo_backups_backends;');for(const[label,body]of[['missing',{}],['null',{path:null}],['number',{path:4}],['array',{path:[]}],['object',{path:{}}],['root-array',[]]])await request('invalid-'+label,'POST',path+'/local',400,body,adminToken);await request('invalid-nul-storage','POST',path+'/local',500,{path:'synthetic1970\u0000'},adminToken);assert.equal(sql('SELECT count(*)FROM futo_backups_backends;'),before);const locals=(await request('local-backends','GET',path,200,undefined,adminToken)).body;assert.equal(locals.backends.length,4);assert(locals.backends.every(x=>x.isOnline));assert.equal(calls.length,0);
 seed('s3',{type:'s3',endpoint:providerRoot+'/s3-no-probe'});seed('local-no-path',{type:'local'});seed('local-null-path',{type:'local',path:null});
 const modes=['ok','denied','denied-text','partial','bad-json','text','empty','redirect','cross','cross-back','loop','drop'],clouds={};for(const mode of modes)clouds[mode]=seed(mode,{type:'yucca',url:providerRoot+'/'+mode,accessToken:cookie});clouds.emptyURL=seed('empty-url',{type:'yucca',url:'',accessToken:cookie});clouds.userinfo=seed('url-userinfo',{type:'yucca',url:providerRoot.replace('http://','http://synthetic1970:blocked@')+'/userinfo-no-probe',accessToken:cookie});seed('telemetry-cloud',{type:'yucca',url:providerRoot+'/telemetry',accessToken:cookie},cloudId);
 const rows=(await request('all-backends','GET',path,200,undefined,adminToken)).body.backends;for(const mode of modes){const b=rows.find(x=>x.id===clouds[mode]);assert(b);assert.equal(b.isOnline,!['denied','denied-text','partial','bad-json','loop','drop'].includes(mode),mode);}
 assert.deepEqual(rows.find(x=>x.id===clouds.denied).error,{status:401,data:{message:'Synthetic account disabled'},headers:{}});assert.deepEqual(rows.find(x=>x.id===clouds['denied-text']).error,{status:403,data:'Synthetic denied',headers:{}});assert.deepEqual(rows.find(x=>x.id===clouds.partial).error,{status:206,data:{partial:true},headers:{}});for(const mode of ['bad-json','loop','drop'])assert.deepEqual(rows.find(x=>x.id===clouds[mode]).error,{});assert.equal(rows.find(x=>x.id===clouds.emptyURL).description,'FUTO Backups');assert.deepEqual(rows.find(x=>x.id===clouds.emptyURL).error,{});
 assert(calls.some(c=>c.mode==='redirect-target'));assert(calls.filter(c=>['redirect-target','bounce','return-target'].includes(c.mode)).every(c=>c.cookieAbsent));assert(calls.some(c=>c.mode==='return-target'));assert.equal(calls.filter(c=>c.mode==='loop').length,21);assert(!calls.some(c=>c.mode==='userinfo-no-probe'));assert.deepEqual(rows.find(x=>x.id===clouds.userinfo).error,{});assert(calls.filter(c=>c.method==='GET'&&!['redirect-target','bounce','return-target'].includes(c.mode)).every(c=>c.cookieValid&&c.acceptJSON));assert(!calls.some(c=>c.mode==='s3-no-probe'));
 await create('telemetry-disabled','/data/'+runID+'/telemetry-disabled');await new Promise(r=>setTimeout(r,250));assert.equal(calls.filter(x=>x.method==='POST').length,0);sql("INSERT INTO futo_backups_config(key,value)VALUES('telemetry','{\"level\":\"full\"}');");telemetryEnabled=true;
 const audited=await create('telemetry-enabled','/data/'+runID+'/telemetry-enabled');await waitFor(()=>calls.some(x=>x.method==='POST'&&x.body?.data?.backendId===audited.id),'opt-in telemetry');const audit=calls.find(x=>x.method==='POST'&&x.body?.data?.backendId===audited.id);assert(audit.cookieValid);assert.equal(audit.accept,'*/*');assert.deepEqual(audit.body,{summary:'Created backend',data:{backendId:audited.id,type:'local',version:'1.18.1'}});
 const configHex=Buffer.from(JSON.stringify({type:'yucca',url:providerRoot+'/telemetry-fail',accessToken:cookie})).toString('hex');sql(`UPDATE futo_backups_backends SET configuration=convert_from(decode('${configHex}','hex'),'UTF8')::jsonb WHERE id=${uuid(cloudId)};`);const retained=await create('telemetry-failure','/data/'+runID+'/telemetry-failure');await waitFor(()=>calls.some(x=>x.method==='POST'&&x.body?.data?.backendId===retained.id),'failed telemetry');assert.equal(sql(`SELECT count(*)FROM futo_backups_backends WHERE id=${uuid(retained.id)};`),'1');
 seed('unknown-type',{type:'synthetic-invalid-1970'});await request('stored-unknown-type','GET',path,500,undefined,adminToken);noFiles();await new Promise(r=>setTimeout(r,200));assert(!frames.some(f=>f.label==='photo-channel'&&f.name.startsWith('{"type":"BackendCreate"')));assert(!frames.some(f=>['anonymous','member','minimal-key'].includes(f.label)&&f.name.startsWith('{"type":"BackendCreate"')));
 observations.push({localPathsStoredUnmodified:true,noDirectoriesCreated:true,localAndS3OnlineChecksPerformNoIO:true,providerCookieAndAcceptVerified:true,crossOriginCookieRemoved:true,cookieNotRestoredAfterCrossOriginRoundTrip:true,redirectLimitVerified:true,URLUserinfoRejectedBeforeNetwork:true,originalSDKSuccessStatusesPreserved:true,optInTelemetryOnly:true,telemetryFailureDidNotRollbackBackend:true,telemetryContainsNoLocalPath:true,backendEventsHaveNoDataArguments:true,ordinaryChannelIsolated:true,deniedClientsReceivedNoBackendEvents:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 for(const socket of sockets)socket.disconnect();
 try{if(telemetryEnabled)sql("DELETE FROM futo_backups_config WHERE key='telemetry';");if(fixtureIds.length)sql(`DELETE FROM futo_backups_backends WHERE id IN(${fixtureIds.map(uuid).join(',')});`);for(const id of adminKeys)await request('cleanup-administrator-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor(()=>sql(`SELECT count(*)FROM "user"WHERE id=${uuid(user.id)};`)==='0','worker deletion',30000);}assert.equal(sql('SELECT count(*)FROM futo_backups_backends;'),'0');assert.equal(savedTelemetry,'0');assert.equal(sql("SELECT count(*)FROM futo_backups_config WHERE key='telemetry';"),'0');noFiles();cleanup={remainingUsers:0,remainingBackendFixtures:0,remainingAdminKeys:0,telemetryBaselineRestored:true,noLocalDirectoriesCreated:true};}catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 await new Promise(resolve=>provider.close(resolve));await new Promise(resolve=>redirectProvider.close(resolve));writeFileSync(resolve(output,'aliases.json'),JSON.stringify({backendIds:aliases,runID,providerRoot,redirectRoot},null,2));writeFileSync(resolve(output,'frames.json'),JSON.stringify(frames,null,2));writeFileSync(resolve(output,'provider.json'),JSON.stringify(calls,null,2));writeFileSync(resolve(output,'observations.json'),JSON.stringify(observations,null,2));const summary={kind:'futo_backend_http_protocol_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Real HTTP persistence/list, controlled provider faults/redirect/telemetry, real FUTO Socket.IO; cloud/S3 authorization/repositories/Restic not claimed'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
