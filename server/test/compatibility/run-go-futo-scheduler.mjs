/** 验证真实计划 CRUD、定时触发与活动备份去重；仅允许自有隔离栈；只接受归属明确的隔离栈。 */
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
const runID=`futoscheduler1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let cleanup;let adminToken;let unknownOutcome=false;

/** redact 递归隐藏 value 中的会话和密钥字符串，保留正文结构供独立评审；布尔密码状态保留。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

/** 对 method/path 发起实际请求并严格核对 status；body 为协议 DTO，token 为本次内存会话。
 * 返回解析正文和响应头；只保存状态、标签与正文摘要，不把登录或密钥凭据写入证据。
 */
async function request(label,method,path,status,body,token,headers={}){
 const h={...headers};if(token)h.Authorization=`Bearer ${token}`;if(body!==undefined)h['content-type']='application/json';
 let response;try{response=await fetch(base+path,{method,headers:h,body:body===undefined?undefined:JSON.stringify(body),redirect:'manual',signal:AbortSignal.timeout(30000)});}catch(error){unknownOutcome=true;throw error;}
 let bytes;try{bytes=Buffer.from(await response.arrayBuffer());}catch(error){unknownOutcome=true;throw error;}const value=bytes.length?(response.headers.get("content-type")?.includes("json")?JSON.parse(bytes.toString()):bytes.toString()):null;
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
import{createServer}from'node:http';import{createRequire}from'node:module';const require=createRequire(resolve(repository,'e2e/package.json'));const{io}=require('socket.io-client');
const path='/api/futo-backups/schedule',aliases={},scheduleIDs=[],adminKeys=[],sockets=[],frames=[],calls=[],observations=[],ids={backend:randomUUID(),repo:randomUUID(),repo2:randomUUID()},cookie=randomBytes(20).toString('hex');let adminUser,mode='normal',fixturesOwned=false;for(const[k,v]of Object.entries(ids))aliases[v]='<'+k+'>';
const gateway=JSON.parse(execFileSync('docker',['network','inspect',network.NetworkID]))[0].IPAM.Config[0].Gateway;
/** provider 接收实际 skipped 指标，仅保存认证相等性与公开载荷，不输出 Cookie。 */
async function provider(req,res){let chunks=[];for await(const c of req)chunks.push(c);calls.push({method:req.method,path:req.url,cookieValid:req.headers.cookie==='yucca-access-token='+cookie,body:JSON.parse(Buffer.concat(chunks).toString())});res.writeHead(200,{'content-type':'application/json'});res.end('{}');}
const server=createServer(provider);await new Promise((yes,no)=>{server.once('error',no);server.listen(0,gateway,yes)});const providerRoot='http://'+gateway+':'+server.address().port;
/** valueSQL 安全构造本轮受控 JSON 夹具表达式，不插值 shell。 */
function valueSQL(v){return `convert_from(decode('${Buffer.from(JSON.stringify(v)).toString('hex')}','hex'),'UTF8')::jsonb`;}
/** until 等待真实协议/SQL 结果，超时不重启或假定操作已停止。 */
async function until(read,check,label,timeout=30000){const end=Date.now()+timeout;while(Date.now()<end){const v=await read();if(check(v))return v;await new Promise(r=>setTimeout(r,30));}throw Error(label+' timed out');}
/** capture 建立实际独立 FUTO/照片频道连接，保留原 JSON 事件名与零参数。 */
async function capture(label,channel='/api/futo-backups/socket.io'){const socket=io(base,{path:channel,transports:['websocket'],extraHeaders:{Authorization:'Bearer '+adminToken},reconnection:false,timeout:5000});sockets.push(socket);socket.onAny((name,...args)=>{if(name.startsWith('{"type":"Schedule')||name.startsWith('{"type":"Job'))frames.push({label,name,args});});await until(()=>socket.connected,v=>v,'socket '+label);}
/** eventCount 只统计本轮指定 schedule 的实际事件，不读取服务器内部回调。 */
function eventCount(id,field){return frames.filter(f=>{try{const e=JSON.parse(f.name);return f.label==='one'&&e.scheduleId===id&&e.schedule&&Object.hasOwn(e.schedule,field);}catch{return false}}).length;}
/** create 用公开 POST 创建计划，记录返回 ID；失败部分行由本轮 name 前缀独立核对和回收。 */
async function create(label,body,status=201){const r=(await request(label,'POST',path,status,body,adminToken)).body;if(status===201){scheduleIDs.push(r.schedule.id);aliases[r.schedule.id]='<schedule:'+label+'>';}return r;}
/** patch 用公开 PATCH 更新指定本轮计划；校验语义仍由协议响应和独立 SQL 观察提供。 */
async function patch(label,id,body,status=200){return(await request(label,'PATCH',path+'/'+id,status,body,adminToken)).body;}
/** remove 用公开 DELETE 删除计划和运行登记，成功必须保持原空正文。 */
async function remove(label,id,status=200){const r=await request(label,'DELETE',path+'/'+id,status,undefined,adminToken);if(status===200)assert.equal(r.body,null);return r.body;}
try{
 for(const table of['futo_backups_schedule','futo_backups_repositories','futo_backups_backends','futo_backups_jobs','futo_backups_integrations_immich_config'])assert.equal(sql('SELECT count(*)FROM '+table+';'),'0');assert.equal(sql("SELECT count(*)FROM futo_backups_config WHERE key='telemetry';"),'0');
 adminToken=(await request('administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 const credentials={email:runID+'@example.invalid',password:'SyntheticScheduler1970!',name:'Scheduler 1970'},user=(await request('create-user','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const member=(await request('login-user','POST','/api/auth/login',201,credentials)).body.accessToken;const min=(await request('minimal-key','POST','/api/api-keys',201,{name:runID,permissions:['user.read']},adminToken)).body;adminKeys.push(min.apiKey.id);
 const valid={name:runID+'-main',paused:true,cron:'@weekly',repositories:[]};for(const [method,url,body]of[['POST',path,valid],['PATCH',path+'/'+randomUUID(),{}],['DELETE',path+'/'+randomUUID()]]){await request('anonymous-'+method,method,url,401,body);await request('member-'+method,method,url,403,body,member);await request('minimum-key-'+method,method,url,403,body,undefined,{'x-api-key':min.secret});}
 await capture('one');await capture('two');await capture('photos','/api/socket.io');
 const main=(await create('create-paused',valid)).schedule;assert.deepEqual(main,{id:main.id,name:valid.name,paused:true,cron:'@weekly',repositories:[]});const all=(await request('all-key','POST','/api/api-keys',201,{name:runID,permissions:['all']},adminToken)).body;adminKeys.push(all.apiKey.id);await request('all-key-update','PATCH',path+'/'+main.id,200,{name:runID+'-renamed'},undefined,{'x-api-key':all.secret});await patch('empty-patch',main.id,{},500);await patch('unknown-only-stripped',main.id,{unknown1970:true},500);
 for(const [label,body]of Object.entries({missing:{},null:{name:null,cron:null,repositories:null,paused:null},array:[],badItems:{...valid,repositories:[1,null,{}]}}))await create('invalid-'+label,body,400);
 for(const cron of['@every 1s','@annually',' @daily ','61 * * * * *','*/0 * * * * *','0 0 * * ?', '0 0 * * 9'])await create('invalid-cron-'+cron,{...valid,cron},400);
 for(const cron of['0 0 * JAN MON','@DAILY','@weekends','*/7 * * * * *','0 0 31 2 *']){const r=(await create('paused-cron-'+cron,{...valid,name:runID+'-syntax',cron})).schedule;await remove('remove-paused-syntax',r.id);}
 await patch('invalid-path-id','not-a-uuid',{},400);await patch('missing-plan',randomUUID(),{paused:true},404);await remove('missing-plan-delete',randomUUID(),500);
 fixturesOwned=true;sql(`INSERT INTO futo_backups_backends(id,configuration)VALUES(${uuid(ids.backend)},${valueSQL({type:'yucca',url:providerRoot,accessToken:cookie})});INSERT INTO futo_backups_repositories(id,"remoteId","backendId",name)VALUES(${uuid(ids.repo)},'public-remote1970',${uuid(ids.backend)},'Repo1970'),(${uuid(ids.repo2)},'public-second1970',${uuid(ids.backend)},'RepoSecond1970');`);fixturesOwned=true;
 assert.deepEqual((await patch('link-ordered',main.id,{repositories:[ids.repo2,ids.repo]})).schedule.repositories,[ids.repo2,ids.repo]);assert.deepEqual((await patch('reorder',main.id,{repositories:[ids.repo,ids.repo2]})).schedule.repositories,[ids.repo,ids.repo2]);assert.deepEqual((await patch('retain-duplicate-existing',main.id,{repositories:[ids.repo,ids.repo]})).schedule.repositories,[ids.repo]);assert.deepEqual((await patch('clear-links',main.id,{repositories:[]})).schedule.repositories,[]);
 // 不存在的外键和重复新关联保留原部分持久化，而不是为测试改成原子成功。
 await create('duplicate-repositories-partial',{...valid,name:runID+'-duplicate',repositories:[ids.repo,ids.repo]},500);const partial=JSON.parse(sql(`SELECT json_agg(id)FROM futo_backups_schedule WHERE name='${runID}-duplicate';`));assert.equal(partial.length,1);aliases[partial[0]]='<partial:duplicate>';assert.equal(sql(`SELECT count(*)FROM futo_backups_repository_schedule WHERE "scheduleId"=${uuid(partial[0])};`),'1');await remove('remove-partial-without-clock',partial[0],500);assert.equal(sql(`SELECT count(*)FROM futo_backups_schedule WHERE id=${uuid(partial[0])};`),'0');
 await create('impossible-active-after-save',{...valid,name:runID+'-impossible',cron:'0 0 31 2 *',paused:false},500);const impossible=JSON.parse(sql(`SELECT json_agg(id)FROM futo_backups_schedule WHERE name='${runID}-impossible';`));assert.equal(impossible.length,1);aliases[impossible[0]]='<partial:impossible>';await remove('remove-impossible-without-clock',impossible[0],500);
 sql(`INSERT INTO futo_backups_integrations_immich_config("repositoryId","scheduleId",configuration)VALUES(${uuid(ids.repo)},${uuid(main.id)},'{"dataFolders":[],"backupConfiguration":false,"libraries":[]}');`);await patch('managed-name-forbidden',main.id,{name:'no1970'},400);await patch('managed-empty-forbidden',main.id,{},400);await remove('managed-delete-forbidden',main.id,400);await patch('managed-pause-allowed',main.id,{paused:true,unknown1970:true});sql(`DELETE FROM futo_backups_integrations_immich_config WHERE "repositoryId"=${uuid(ids.repo)};`);
 // 真正的秒级触发：空计划只更新 lastRun，不创建任务，也不虚构 lastFinished。
 const tick=(await create('empty-active',{name:runID+'-tick',cron:'@secondly',repositories:[]})).schedule;await until(()=>eventCount(tick.id,'lastRun'),v=>v===1,'empty schedule tick');await patch('pause-empty-after-tick',tick.id,{paused:true});const emptyRow=JSON.parse(sql(`SELECT json_build_object('lastRun',"lastRun",'lastFinished',"lastFinished")FROM futo_backups_schedule WHERE id=${uuid(tick.id)};`));assert(emptyRow.lastRun);assert.equal(emptyRow.lastFinished,null);assert.equal(sql('SELECT count(*)FROM futo_backups_jobs;'),'0');
 // 仅种入运行中的明确夹具，不造 queued 行，避免参照真实执行器领取未知备份。
 const running=randomUUID();aliases[running]='<running-fixture>';sql(`INSERT INTO futo_backups_jobs(id,name,data,"repositoryId",status,"logFilePath","queuedAt")VALUES(${uuid(running)},'repository-backup','{}',${uuid(ids.repo)},'running','logs/jobs/${running}.jsonl','1970-01-01T00:00:00Z');`);
 const skip=(await create('active-existing-backup',{name:runID+'-skip',cron:'@secondly',repositories:[ids.repo]})).schedule;await until(()=>eventCount(skip.id,'lastFinished'),v=>v===1,'skipped backup tick');await patch('pause-skip-after-tick',skip.id,{paused:true});await until(()=>calls.length,v=>v===1,'skipped metric');assert.deepEqual(calls,[{method:'POST',path:'/api/metrics/submit/public-remote1970/backup/end',cookieValid:true,body:{durationMs:0,status:'skipped'}}]);assert.equal(sql('SELECT count(*)FROM futo_backups_jobs;'),'1');sql(`DELETE FROM futo_backups_jobs WHERE id=${uuid(running)};`);
 for(const id of[skip.id,tick.id,main.id])await remove('remove-final',id);// HTTP 成功先于 WebSocket 送达；必须等两条连接都收到最后的删除事件再关闭观察。
 await until(()=>['one','two'].every(label=>frames.some(f=>{const e=JSON.parse(f.name);return f.label===label&&e.type==='ScheduleDelete'&&e.scheduleId===main.id})),v=>v,'final deletion delivered to both administrators');assert.equal(frames.filter(f=>f.label==='photos').length,0);for(const frame of frames){assert.deepEqual(frame.args,[]);JSON.parse(frame.name)}observations.push({realEmptyTick:true,emptyTickHasNoFinishedTime:true,existingActiveBackupDeduplicated:true,skippedMetricWithoutTelemetryConsent:true,noNewBackupJobsCreated:true,originalPartialFailurePreserved:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{for(const socket of sockets)socket.disconnect();if(unknownOutcome)throw Error("Unknown transport outcome; owned fixtures retained for reconciliation");if(fixturesOwned){sql(`DELETE FROM futo_backups_jobs WHERE "repositoryId" IN(${uuid(ids.repo)},${uuid(ids.repo2)});DELETE FROM futo_backups_integrations_immich_config WHERE "repositoryId"=${uuid(ids.repo)};`);}const rows=JSON.parse(sql(`SELECT coalesce(json_agg(id),'[]')FROM futo_backups_schedule WHERE name LIKE '${runID}%';`));for(const id of rows)await remove('cleanup-schedule',id,200);if(fixturesOwned)sql(`DELETE FROM futo_backups_repositories WHERE id IN(${uuid(ids.repo)},${uuid(ids.repo2)});DELETE FROM futo_backups_backends WHERE id=${uuid(ids.backend)};`);for(const id of adminKeys)await request('cleanup-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await until(()=>sql(`SELECT count(*)FROM "user"WHERE id=${uuid(user.id)};`),v=>v==='0','worker user deletion');}for(const table of['futo_backups_schedule','futo_backups_repositories','futo_backups_backends','futo_backups_jobs'])assert.equal(sql('SELECT count(*)FROM '+table+';'),'0');cleanup={remainingFixtures:0,remainingUsers:0,remainingKeys:0,noQueuedJobsCreated:true};}catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 await new Promise(resolve=>server.close(resolve));writeFileSync(resolve(output,'aliases.json'),JSON.stringify({ids:aliases,runID},null,2));writeFileSync(resolve(output,'events.json'),JSON.stringify(frames,null,2));writeFileSync(resolve(output,'provider.json'),JSON.stringify(calls,null,2));writeFileSync(resolve(output,'observations.json'),JSON.stringify(observations,null,2));const summary={kind:'futo_schedule_runtime_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Real HTTP schedule CRUD, empty ticks and active-backup skip; queued backup execution and full bootstrap remain pending'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
