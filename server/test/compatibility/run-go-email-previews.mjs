/** 独立 HTTP 验证原邮件模板预览、当前配置回退和 Unicode/HTML 行为；只操作归属隔离栈。 */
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
const base=`http://${network.IPAddress}:2283`;
const runID=`emailpreview1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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


const keys=[];let initialConfig;let restored=false;
/** config 通过真实 HTTP method 读取/写回 value，凭据和完整管理员配置仅留内存；保存脱敏状态及整体摘要。 */
async function config(label,method,value){const r=await fetch(base+'/api/system-config',{method,headers:{Authorization:'Bearer '+adminToken,...(value?{'content-type':'application/json'}:{})},body:value?JSON.stringify(value):undefined,signal:AbortSignal.timeout(20000)}),body=await r.json();records.push({label,method,status:r.status,expectedStatus:200,result:r.status===200?'passed':'failed',configurationSHA256:createHash('sha256').update(JSON.stringify(body)).digest('hex')});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(r.status,200,label);return body;}
/** render 验证 name/template 的真实 HTML response 结构，不归一化 HTML、转义或不可见填充字节。 */
async function render(label,name,template){const body=(await request(label,'POST','/api/admin/notifications/templates/'+encodeURIComponent(name),200,{template},adminToken)).body;assert.equal(body.name,name);assert.equal(typeof body.html,'string');if(!['welcome','album-update','album-invite'].includes(name))assert.equal(body.html,'');else{assert(body.html.startsWith('<!DOCTYPE'));assert(body.html.includes('GNU AGPL'));}return body;}
try{
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'))))).body.accessToken;
 initialConfig=await config('config-read','GET');
 const corpus=['','<h1>Hello {displayName}{recipientName}</h1><p>{username} {password} {senderName} {albumName} {albumId}</p><a href="{baseUrl}">{baseUrl}</a>','<p>Quotes: \' " &amp; & <b>bold</b></p>','<<p>>nested<<</p>>> {unknown} {{PREVIEW}} {{CONTENT}}','😀'.repeat(101),'x'.repeat(199)+'😀','x'.repeat(230),'<p>{toString} {constructor} {__proto__}</p>'];
 for(const name of['welcome','album-update','album-invite'])for(let i=0;i<corpus.length;i++)await render('template-'+name+'-'+i,name,corpus[i]);
 for(const name of['test','reset-password','unknown','WELCOME'])await render('template-unknown-'+name,name,'<p>{baseUrl}</p>');
 for(const [label,body]of[['missing',{}],['null',{template:null}],['number',{template:5}],['array',{template:[]}],['boolean',{template:true}]])await request('template-invalid-'+label,'POST','/api/admin/notifications/templates/welcome',400,body,adminToken);
 for(const [n,externalDomain]of['https://email.example.invalid/gallery','https://email.example.invalid/gallery/','https://email.example.invalid/?q=a&b=c'].entries()){const changed=structuredClone(initialConfig);changed.server.externalDomain=externalDomain;changed.templates.email.welcomeTemplate='<p>Welcome configured {displayName} {baseUrl}</p>';changed.templates.email.albumInviteTemplate='<p>Invite configured {albumName} {baseUrl}</p>';changed.templates.email.albumUpdateTemplate='<p>Update configured MUST NOT SELECT</p>';await config('config-set-'+n,'PUT',changed);for(const name of['welcome','album-update','album-invite']){const fallback=await render('template-config-'+n+'-'+name,name,'');assert(!fallback.html.includes('MUST NOT SELECT'));await render('template-override-'+n+'-'+name,name,'<p>Explicit {albumName} {displayName} {baseUrl}</p>');}}
 await config('config-restore','PUT',initialConfig);restored=true;assert.deepEqual(await config('config-restored-read','GET'),initialConfig);
 const credentials={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:'Synthetic preview 1970'};const user=(await request('create-user','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const actor=(await request('user-login','POST','/api/auth/login',201,credentials)).body;await request('template-nonadmin','POST','/api/admin/notifications/templates/welcome',403,{template:''},actor.accessToken);await request('template-anonymous','POST','/api/admin/notifications/templates/welcome',401,{template:''});
 for(const permission of['notification.read','notification.create']){const key=(await request('key-create-'+permission,'POST','/api/api-keys',201,{name:runID,permissions:[permission]},adminToken)).body;keys.push(key.id);await request('template-key-'+permission,'POST','/api/admin/notifications/templates/welcome',permission==='notification.create'?200:403,{template:''},undefined,{'x-api-key':key.secret});}
}catch(e){failure={message:e.message};}
finally{
 try{if(initialConfig&&!restored){await config('config-failure-restore','PUT',initialConfig);restored=true;assert.deepEqual(await config('config-failure-restored-read','GET'),initialConfig);}if(failure)throw Error('Validation failed; fixture users retained');for(const id of keys)await request('cleanup-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);for(const user of users)await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);const deadline=Date.now()+60000;while(users.some(user=>sql('SELECT count(*)FROM "user" WHERE id='+uuid(user.id))!=='0')){assert(Date.now()<deadline,'Synthetic preview user cleanup timeout');await new Promise(resolve=>setTimeout(resolve,200));}cleanup={configurationRestored:restored,remainingUsers:0,remainingAssets:0};}catch(e){cleanup={configurationRestored:restored,error:e.message};}
 const summary={kind:'email_template_preview_http_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(x=>x.result==='passed').length,failed:records.filter(x=>x.result!=='passed').length,assertionsPassed:!failure&&!cleanup.error,failure,cleanup,evidence:output,scope:'Actual default/custom templates, HTML and Unicode preview, configuration fallback/override and admin/API key boundaries; SMTP delivery is separate and remains open'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(!summary.assertionsPassed)process.exitCode=1;
}
