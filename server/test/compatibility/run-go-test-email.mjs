/** 独立 HTTP/SMTP/MIME 验证测试邮件；只启动归属隔离 worker 内无转发接收器，凭据只留内存和私有配置文件。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync,unlinkSync,rmdirSync} from 'node:fs';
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
const base=`http://${network.IPAddress}:2283`;
const runID=`smtp1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 const bytes=Buffer.from(await response.arrayBuffer());const value=bytes.length?JSON.parse(bytes.toString()):null;
 records.push({label,method,path,status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',bytes:bytes.length,response:redact(value)});
 writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));
 assert.equal(response.status,status,`${label}: unexpected status`);
 if(status===204)assert.equal(bytes.length,0);
 return {body:value,headers:response.headers};
}

/** 对专属 database 容器执行 sql，返回纯文本；调用者只拼接已验证的测试 UUID 或摘要十六进制。
 * 此入口用于独立持久化核验和精确夹具 teardown，不作为业务 API 成功证据。
 */
function sql(statement){return execFileSync('docker',['exec','-i','-e','PGOPTIONS=-c default_transaction_read_only=on',`${identity.project}-database-1`,'psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}

/** 验证 value 是本轮可安全用于精确 SQL 清理的 UUID，返回单引号包裹的 SQL UUID 常量。 */
function uuid(value){assert.match(value,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);return `'${value}'`;}


const sinkRoot='/tmp/'+runID,workerName=identity.project+'-worker-1',workerIP=worker.NetworkSettings.Networks[identity.project+'_default'].IPAddress,proofs=[],keys=[];let sinkStarted=false,sinkStopped=false,actor;const smtpPassword=randomBytes(24).toString('hex'),smtpUsername='synthetic-user';
/** workerJSON 在已核验 worker 以 stdin 执行 code；input 只含本轮合成数据，不打印私有配置或凭据。 */
function workerJSON(code,input){return JSON.parse(execFileSync('docker',['exec','-i','-w','/usr/src/app/server',workerName,'node','-e',code],{input:JSON.stringify(input),encoding:'utf8',maxBuffer:8*1024*1024}));}
/** capture 读取本轮接收器的脱敏会话及合成 MIME，不读取 AUTH 原文或 TLS 私钥。 */
function capture(){return workerJSON('const fs=require("fs"),v=JSON.parse(fs.readFileSync(0));process.stdout.write(fs.readFileSync(v.root+"/capture.json"));',{root:sinkRoot});}
/** headers 解析并展开 RFC MIME 头，返回大小写无关的文本字段。 */
function headers(text){return Object.fromEntries(text.replace(/\r?\n[ \t]+/g,' ').split(/\r?\n/).filter(x=>x.includes(':')).map(x=>{const at=x.indexOf(':');return[x.slice(0,at).toLowerCase(),x.slice(at+1).trim()]}));}
/** splitMIME 将 raw 分成头和字节正文，保留分隔之后的实际字节。 */
function splitMIME(raw){const at=raw.indexOf('\r\n\r\n');assert(at>=0,'Missing MIME header separator');return{headers:headers(raw.slice(0,at)),body:raw.slice(at+4)};}
/** decodePart 根据 MIME encoding 解码 binary；只将 SMTP 规定的 CRLF 转成文本 LF，不改变 HTML/Unicode 内容。 */
function decodePart(binary,encoding){let bytes;if(encoding==='base64')bytes=Buffer.from(binary.replace(/\s/g,''),'base64');else if(encoding==='quoted-printable')bytes=Buffer.from(binary.replace(/=\r\n/g,'').replace(/=([0-9a-f]{2})/gi,(_,hex)=>String.fromCharCode(parseInt(hex,16))),'binary');else bytes=Buffer.from(binary,'binary');return bytes.toString('utf8').replace(/\r\n/g,'\n');}
/** expectedEmail 在测试准备阶段独立调用冻结原仓库生成 name/baseUrl 的参照，不参与候选 API 请求路径。 */
function expectedEmail(name,baseUrl){return workerJSON('const fs=require("fs"),v=JSON.parse(fs.readFileSync(0));(async()=>{const {EmailRepository}=await import("./dist/repositories/email.repository.js");const repo=new EmailRepository({setContext(){},debug(){}});process.stdout.write(JSON.stringify(await repo.renderEmail({template:"test",data:{baseUrl:v.baseUrl,displayName:v.name},customTemplate:""})))})().catch(()=>process.exitCode=1);',{name,baseUrl});}
/** verifyMessage 将响应 id 绑定真实 SMTP 接收与独立生成的两个 MIME part，不接受仅返回 ID 或仅握手成功。 */
function verifyMessage(label,id,expected,user,transport){const receipt=capture(),matched=receipt.messages.map(message=>({...message,parsed:splitMIME(Buffer.from(message.bytes,'base64').toString('binary'))})).filter(message=>message.parsed.headers['message-id']===id);assert.equal(matched.length,1,'Missing/duplicate actual delivered MIME');const message=matched[0];assert.deepEqual(message.to,[user.email]);assert.equal(message.from,'sender@example.invalid');const verification=receipt.sessions.find(s=>s.id===message.session-1);assert(verification&&!verification.mail&&verification.hello>0,'Missing separate SMTP verification connection');assert.equal(verification.tls,message.tls);if(transport.username&&transport.port!==25267)assert(verification.authenticated);assert.equal(message.parsed.headers.subject,'Test email from Immich');assert.equal(message.parsed.headers['reply-to'],undefined,'Original sender ignores supplied replyTo');assert(Math.abs(Date.parse(message.parsed.headers.date)-Date.now())<60000);assert.equal(message.tls,transport.secure||transport.port===25262);if(transport.username&&transport.port!==25267)assert(message.authenticated);const boundary=message.parsed.headers['content-type'].match(/boundary=(?:"([^"]+)"|([^; ]+))/i);assert(boundary);const delimiter='--'+(boundary[1]??boundary[2]),parts=message.parsed.body.split(delimiter).slice(1,-1).map(part=>splitMIME(part.replace(/^\r\n/,'').replace(/\r\n$/,''))),decoded={};for(const part of parts){const type=part.headers['content-type'].split(';')[0];decoded[type]=decodePart(part.body,part.headers['content-transfer-encoding']);}assert.equal(decoded['text/html'],expected.html.replace(/\r\n/g,'\n'),label+' HTML');assert.equal(decoded['text/plain'],expected.text.replace(/\r\n/g,'\n'),label+' text');const proof={label,id,actualSMTPAccepted:true,separateVerificationConnection:true,tls:message.tls,authenticated:message.authenticated,authMethod:message.authMethod,htmlSHA256:createHash('sha256').update(decoded['text/html']).digest('hex'),textSHA256:createHash('sha256').update(decoded['text/plain']).digest('hex'),recipients:message.to,sourceRendererMatched:true};proofs.push(proof);writeFileSync(resolve(output,'delivery-proofs.json'),JSON.stringify(proofs,null,2));}
try{
 workerJSON('const fs=require("fs"),v=JSON.parse(fs.readFileSync(0));fs.mkdirSync(v.root,{mode:448});fs.writeFileSync(v.root+"/receiver.mjs",v.script,{mode:384});fs.writeFileSync(v.root+"/config.json",JSON.stringify(v.config),{mode:384});process.stdout.write("{}");',{root:sinkRoot,script:readFileSync(resolve(repository,'server/test/compatibility/fixtures/smtp-receiver.mjs'),'utf8'),config:{root:sinkRoot,username:smtpUsername,password:smtpPassword,challenge:'<synthetic-1970@smtp1970.invalid>'}});
 // 冻结 worker 不含 openssl CLI；在宿主私有目录生成一次合成证书，仅通过 stdin 复制私钥。
 const pki=resolve(output,'pki');mkdirSync(pki,{mode:0o700});execFileSync('/bin/openssl',['req','-x509','-newkey','rsa:2048','-nodes','-keyout',pki+'/key.pem','-out',pki+'/cert.pem','-subj','/CN=smtp1970.invalid','-days','1'],{stdio:'pipe'});workerJSON('const fs=require("fs"),v=JSON.parse(fs.readFileSync(0));fs.writeFileSync(v.root+"/key.pem",v.key,{mode:384});fs.writeFileSync(v.root+"/cert.pem",v.cert,{mode:384});process.stdout.write("{}");',{root:sinkRoot,key:readFileSync(pki+'/key.pem','utf8'),cert:readFileSync(pki+'/cert.pem','utf8')});unlinkSync(pki+'/key.pem');unlinkSync(pki+'/cert.pem');rmdirSync(pki);execFileSync('docker',['exec','-d',workerName,'node',sinkRoot+'/receiver.mjs',sinkRoot]);sinkStarted=true;const readyUntil=Date.now()+10000;while(!workerJSON('const fs=require("fs"),v=JSON.parse(fs.readFileSync(0));process.stdout.write(JSON.stringify(fs.existsSync(v.root+"/ready.json")));',{root:sinkRoot})){assert(Date.now()<readyUntil,'SMTP receiver readiness timeout');await new Promise(resolve=>setTimeout(resolve,100));}
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'))))).body.accessToken;const credentials={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:'Mail 1970 Ω &<>',isAdmin:true};const adminUser=(await request('create-test-admin','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(adminUser);assert(adminUser.isAdmin);actor=(await request('test-admin-login','POST','/api/auth/login',201,credentials)).body;const user=(await request('test-admin-me','GET','/api/users/me',200,undefined,actor.accessToken)).body;assert(user.email.endsWith('@example.invalid'));const cfgResponse=await fetch(base+'/api/system-config',{headers:{Authorization:'Bearer '+actor.accessToken}});assert.equal(cfgResponse.status,200);const cfg=await cfgResponse.json(),reference=expectedEmail(user.name,cfg.server.externalDomain||'https://my.immich.app');
 const valid={enabled:false,from:'Synthetic Sender <sender@example.invalid>',replyTo:'ignored@example.invalid',transport:{ignoreCert:false,host:workerIP,port:25261,secure:false,username:'',password:''}};
 for(const[label,body]of[['empty',{}],['transport-empty',{...valid,transport:{}}],['boolean-invalid',{...valid,enabled:'TRUE'}],['port-string',{...valid,transport:{...valid.transport,port:'25261'}}],['port-negative',{...valid,transport:{...valid.transport,port:-1}}],['port-too-large',{...valid,transport:{...valid.transport,port:65536}}],['port-fraction',{...valid,transport:{...valid.transport,port:2.5}}]])await request('smtp-validation-'+label,'POST','/api/admin/notifications/test-email',400,body,actor.accessToken);
 for(const[label,port,secure,ignoreCert,auth]of[['plain',25261,false,false,false],['plain-auth',25261,false,false,true],['starttls',25262,false,true,true],['implicit',25263,true,true,true],['login',25264,false,false,true],['cram',25265,false,false,true],['no-auth',25267,false,false,true],['quit-reject',25268,false,false,true]]){const body=structuredClone(valid);Object.assign(body.transport,{port,secure,ignoreCert,username:auth?smtpUsername:'',password:auth?smtpPassword:''});const result=(await request('smtp-send-'+label,'POST','/api/admin/notifications/test-email',200,body,actor.accessToken)).body;assert.match(result.messageId,/^<[^<> ]+@[^<> ]+>$/);verifyMessage('smtp-send-'+label,result.messageId,reference,user,body.transport);}
 for(const[label,overrides]of[['refused',{port:25270}],['starttls-cert',{port:25262}],['implicit-cert',{port:25263,secure:true}],['bad-auth',{username:smtpUsername,password:randomBytes(16).toString('hex')}]] ){const body=structuredClone(valid);Object.assign(body.transport,overrides);const before=capture().messages.length,result=(await request('smtp-reject-'+label,'POST','/api/admin/notifications/test-email',400,body,actor.accessToken)).body;assert.deepEqual(result,{message:'Failed to verify SMTP configuration'});assert.equal(capture().messages.length,before);}
 await request('smtp-reject-data','POST','/api/admin/notifications/test-email',500,{...valid,transport:{...valid.transport,port:25266}},actor.accessToken);
 const stringBooleans=structuredClone(valid);stringBooleans.enabled='false';stringBooleans.transport.secure='false';stringBooleans.transport.ignoreCert='false';const coerced=(await request('smtp-string-booleans','POST','/api/admin/notifications/test-email',200,stringBooleans,actor.accessToken)).body;verifyMessage('smtp-string-booleans',coerced.messageId,reference,user,valid.transport);
 const changedName='  Changed \n mail Ω &<> 1970  ';await request('smtp-change-current-name','PUT','/api/users/me',200,{name:changedName},actor.accessToken);const current=(await request('smtp-current-user','GET','/api/users/me',200,undefined,actor.accessToken)).body;assert.equal(current.name,changedName);const updated=(await request('smtp-current-name-send','POST','/api/admin/notifications/test-email',200,valid,actor.accessToken)).body;verifyMessage('smtp-current-name-send',updated.messageId,expectedEmail(current.name,cfg.server.externalDomain||'https://my.immich.app'),current,valid.transport);
 const ordinaryCredentials={email:runID+'-viewer@example.invalid',password:randomBytes(20).toString('hex'),name:'SMTP viewer 1970'};const ordinary=(await request('create-viewer','POST','/api/admin/users',201,ordinaryCredentials,adminToken)).body;users.push(ordinary);const viewer=(await request('viewer-login','POST','/api/auth/login',201,ordinaryCredentials)).body;await request('smtp-nonadmin','POST','/api/admin/notifications/test-email',403,valid,viewer.accessToken);await request('smtp-anonymous','POST','/api/admin/notifications/test-email',401,valid);
 for(const permission of['notification.read','notification.create']){const key=(await request('key-create-'+permission,'POST','/api/api-keys',201,{name:runID,permissions:[permission]},actor.accessToken)).body;keys.push({id:key.id,token:actor.accessToken});const result=(await request('smtp-key-'+permission,'POST','/api/admin/notifications/test-email',permission==='notification.create'?200:403,valid,undefined,{'x-api-key':key.secret})).body;if(permission==='notification.create')verifyMessage('smtp-key-notification.create',result.messageId,expectedEmail(current.name,cfg.server.externalDomain||'https://my.immich.app'),current,valid.transport);}
}catch(e){failure={message:e.message};}
finally{
 try{if(sinkStarted){workerJSON('const fs=require("fs"),v=JSON.parse(fs.readFileSync(0));fs.writeFileSync(v.root+"/stop","");process.stdout.write("{}");',{root:sinkRoot});const deadline=Date.now()+10000;while(!workerJSON('const fs=require("fs"),v=JSON.parse(fs.readFileSync(0));process.stdout.write(JSON.stringify(fs.existsSync(v.root+"/stopped.json")));',{root:sinkRoot})){assert(Date.now()<deadline,'SMTP receiver shutdown timeout');await new Promise(resolve=>setTimeout(resolve,100));}sinkStopped=true;const receipt=capture();writeFileSync(resolve(output,'smtp-capture.json'),JSON.stringify(receipt,null,2));assert(receipt.sessions.every(s=>!('pendingUser'in s)));}if(failure)throw Error('Validation failed; owned fixtures retained');for(const key of keys)await request('cleanup-key','DELETE','/api/api-keys/'+key.id,204,undefined,key.token);for(const user of users)await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);const deadline=Date.now()+60000;while(users.some(u=>sql('SELECT count(*)FROM "user" WHERE id='+uuid(u.id))!=='0')){assert(Date.now()<deadline,'SMTP fixture user cleanup timeout');await new Promise(resolve=>setTimeout(resolve,200));}workerJSON('const fs=require("fs"),v=JSON.parse(fs.readFileSync(0));if(!fs.existsSync(v.root+"/stopped.json"))throw Error("Receiver still live");fs.rmSync(v.root,{recursive:true});process.stdout.write("{}");',{root:sinkRoot});cleanup={remainingUsers:0,remainingAssets:0,sinkStopped,remainingSinkFiles:0};}catch(e){cleanup={sinkStopped,error:e.message};}
 const summary={kind:'smtp_test_email_http_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(x=>x.result==='passed').length,failed:records.filter(x=>x.result!=='passed').length,assertionsPassed:!failure&&!cleanup.error,failure,cleanup,actualDeliveredMessages:proofs.length,evidence:output,scope:'Actual HTTP -> separate SMTP verification/send -> MIME receipt; plain/STARTTLS/implicit TLS, PLAIN/LOGIN/CRAM-MD5, certificate/auth/refused/DATA rejection and exact independently rendered text/HTML; full arbitrary address/URI and cancellation/fault corpus remains open'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(!summary.assertionsPassed)process.exitCode=1;
}
