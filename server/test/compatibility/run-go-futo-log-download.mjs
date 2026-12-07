/** 验证原备份任务普通/支持日志下载的实际字节、头、权限和条件读取；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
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
const runID=`futolog1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 let bytes;try{bytes=Buffer.from(await response.arrayBuffer());}catch(error){unknownOutcome={label,method,path,clientErrorName:error.name};throw error;}const value=bytes.length?(/^application\/json(?:;|$)/.test(response.headers.get('content-type')??'')?JSON.parse(bytes.toString()):bytes.toString()):null;
 records.push({label,method,path:path.replace(/([?&](?:key|sessionKey|apiKey)=)[^&]*/g,'$1<redacted>'),status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',bytes:bytes.length,response:redact(value),bodySHA256:createHash('sha256').update(bytes).digest('hex'),headers:Object.fromEntries(['content-type','content-disposition','content-length','content-range','accept-ranges','cache-control','etag','last-modified','vary','location'].filter(k=>response.headers.has(k)).map(k=>[k,response.headers.get(k)]))});
 writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));
 assert.equal(response.status,status,`${label}: unexpected status`);
 if(status===204)assert.equal(bytes.length,0);
 return {body:value,bytes,headers:response.headers};
}

/** 对专属 database 容器执行 sql，返回纯文本；调用者只拼接已验证的测试 UUID 或摘要十六进制。
 * 此入口用于独立持久化核验和精确夹具 teardown，不作为业务 API 成功证据。
 */
function sql(statement){return execFileSync('docker',['exec','-i',`${identity.project}-database-1`,'psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}

/** 验证 value 是本轮可安全用于精确 SQL 清理的 UUID，返回单引号包裹的 SQL UUID 常量。 */
function uuid(value){assert.match(value,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);return `'${value}'`;}
const root='/data/backups/yucca/logs/'+runID,prefix='/api/futo-backups/jobs',ids=Object.fromEntries(['normal','absolute','dot','link','directory','missing','plain','empty','unknown'].map(k=>[k,randomUUID()])),keys=[],proofs=[];let filesOwned=false,rowsOwned=false;
const normal=Buffer.from('{"event":"synthetic1970","path":"/synthetic1970/a.jpg"}\n{"value":1970}\n'),support=Buffer.from('{"time":"1970-01-01T00:00:00.000Z","stream":"stdout","command":"backup","message":"/synthetic1970/a.jpg"}\n');
/** valueSQL 只将本轮已知路径/终态夹具编码成十六进制 SQL 参数，避免 shell 展开。 */
function valueSQL(value){return `convert_from(decode('${Buffer.from(JSON.stringify(value)).toString('hex')}','hex'),'UTF8')::jsonb`;}
/** files 仅在本栈 worker 操作本轮根及其内部链接，不能读取真实图库。 */
function files(script,input){return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',script,root],{input:input===undefined?undefined:JSON.stringify(input),encoding:'utf8'}));}
/** read 通过公开下载路径发起请求，kind 对应已持久化夹具；304/HEAD 必须零正文。 */
async function read(label,kind,code,{detail=false,method='GET',headers={},token=adminToken}={}){const r=await request(label,method,prefix+'/'+ids[kind]+'/'+(detail?'support-log/download':'download'),code,undefined,token,{'Accept-Encoding':'identity',...headers});if(method==='HEAD'||code===304)assert.equal(r.bytes.length,0);return r;}
/** terminalUserRemoval 只等待本轮明确的用户行删除，观察超时不重发删除。 */
async function terminalUserRemoval(id){const end=Date.now()+30000;while(Date.now()<end){if(sql('SELECT count(*)FROM "user"WHERE id='+uuid(id)+';')==='0')return;await new Promise(r=>setTimeout(r,80));}throw Error('Owned user cleanup timed out');}
try{
 assert.equal(sql('SELECT count(*)FROM futo_backups_jobs;'),'0');assert.equal(sql('SELECT count(*)FROM asset;'),'0');
 files("const fs=require('fs'),r=process.argv[1],v=JSON.parse(fs.readFileSync(0,'utf8'));if(fs.existsSync(r))throw Error('Owned fixture collision');fs.mkdirSync(r);fs.mkdirSync(r+'/directory');for(const [name,encoded]of Object.entries(v)){const f=r+'/'+name;fs.writeFileSync(f,Buffer.from(encoded,'base64'));fs.utimesSync(f,86400,86400);}fs.symlinkSync(r+'/normal.jsonl',r+'/link.jsonl');console.log('true');",{'normal.jsonl':normal.toString('base64'),'normal.support.jsonl':support.toString('base64'),'.hidden.jsonl':normal.toString('base64'),'plain':normal.toString('base64'),'empty.jsonl':''});filesOwned=true;
 const paths={normal:'logs/'+runID+'/normal.jsonl',absolute:root+'/normal.jsonl',dot:'logs/'+runID+'/.hidden.jsonl',link:'logs/'+runID+'/link.jsonl',directory:'logs/'+runID+'/directory',missing:'logs/'+runID+'/missing.jsonl',plain:'logs/'+runID+'/plain',empty:'logs/'+runID+'/empty.jsonl'};
 rowsOwned=true;for(const[k,path]of Object.entries(paths))sql(`INSERT INTO futo_backups_jobs(id,name,data,"repositoryId",status,"logFilePath","queuedAt")VALUES(${uuid(ids[k])},'repository-backup','{}','${runID}','complete',${valueSQL(path)}#>>'{}','1970-01-01T00:00:00Z');`);
 writeFileSync(resolve(output,'aliases.json'),JSON.stringify({runID,...ids},null,2));
 adminToken=(await request('administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 const credentials={email:runID+'@example.invalid',password:'SyntheticLog1970!',name:'Log 1970'},user=(await request('create-user','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const member=(await request('member-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const min=(await request('minimum-key','POST','/api/api-keys',201,{name:runID,permissions:['user.read']},adminToken)).body;keys.push(min.apiKey.id);const all=(await request('all-key','POST','/api/api-keys',201,{name:runID,permissions:['all']},adminToken)).body;keys.push(all.apiKey.id);
 for(const detail of[false,true])for(const method of['GET','HEAD']){await read('anonymous-'+method+'-'+detail,'normal',401,{detail,method,token:null});await read('member-'+method+'-'+detail,'normal',403,{detail,method,token:member});await read('minimum-'+method+'-'+detail,'normal',403,{detail,method,token:null,headers:{'x-api-key':min.secret}});}
 const got=await read('normal','normal',200);assert.deepEqual(got.bytes,normal);assert.equal(got.headers.get('content-type'),'application/jsonl');assert.equal(got.headers.get('content-disposition'),'attachment; filename='+ids.normal+'.jsonl');assert.equal(got.headers.get('cache-control'),'public, max-age=0');assert.equal(got.headers.get('last-modified'),'Fri, 02 Jan 1970 00:00:00 GMT');const etag=got.headers.get('etag');assert.equal(etag,'W/"'+normal.length.toString(16)+'-5265c00"');
 assert.deepEqual((await read('support','normal',200,{detail:true})).bytes,support);await read('head','normal',200,{method:'HEAD'});await read('head-support','normal',200,{detail:true,method:'HEAD'});assert.deepEqual((await read('all-key','normal',200,{token:null,headers:{'x-api-key':all.secret}})).bytes,normal);
 for(const kind of['absolute','dot','link','plain'])assert.deepEqual((await read(kind,kind,200)).bytes,normal);assert.deepEqual((await read('plain-support-same-file','plain',200,{detail:true})).bytes,normal);assert.equal((await read('empty','empty',200)).bytes.length,0);
 for(const[kind,message]of[['missing','Log file not found'],['unknown','Job not found']])for(const detail of[false,true])assert.equal((await read(kind+'-'+detail,kind,404,{detail})).body.message,message);
 await read('directory','directory',404);await read('missing-link-support','link',404,{detail:true});
 for(const bad of['bad1970','00000000-0000-0000-0000-00000000000g'])for(const detail of[false,true])await request('bad-uuid-'+bad+'-'+detail,'GET',prefix+'/'+bad+'/'+(detail?'support-log/download':'download'),400,undefined,adminToken,{'Accept-Encoding':'identity'});
 for(const[label,range,code,expected]of[['range','bytes=0-4',206,normal.subarray(0,5)],['suffix','bytes=-5',206,normal.subarray(-5)],['open-range','bytes=5-',206,normal.subarray(5)],['overlap','bytes=0-4,3-8',206,normal.subarray(0,9)],['adjacent','bytes=0-4,5-8',206,normal.subarray(0,9)],['multi','bytes=0-1,5-6',200,normal],['malformed','bytes=abc',200,normal],['unknown-unit','items=0-4',200,normal]])assert.deepEqual((await read(label,'normal',code,{headers:{Range:range}})).bytes,expected);
 for(const[label,headers]of[['unsatisfiable',{Range:'bytes=999999-'}],['precondition',{'If-Match':'"wrong1970"'}],['unmodified-failed',{'If-Unmodified-Since':'Thu, 01 Jan 1970 00:00:00 GMT'}]])assert.deepEqual((await read(label,'normal',500,{headers})).body,{message:'Internal server error'});
 await read('empty-range','empty',500,{headers:{Range:'bytes=0-1'}});
 await read('cached-etag','normal',304,{headers:{'If-None-Match':etag,'Cache-Control':'max-age=0',Pragma:''}});await read('cached-modified','normal',304,{headers:{'If-Modified-Since':got.headers.get('last-modified'),'Cache-Control':'max-age=0',Pragma:''}});await read('no-cache-etag','normal',200,{headers:{'If-None-Match':etag,'Cache-Control':'no-cache'}});await read('matching-weak-precondition','normal',200,{headers:{'If-Match':etag}});assert.deepEqual((await read('weak-if-range','normal',206,{headers:{Range:'bytes=0-4','If-Range':etag}})).bytes,normal.subarray(0,5));await read('if-range-mismatch','normal',200,{headers:{Range:'bytes=0-4','If-Range':'"wrong1970"'}});
 await read('strong-if-range-stale','normal',200,{headers:{Range:'bytes=0-4','If-Range':etag.replace('W/','')}});await read('future-date-if-range','normal',206,{headers:{Range:'bytes=0-4','If-Range':'Fri, 01 Jan 2100 00:00:00 GMT'}});await read('match-precedes-old-unmodified','normal',200,{headers:{'If-Match':etag,'If-Unmodified-Since':'Thu, 01 Jan 1970 00:00:00 GMT'}});await read('none-match-precedes-old-modified','normal',304,{headers:{'If-None-Match':etag,'If-Modified-Since':'Thu, 01 Jan 1970 00:00:00 GMT','Cache-Control':'max-age=0',Pragma:''}});
 proofs.push({normalAndSupportBytesIndependentlyMatched:true,relativeAbsoluteDotAndSymlinkPathsRead:true,supportNoSuffixUsesSameFile:true,emptyAndRangeSemanticsVerified:true,attachmentAndConditionalHeadersVerified:true,localPathsPreservedAsOriginal:true,noJobsExecuted:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{if(failure||unknownOutcome)throw Error('Failed validation or unknown outcome; exact fixtures retained');if(rowsOwned)for(const[k,id]of Object.entries(ids)){if(k==='unknown')continue;assert.equal(sql('SELECT status FROM futo_backups_jobs WHERE id='+uuid(id)+';'),'complete');sql('DELETE FROM futo_backups_jobs WHERE id='+uuid(id)+';');}if(filesOwned)files("const fs=require('fs'),r=process.argv[1];if(!r.startsWith('/data/backups/yucca/logs/futolog1970-'))throw Error('Owned root required');fs.rmSync(r,{recursive:true});console.log('true');");for(const id of keys)await request('cleanup-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await terminalUserRemoval(user.id);}assert.equal(sql('SELECT count(*)FROM futo_backups_jobs;'),'0');cleanup={remainingFixtures:0,ownedTerminalRowsAndFilesRemoved:true,noJobsExecuted:true};}catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 writeFileSync(resolve(output,'proofs.json'),JSON.stringify(proofs,null,2));const summary={kind:'futo_job_log_download_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Synthetic persisted terminal logs, real byte/header/range/conditional/auth validation; actual generated task logs and full live-file/fault corpus separate'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
