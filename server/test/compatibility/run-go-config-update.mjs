/** 通过独立 HTTP 客户端验证完整配置更新、权限、差异持久化与原 worker 消费；只接受归属明确的隔离栈。 */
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
const runID=`config1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

let original,originalRow;
/** configRow 只读专属隔离库的差异配置，返回 null 表示原行不存在。 */
function configRow(){return JSON.parse(sql("SELECT COALESCE((SELECT value FROM system_metadata WHERE key='system-config'),'null'::jsonb);"));}
/** restoreConfig 先通过真实 PUT 通知 worker 恢复，再精确恢复原差异行的存在性；不操作其他数据库键。 */
async function restoreConfig(){if(!original)return;try{await request('restore-config','PUT','/api/admin/config',200,original,adminToken);}finally{if(originalRow===null)sql("DELETE FROM system_metadata WHERE key='system-config';");else{const bytes=Buffer.from(JSON.stringify(originalRow)).toString('base64');sql(`INSERT INTO system_metadata(key,value) VALUES('system-config',convert_from(decode('${bytes}','base64'),'UTF8')::jsonb) ON CONFLICT(key) DO UPDATE SET value=excluded.value;`);}original=undefined;}}
try{
 const adminCredentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body.accessToken;original=(await request('original-config','GET','/api/admin/config',200,undefined,adminToken)).body;originalRow=configRow();const defaultsBefore=(await request('defaults-before','GET','/api/admin/config/defaults',200,undefined,adminToken)).body;
 const credentials={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:'config fixture',shouldChangePassword:false};const user=(await request('create-user','POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});const token=(await request('login-user','POST','/api/auth/login',201,credentials)).body.accessToken;
 await request('user-write-denied','PUT','/api/admin/config',403,original,token);await request('anonymous-write-denied','PUT','/api/admin/config',401,original);
 const keys={};for(const [name,permissions]of [['admin',['adminConfig.read','adminConfig.update']],['system',['systemConfig.read','systemConfig.update']],['read',['adminConfig.read']]])keys[name]=(await request('key-'+name,'POST','/api/api-keys',201,{name,permissions},adminToken)).body.secret;
 await request('new-key-read','GET','/api/admin/config',200,undefined,undefined,{'x-api-key':keys.admin});await request('new-key-old-read-denied','GET','/api/system-config',403,undefined,undefined,{'x-api-key':keys.admin});await request('old-key-read','GET','/api/system-config',200,undefined,undefined,{'x-api-key':keys.system});await request('old-key-new-read-denied','GET','/api/admin/config',403,undefined,undefined,{'x-api-key':keys.system});await request('read-key-write-denied','PUT','/api/admin/config',403,original,undefined,{'x-api-key':keys.read});
 const templates=(await request('storage-options','GET','/api/system-config/storage-template-options',200,undefined,adminToken)).body;assert(templates.presetOptions.length>10);await request('storage-options-new-key-denied','GET','/api/system-config/storage-template-options',403,undefined,undefined,{'x-api-key':keys.admin});
 /** invalid 修改完整配置 clone 并期待 400；每次比较差异行原样不动，避免只测错误状态。 */
 async function invalid(label,mutate){const body=structuredClone(original);mutate(body);const before=configRow();const result=await request('invalid-'+label,'PUT','/api/admin/config',400,body,adminToken);assert.deepEqual(configRow(),before);return result.body;}
 for(const [label,mutate]of [['missing-root',b=>delete b.image],['null-object',b=>b.image=null],['wrong-integer',b=>b.trash.days=1.2],['negative-concurrency',b=>b.job.metadataExtraction.concurrency=0],['unknown-codec',b=>b.ffmpeg.targetVideoCodec='invalid'],['empty-ml-urls',b=>b.machineLearning.urls=[]],['invalid-cron',b=>b.backup.database.cronExpression='not a cron'],['invalid-time',b=>b.nightlyTasks.startTime='29:81'],['integer-overflow',b=>b.trash.days=9007199254740992],['invalid-bool',b=>b.trash.enabled='yes'],['strict-bool-string',b=>b.machineLearning.clip.enabled='true'],['url',b=>b.map.darkStyle='not a URL'],['external-url',b=>b.server.externalDomain='not a URL'],['passkey-domain-http',b=>b.passkey.domain='http://config.example.invalid'],['passkey-domain-path',b=>b.passkey.domain='https://config.example.invalid/path'],['passkey-domain-duplicate',b=>{b.passkey.domain='https://config.example.invalid';b.passkey.additionalDomains=['https://config.example.invalid/']}],['mobile-redirect',b=>{b.oauth.mobileOverrideEnabled=true;b.oauth.mobileRedirectUri='invalid'}]])await invalid(label,mutate);
 assert.match((await invalid('clip-model',b=>b.machineLearning.clip.modelName='unknown-model-fixture')).message,/Unknown CLIP model/);assert.equal((await invalid('storage-template',b=>b.storageTemplate.template='{{missingFixtureToken}}')).message,'Invalid storage template');assert.equal((await invalid('smtp-connection',b=>{b.notifications.smtp.enabled=true;Object.assign(b.notifications.smtp.transport,{host:'127.0.0.1',port:1,secure:false,username:'',password:''})})).message,'Invalid SMTP configuration');
 // 所有原预设都由真实 HTTP 校验/保存，确保常用 block 模板没有被 Go 自定义规则误拒。
 for(const [i,template]of templates.presetOptions.entries()){const body=structuredClone(original);body.storageTemplate.template=template;await request('storage-preset-'+i,'PUT','/api/admin/config',200,body,adminToken);}
 const changed=structuredClone(original);changed.server.loginPageMessage='config fixture 1970';changed.theme.customCss=':root { --config-fixture-1970: 1; }';changed.image.thumbnail.format='jpeg';changed.image.thumbnail.quality=74;changed.job.metadataExtraction.concurrency=3;changed.trash.enabled='false';changed.ffmpeg.crf='24';changed.passkey.enabled=true;changed.passkey.domain='https://config.example.invalid';changed.unknownFixture={password:'synthetic-fixture-only'};changed.server.unknownFixture=true;
 const result=(await request('config-update','PUT','/api/admin/config',200,changed,undefined,{'x-api-key':keys.admin})).body;assert.equal(result.passkey.enabled,false);assert.equal(result.passkey.domain,'https://config.example.invalid');assert.equal(result.trash.enabled,false);assert.equal(result.ffmpeg.crf,24);assert(!('unknownFixture'in result));assert(!('unknownFixture'in result.server));assert.equal(result.server.loginPageMessage,'config fixture 1970');const partial=configRow();assert.equal(partial.passkey.enabled,true);assert.equal(partial.theme.customCss,changed.theme.customCss);assert(!('templates'in partial));assert(!('unknownFixture'in partial));assert.deepEqual((await request('config-readback','GET','/api/admin/config',200,undefined,adminToken)).body,result);assert.equal((await request('public-readback','GET','/api/public/config',200)).body.server.loginPageMessage,'config fixture 1970');assert.deepEqual((await request('defaults-stable','GET','/api/admin/config/defaults',200,undefined,adminToken)).body,defaultsBefore);
 // 实际原 worker 接收 ConfigUpdate 后应生成 JPEG 缩略图；等待事件传播不等于伪造完成状态。
 await new Promise(resolve=>setTimeout(resolve,300));const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="#2171b5"/><desc>${runID}</desc></svg>`);const uploaded=await upload('config-upload',token,bytes,'config.svg',201);assets.push(uploaded.id);await metadata(uploaded.id,user.id);const deadline=Date.now()+30000;let thumb;while(true){thumb=sql(`SELECT path FROM asset_file WHERE "assetId"=${uuid(uploaded.id)} AND type='thumbnail' AND NOT "isEdited";`);if(thumb)break;assert(Date.now()<deadline,'Original worker thumbnail missing');await new Promise(resolve=>setTimeout(resolve,100));}const thumbnail=execFileSync('docker',['exec',identity.project+'-worker-1','cat',thumb]);assert.equal(thumbnail.subarray(0,3).toString('hex'),'ffd8ff','Worker did not consume changed JPEG config');const media=await fetch(base+'/api/assets/'+uploaded.id+'/thumbnail?size=thumbnail',{headers:{Authorization:`Bearer ${token}`}});const actual=Buffer.from(await media.arrayBuffer());assert.equal(media.status,200);assert(actual.equals(thumbnail));records.push({label:'worker-updated-jpeg',method:'GET',path:'/api/assets/'+uploaded.id+'/thumbnail?size=thumbnail',status:media.status,expectedStatus:200,result:'passed',bytes:actual.length,sha1:createHash('sha1').update(actual).digest('hex')});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));
 const disabled=structuredClone(result);disabled.passwordLogin.enabled=false;await request('disable-password','PUT','/api/system-config',200,disabled,undefined,{'x-api-key':keys.system});assert.equal((await request('password-disabled','POST','/api/auth/login',401,credentials)).body.message,'Password login has been disabled');await request('invalid-login-before-disabled','POST','/api/auth/login',400,{});
 await request('enable-password','PUT','/api/admin/config',200,result,adminToken);await request('password-enabled','POST','/api/auth/login',201,credentials);
 protocolEvidence.push({kind:'Native config PUT validation, new/old API-key scopes, stored differences, current reads, original presets and real worker JPEG',realHTTPMedia:1,configurationWrite:'All success/failure mutations use public HTTP; SQL only independent checks and exact finally restoration of initial row presence',workerObserved:'Actual original worker generated JPEG after HTTP config update; bytes read through candidate HTTP match worker file',pending:'Full Handlebars grammar/SMTP mechanisms/Zod issues/JS coercion, concurrent writers, pubsub loss, logging/file env variants and client Socket.IO notifications remain unverified'});
}catch(error){failure={message:error.message};}
finally{
 try{await restoreConfig();}catch(error){failure??={message:error.message};}
 try{

  if(users.length){
   const ids=users.map(u=>uuid(u.id)).join(',');
   // 只操作本客户端通过 HTTP 新建的账号与媒体，通过公开删除请求交由原 worker 清理。
   // 账号与全部媒体均为本轮 HTTP 创建，原 worker 负责实际文件和资产清理。
   for(const user of users){const result=(await request('cleanup-user-worker','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken)).body;assert.equal(result.status,'removing');}
   const deadline=Date.now()+30000;let remaining;
   while(true){remaining=Number(sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id IN (${ids}); COMMIT;`));if(remaining===0)break;assert(Date.now()<deadline,'Original worker did not finish user deletion');await new Promise(resolve=>setTimeout(resolve,250));}
   cleanup={method:'HTTP deletion -> BullMQ -> original TypeScript worker; read-only database terminal check',remainingUsers:remaining};
   assert.equal(cleanup.remainingUsers,0);assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');for(const user of users){const result=execFileSync('docker',['exec',`${identity.project}-worker-1`,'sh','-c','test ! -d "$1" || find "$1" -type f','fixture-check','/data/upload/'+user.id],{encoding:'utf8'}).trim();assert.equal(result,'');}cleanup.remainingAssets=0;cleanup.remainingOriginalFiles=[];
  }
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'partial_config_update_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Config update subset; complete Handlebars/SMTP/schema/error/concurrency and lost-pubsub semantics remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
