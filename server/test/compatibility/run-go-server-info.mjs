/** 通过独立 HTTP 客户端验证只读服务器信息、配置可见范围与统计；只接受归属明确的隔离栈。 */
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
const runID=`serverinfo1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

let originalConfig;
/** setConfig 仅在已验证专用隔离库设置 system-config 的 JSON 差异夹具，不计配置写 API 验收。 */
function setConfig(value){const encoded=Buffer.from(JSON.stringify(value)).toString('base64');sql(`INSERT INTO system_metadata(key,value) VALUES ('system-config',convert_from(decode('${encoded}','base64'),'UTF8')::jsonb) ON CONFLICT(key) DO UPDATE SET value=excluded.value;`);}
/** restoreConfig 精确恢复先前配置行或删除原本不存在的行；所有异常仍执行本轮账号清理。 */
function restoreConfig(){if(originalConfig===undefined)return;if(originalConfig===null)sql("DELETE FROM system_metadata WHERE key='system-config';");else setConfig(originalConfig);originalConfig=undefined;}
try{
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 const credentials={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:'server info fixture',shouldChangePassword:false};const user=(await request('create-user','POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});const token=(await request('login-user','POST','/api/auth/login',201,credentials)).body.accessToken;
 const histories=(await request('history','GET','/api/server/version-history',200)).body;assert(histories.length>=1);assert(histories.some(x=>x.version==='3.4.2'));for(const row of histories){uuid(row.id);assert(Number.isFinite(Date.parse(row.createdAt)));}assert.deepEqual(histories.map(x=>x.version),JSON.parse(sql('SELECT COALESCE(json_agg(version ORDER BY "createdAt" DESC),\'[]\'::json) FROM version_history;')));
 for(const path of ['/api/server/features','/api/server/config','/api/server/media-types','/api/public/config','/api/public/config/defaults'])await request('public-'+path,'GET',path,200);
 const media=(await request('media-types','GET','/api/server/media-types',200)).body;assert(media.image.includes('.svg'));assert(media.video.includes('.mp4'));assert(media.sidecar.includes('.xmp'));
 for(const path of ['/api/config','/api/config/defaults','/api/server/about','/api/server/storage','/api/server/apk-links','/api/server/version-check']){await request('user-'+path,'GET',path,200,undefined,token);await request('anonymous-denied-'+path,'GET',path,401);}
 for(const path of ['/api/admin/config','/api/admin/config/defaults','/api/system-config','/api/system-config/defaults','/api/server/statistics']){await request('admin-'+path,'GET',path,200,undefined,adminToken);await request('user-denied-'+path,'GET',path,403,undefined,token);await request('anonymous-denied-'+path,'GET',path,401);}
 const key=(await request('restricted-key','POST','/api/api-keys',201,{permissions:['server.about'],name:'server-only'},token)).body;await request('key-about','GET','/api/server/about',200,undefined,undefined,{'x-api-key':key.secret});await request('key-config-denied','GET','/api/config',403,undefined,undefined,{'x-api-key':key.secret});
 const disk=(await request('disk-math','GET','/api/server/storage',200,undefined,token)).body;const total=Number(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','require("fs").statfs("/data/library",(e,s)=>{if(e)throw e;console.log(s.blocks*s.bsize)})'],{encoding:'utf8'}));assert.equal(disk.diskSizeRaw,total);assert(disk.diskAvailableRaw<=disk.diskSizeRaw);assert.equal(disk.diskUsagePercentage,Math.round(disk.diskUseRaw/disk.diskSizeRaw*10000)/100);
 originalConfig=JSON.parse(sql("SELECT COALESCE((SELECT value FROM system_metadata WHERE key='system-config'),'null'::jsonb);"));const defaults=(await request('defaults-before','GET','/api/admin/config/defaults',200,undefined,adminToken)).body;
 // 仅修改专用栈的全局差异夹具，真实读取链必须同时影响旧公开、public/user/admin 投影。
 setConfig({server:{loginPageMessage:'fixture login 1970',externalDomain:'https://config.example.invalid/path?ignored=true',publicUsers:false},theme:{customCss:':root { --server-fixture-1970: 1; }'},passwordLogin:{enabled:false},map:{enabled:false},machineLearning:{enabled:true,clip:{enabled:false}},notifications:{smtp:{transport:{password:'synthetic-only-secret'}}},passkey:{enabled:true}});
 const current=(await request('admin-current','GET','/api/admin/config',200,undefined,adminToken)).body;assert.equal(current.server.externalDomain,'https://config.example.invalid');assert.equal(current.passkey.enabled,false);assert.equal(current.notifications.smtp.transport.password,'synthetic-only-secret');
 const pub=(await request('public-current','GET','/api/public/config',200)).body;assert.equal(pub.server.loginPageMessage,'fixture login 1970');assert(!('notifications'in pub));assert(!('externalDomain'in pub.server));assert(!JSON.stringify(pub).includes('synthetic-only-secret'));
 const regular=(await request('user-current','GET','/api/config',200,undefined,token)).body;assert.equal(regular.server.externalDomain,'https://config.example.invalid');assert.equal(regular.server.publicUsers,false);assert(!('transport'in regular.notifications.smtp));assert(!JSON.stringify(regular).includes('synthetic-only-secret'));
 const legacy=(await request('legacy-current','GET','/api/server/config',200)).body;assert.equal(legacy.externalDomain,'https://config.example.invalid');assert.equal(legacy.loginPageMessage,'fixture login 1970');const features=(await request('features-current','GET','/api/server/features',200)).body;assert.equal(features.map,false);assert.equal(features.passwordLogin,false);assert.equal(features.smartSearch,false);assert.equal(features.duplicateDetection,false);assert.equal(features.facialRecognition,true);
 assert.deepEqual((await request('defaults-unchanged','GET','/api/admin/config/defaults',200,undefined,adminToken)).body,defaults);const css=await request('custom-css','GET','/custom.css',200);assert.match(css.headers.get('content-type'),/^text\/css/);assert.equal(css.body,':root { --server-fixture-1970: 1; }');restoreConfig();
 const baseline=(await request('statistics-before','GET','/api/server/statistics',200,undefined,adminToken)).body;const userBefore=baseline.usageByUser.find(x=>x.userId===user.id);assert.equal(userBefore.photos,0);assert.equal(userBefore.usage,0);
 const mediaRows=[];for(const label of ['normal','hidden','locked']){const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64"/><desc>${runID}-${label}</desc></svg>`);const row=await upload('upload-'+label,token,bytes,label+'.svg',201);assets.push(row.id);await metadata(row.id,user.id);mediaRows.push({...row,bytes:bytes.length});}await request('hidden','PUT','/api/assets/'+mediaRows[1].id,200,{visibility:'hidden'},token);await request('pin-set','POST','/api/auth/pin-code',204,{pinCode:'246810'},token);await request('pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'246810'},token);await request('locked','PUT','/api/assets/'+mediaRows[2].id,200,{visibility:'locked'},token);
 const stats=(await request('statistics-after','GET','/api/server/statistics',200,undefined,adminToken)).body;const own=stats.usageByUser.find(x=>x.userId===user.id);assert.equal(own.photos,2);assert.equal(own.videos,0);assert.equal(own.usage,mediaRows.reduce((n,x)=>n+x.bytes,0));assert.equal(own.usagePhotos,own.usage);assert.equal(stats.photos,baseline.photos+2);assert.equal(stats.usage,baseline.usage+own.usage);for(const field of ['photos','videos','usage','usagePhotos','usageVideos'])assert.equal(stats[field],stats.usageByUser.reduce((n,x)=>n+x[field],0));
 await request('trash-count','DELETE','/api/assets',204,{ids:[mediaRows[0].id]},token);const trashed=(await request('statistics-trashed-excluded','GET','/api/server/statistics',200,undefined,adminToken)).body;assert.equal(trashed.usageByUser.find(x=>x.userId===user.id).photos,1);
 protocolEvidence.push({kind:'Native read-only discovery/configuration, permissions, real media statistics and statfs',realHTTPMedia:3,privateConfigurationFixture:'Exact system-config row in owned isolated database, restored before cleanup; not configuration mutation API acceptance',pending:'Configuration PUT validation/events, file-config schema validation, metadata corruption, licensing, external volumes and concurrency remain unverified'});
}catch(error){failure={message:error.message};}
finally{
 try{restoreConfig();}catch(error){failure??={message:error.message};}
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
 const summary={kind:'partial_server_info_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Read-only server/configuration subset; config mutation, full schema validation, external volumes and concurrency remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
