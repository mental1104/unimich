/** 验证上传成功响应丢失后的重试及并发判重；仅使用本轮合成媒体和临时身份。 */
import assert from 'node:assert/strict';
import {execFileSync,spawnSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';

const state=resolve(process.argv[2]??'');
assert.equal(process.argv.length,3,'One owned state path is required');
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
const runID=`uploadretry1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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


const assets=[];const protocolEvidence=[];
/** upload 发起 label 对应的真实 multipart；token 为本轮身份，bytes/filename 为合成媒体，expected 为状态码。
 * extra 覆盖已知表单字段，headers 为可选预判重头；返回解析正文，不保存凭据或媒体原文。
 */
async function upload(label,token,bytes,filename,expected,extra={},headers={}){
 const form=new FormData();for(const [key,value] of Object.entries({fileCreatedAt:'1970-01-02T12:00:00.000Z',fileModifiedAt:'1970-01-02T12:00:00.000Z',...extra}))form.set(key,value);
 form.set('assetData',new Blob([bytes]),filename);
 const response=await fetch(base+'/api/assets',{method:'POST',headers:{Authorization:`Bearer ${token}`,...headers},body:form,signal:AbortSignal.timeout(20000)});const value=await response.json();
 records.push({label,method:'POST',path:'/api/assets',status:response.status,expectedStatus:expected,result:response.status===expected?'passed':'failed',response:redact(value)});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,expected,`${label}: unexpected status`);return value;
}
/** metadata 等待 id 在原 worker 实际完成，ownerID 限定本轮资产；返回独立只读查询的状态、尺寸与任务次数。 */
async function metadata(id,ownerID){const deadline=Date.now()+60000;while(true){const rows=JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('id',a.id,'width',a.width,'height',a.height,'state',t.status,'attempts',t.attempts,'thumbnail',f.path,'size',e."fileSizeInByte")),'[]'::json) FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='thumbnail' AND NOT f."isEdited" WHERE a.id=${uuid(id)} AND a."ownerId"=${uuid(ownerID)}; COMMIT;`));const row=rows[0];assert(row?.state!=='failed',JSON.stringify(row));if(row?.state==='completed'){return row};assert(Date.now()<deadline,'Original worker did not complete actual metadata');await new Promise(resolve=>setTimeout(resolve,300));}}

let actor,observed,proxyCreated=false;
const proxyName=identity.project+'-http-loss-'+runID.split('-').at(-1);
const peerBefore=Object.fromEntries(['api','worker','database','redis'].map(role=>[role,JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0]]));
writeFileSync(resolve(output,'proxy.json'),JSON.stringify({name:proxyName,network:identity.project+'_default'}));
/** form 创建bytes/filename对应的完整multipart；每次重试使用新表单，媒体日期固定1970。 */
function form(bytes,filename){const body=new FormData();body.set('fileCreatedAt','1970-01-02T12:00:00.000Z');body.set('fileModifiedAt','1970-01-02T12:00:00.000Z');body.set('assetData',new Blob([bytes]),filename);return body;}
/** safeText 仅对本轮诊断去除内存凭据，不记录请求头或原始环境。 */
function safeText(value){let text=String(value);for(const secret of [adminToken,actor?.accessToken].filter(Boolean))text=text.replaceAll(secret,'<redacted>');return text;}
/** startProxy 建立一次性HTTP响应丢失夹具；它只转发本轮一次上传，不解析或保存鉴权头。
 * 上游完整响应后销毁下游连接，控制端仅通过docker exec loopback读取无凭据收据。
 */
function startProxy(){
 const code=String.raw`const http=require('node:http');let receipt={requests:0,upstreamCompleted:false};
 // 只允许一次POST上传；API已成功返回后才丢弃下游，区别于取消尚未提交的上传。
 http.createServer((req,res)=>{receipt.requests++;if(receipt.requests!==1||req.method!=='POST'||req.url!=='/api/assets'){res.writeHead(409);res.end();return;}const upstream=http.request({host:process.env.FIXTURE_TARGET_HOST,port:2283,path:'/api/assets',method:'POST',headers:{...req.headers,host:process.env.FIXTURE_TARGET_HOST+':2283',connection:'close'}},reply=>{const chunks=[];let count=0;reply.on('data',chunk=>{count+=chunk.length;if(count>2048){reply.destroy();res.destroy();return;}chunks.push(chunk);});reply.on('end',()=>{receipt={...receipt,status:reply.statusCode,body:JSON.parse(Buffer.concat(chunks).toString()),upstreamBytes:count,upstreamCompleted:true,downstreamBytes:res.socket.bytesWritten};res.destroy();});reply.on('error',()=>res.destroy());});upstream.on('error',()=>res.destroy());req.pipe(upstream);}).listen(2284,'0.0.0.0');
 // 收据只含上传响应，不含用户令牌、请求头或媒体字节。
 http.createServer((req,res)=>{if(req.url!=='/receipt'){res.writeHead(404);res.end();return;}res.setHeader('Content-Type','application/json');res.end(JSON.stringify(receipt));}).listen(6380,'127.0.0.1');`;
 execFileSync('docker',['run','-d','--name',proxyName,'--network',identity.project+'_default','--label','com.docker.compose.project='+identity.project,'--label','unimich.fixture.run='+runID,'--read-only','--tmpfs','/data:rw,noexec,nosuid,size=1m','--cap-drop','ALL','--security-opt','no-new-privileges','--no-healthcheck','-e','FIXTURE_TARGET_HOST='+network.IPAddress,'--entrypoint','node',identity.worker,'-e',code],{stdio:'pipe'});proxyCreated=true;
}
/** proxyInfo 只读取本轮代理并验证镜像、网络、挂载和端口边界，返回实际Docker身份。 */
function proxyInfo(){const c=JSON.parse(execFileSync('docker',['inspect',proxyName]))[0];assert.equal(c.Image,identity.worker);assert.equal(c.Config.Labels['unimich.fixture.run'],runID);assert.equal(c.Mounts.length,0);assert.equal(c.HostConfig.Tmpfs['/data'],'rw,noexec,nosuid,size=1m');assert.equal(Object.keys(c.HostConfig.PortBindings||{}).length,0);assert(c.NetworkSettings.Networks[identity.project+'_default']);return c;}
/** receipt 等待控制端就绪并读取记录，绝不重发被测上传。 */
async function receipt(){const deadline=Date.now()+10000;while(Date.now()<deadline){proxyInfo();const result=spawnSync('docker',['exec',proxyName,'node','-e','fetch("http://127.0.0.1:6380/receipt").then(async r=>console.log(await r.text())).catch(()=>process.exitCode=1)'],{encoding:'utf8',timeout:2000});if(result.status===0)return JSON.parse(result.stdout);await new Promise(resolve=>setTimeout(resolve,100));}throw Error('Fixture control readiness timeout');}
/** sendUpload 发送label对应的bytes，保留每个并发请求的真实状态/正文；返回响应，不隐瞒500。
 * 客户端层的协议断开单独记录，不把它当成业务未提交。
 */
async function sendUpload(label,bytes,filename,target=base){try{const r=await fetch(target+'/api/assets',{method:'POST',headers:{Authorization:'Bearer '+actor.accessToken},body:form(bytes,filename),signal:AbortSignal.timeout(20000)}),body=await r.json(),expected=body.status==='created'?201:body.status==='duplicate'?200:undefined;const row={label,method:'POST',path:'/api/assets',status:r.status,expectedStatus:expected,result:r.status===expected?'passed':'failed',response:body};records.push(row);writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));return {status:r.status,body};}catch(error){return {networkError:safeText(error.message)};}}
/** rows 只读本轮资产和元数据账本，用于证明HTTP重试并未多建资产或重复任务。 */
function rows(){return JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('id',a.id,'name',a."originalFileName",'path',a."originalPath",'state',t.status,'attempts',t.attempts,'width',a.width,'height',a.height)),'[]'::json) FROM asset a LEFT JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' WHERE a."ownerId"=${uuid(actor.id)}; COMMIT;`));}
/** originalFiles 只枚举owner的原片目录，不扫描其他用户或把缩略图当孤儿文件。 */
function originalFiles(owner){uuid(owner);const code=String.raw`const fs=require('node:fs'),id=process.argv[1],files=[];if(!/^[a-f0-9-]{36}$/i.test(id))throw Error('Invalid fixture identity');function visit(path){if(!fs.existsSync(path))return;for(const e of fs.readdirSync(path,{withFileTypes:true})){const child=path+'/'+e.name;if(e.isDirectory())visit(child);else files.push(child);}}for(const folder of ['upload','library'])visit('/data/'+folder+'/'+id);console.log(JSON.stringify(files.sort()));`;return JSON.parse(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e',code,owner],{encoding:'utf8'}));}
try{
 assert.equal(sql('BEGIN READ ONLY; SELECT count(*) FROM asset; COMMIT;'),'0');adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 const credentials={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:runID,avatarColor:'blue',shouldChangePassword:false};const user=(await request('create-owner','POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actor={...(await request('login-owner','POST','/api/auth/login',201,credentials)).body,id:user.id};
 const first=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><desc>${runID}-lost</desc><rect width="96" height="64" fill="#117733"/></svg>`),second=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><desc>${runID}-race</desc><rect width="96" height="64" fill="#3377aa"/></svg>`);
 startProxy();await receipt();const proxy=proxyInfo(),lost=await sendUpload('lost-response',first,'lost.svg','http://'+proxy.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2284'),upstream=await receipt();
 observed={lost,upstream};writeFileSync(resolve(output,'observation.json'),JSON.stringify(observed,null,2));assert(lost.networkError);assert.equal(upstream.requests,1);assert.equal(upstream.status,201);assert.equal(upstream.upstreamCompleted,true);assert.equal(upstream.downstreamBytes,0);assert.equal(upstream.body.status,'created');uuid(upstream.body.id);await metadata(upstream.body.id,actor.id);
 const retry=await sendUpload('retry-after-lost-response',first,'lost.svg');observed.retry=retry;assert.equal(retry.status,200);assert.deepEqual(retry.body,{id:upstream.body.id,status:'duplicate'});assert.equal(rows().length,1);
 const firstQuota=(await request('quota-after-retry','GET','/api/users/me',200,undefined,actor.accessToken)).body.quotaUsageInBytes;assert.equal(firstQuota,first.length);observed.quotaAfterRetry=firstQuota;
 const concurrent=await Promise.all(Array.from({length:4},(_,i)=>sendUpload('concurrent-'+i,second,'concurrent.svg')));observed.concurrent=concurrent;writeFileSync(resolve(output,'observation.json'),JSON.stringify(observed,null,2));
 assert.equal(concurrent.filter(value=>value.status===201&&value.body.status==='created').length,1);assert.equal(concurrent.filter(value=>value.status===200&&value.body.status==='duplicate').length,3);const concurrentID=concurrent[0].body.id;assert(concurrent.every(value=>value.body.id===concurrentID));await metadata(concurrentID,actor.id);await new Promise(resolve=>setTimeout(resolve,1000));
 const finalRows=rows();assert.equal(finalRows.length,2);for(const row of finalRows){assert.equal(row.state,'completed');assert.equal(row.attempts,1);assert.equal(row.width,96);assert.equal(row.height,64);}
 const quota=(await request('quota-after-concurrency','GET','/api/users/me',200,undefined,actor.accessToken)).body.quotaUsageInBytes;assert.equal(quota,first.length+second.length);assert.equal(Number(sql(`BEGIN READ ONLY; SELECT "quotaUsageInBytes" FROM "user" WHERE id=${uuid(actor.id)}; COMMIT;`)),quota);observed.finalQuota=quota;observed.finalRows=finalRows;
 const hashes=[];for(const[id,expected]of[[upstream.body.id,first],[concurrentID,second]]){const r=await fetch(base+'/api/assets/'+id+'/original',{headers:{Authorization:'Bearer '+actor.accessToken},signal:AbortSignal.timeout(10000)});assert.equal(r.status,200);const actual=Buffer.from(await r.arrayBuffer());assert(actual.equals(expected));hashes.push({id,bytes:actual.length,sha256:createHash('sha256').update(actual).digest('hex'),expectedSHA256:createHash('sha256').update(expected).digest('hex')});}observed.hashes=hashes;
 const deadline=Date.now()+15000,expectedPaths=finalRows.map(row=>row.path).sort();let files;while(true){files=originalFiles(actor.id);if(JSON.stringify(files)===JSON.stringify(expectedPaths))break;assert(Date.now()<deadline,'Original upload directories contain orphan files');await new Promise(resolve=>setTimeout(resolve,200));}observed.originalFiles=files;observed.noOrphanOriginalFiles=true;writeFileSync(resolve(output,'observation.json'),JSON.stringify(observed,null,2));
}catch(error){failure={message:safeText(error.message)};}
finally{
 try{if(proxyCreated){proxyInfo();execFileSync('docker',['rm','-f',proxyName],{stdio:'pipe'});proxyCreated=false;}
  for(const user of users)await request('cleanup-owner','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);if(users.length){const deadline=Date.now()+30000;while(Number(sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id IN (${users.map(user=>uuid(user.id)).join(',')}); COMMIT;`))){assert(Date.now()<deadline,'Original worker cleanup timed out');await new Promise(resolve=>setTimeout(resolve,200));}assert.deepEqual(originalFiles(actor.id),[]);}
  assert.equal(sql('BEGIN READ ONLY; SELECT (SELECT count(*) FROM asset),(SELECT count(*) FROM "user" WHERE NOT "isAdmin"); COMMIT;'),'0|0');for(const[role,before]of Object.entries(peerBefore)){const after=JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0];assert.equal(after.Id,before.Id);assert.equal(after.State.StartedAt,before.State.StartedAt);assert.equal(after.State.Running,true);}cleanup={users:0,assets:0,originalFiles:0,temporaryProxyDeleted:true,allApplicationContainersUnchanged:true};
 }catch(error){failure??={message:safeText(error.message)};}
 const summary={kind:'upload_retry_http_evidence',runID,apiImage:identity.api,requests:records.length,passed:records.filter(row=>row.result==='passed').length,failed:records.filter(row=>row.result==='failed').length,assertionsPassed:!failure,failure,observed,cleanup,scope:'Completed upload response discarded before any downstream bytes; identical-content retry and four simultaneous identical uploads in one account. No cross-account/global dedup, in-flight request cancellation, sustained load or disk fault claim.',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}

