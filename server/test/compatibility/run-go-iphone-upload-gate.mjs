/** 通过独立 HTTP 客户端验证 Go 媒体上传、判重及原 worker 处理闭环；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {createRequire} from 'node:module';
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
const runID=`iphonegate1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
function sql(statement){return execFileSync('docker',['exec','-i',`${identity.project}-database-1`,'psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}

/** 验证 value 是本轮可安全用于精确 SQL 清理的 UUID，返回单引号包裹的 SQL UUID 常量。 */
function uuid(value){assert.match(value,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);return `'${value}'`;}

assert(['iphone-upload-state-r308','iphone-upload-reference-r308'].includes(state.split('/').at(-1)),'Dedicated owned gate stack required');const original=JSON.parse(readFileSync(resolve(state,'compose.json'))),root='/data/'+runID;let configured=false,library;const checks=[];
/** ready 只等待本栈实际ping恢复，不重新提交任何业务请求。 */
async function ready(){const end=Date.now()+120000;while(true){try{if((await fetch(base+'/api/server/ping',{signal:AbortSignal.timeout(1500)})).ok)return;}catch{}assert(Date.now()<end,'Configured API readiness timed out');await new Promise(done=>setTimeout(done,200));}}
/** configure 只重建本栈API的备份环境；worker、卷、镜像保持冻结，reset恢复内存中的原配置。 */
async function configure(mode){const config=structuredClone(original);if(mode!=='reset'){Object.assign(config.services.api.environment,{IMMICH_FORK_IPHONE_BACKUP_LIBRARY_ID:library.id,IMMICH_FORK_IPHONE_BACKUP_ROOT:root,IMMICH_FORK_IPHONE_BACKUP_UPLOADS_ENABLED:mode==='all'?'false':'true',IMMICH_FORK_IPHONE_BACKUP_VIDEOS_ENABLED:'false'});}configured=mode!=='reset';writeFileSync(resolve(state,'compose.json'),JSON.stringify(config,null,2));chmodSync(resolve(state,'compose.json'),0o600);execFileSync('docker',['compose','-p',identity.project,'-f',resolve(state,'compose.json'),'up','-d','--no-deps','--force-recreate','api'],{stdio:'pipe'});const c=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(c.Image,identity.api);assert.equal(c.Config.Labels['com.docker.compose.project'],identity.project);base='http://'+c.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';await ready();}
/** upload 发送同一原multipart；headers可携带预检摘要，key只在内存用于分享身份。 */
async function upload(label,token,bytes,name,status,headers={},key){const form=new FormData();form.set('fileCreatedAt','1970-01-02T12:00:00Z');form.set('fileModifiedAt','1970-01-02T12:00:00Z');form.set('assetData',new Blob([bytes]),name);const r=await fetch(base+'/api/assets'+(key?'?key='+encodeURIComponent(key):''),{method:'POST',headers:{...(token?{Authorization:'Bearer '+token}:{}),...headers},body:form,signal:AbortSignal.timeout(20000)}),body=await r.json();records.push({label,method:'POST',path:key?'/api/assets?key=<redacted>':'/api/assets',status:r.status,expectedStatus:status,result:r.status===status?'passed':'failed',response:redact(body)});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(r.status,status,label);return body;}
try{await ready();let admin;if(existsSync(resolve(state,'admin.json')))admin=JSON.parse(readFileSync(resolve(state,'admin.json')));else{admin={email:'iphone-gate-admin@example.invalid',password:randomBytes(24).toString('hex'),name:'1970 gate admin'};await request('fixture-admin','POST','/api/auth/admin-sign-up',201,admin);writeFileSync(resolve(state,'admin.json'),JSON.stringify(admin),{mode:0o600});}adminToken=(await request('admin-login','POST','/api/auth/login',201,admin)).body.accessToken;const actors=[];for(const suffix of['owner','other']){const credentials={email:runID+'-'+suffix+'@example.invalid',password:randomBytes(24).toString('hex'),name:'1970 '+suffix,shouldChangePassword:false},user=(await request('fixture-user-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);actors.push({id:user.id,token:(await request('fixture-login-'+suffix,'POST','/api/auth/login',201,credentials)).body.accessToken});}const[a,b]=actors;
 const image=Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32"><rect width="32" height="32" fill="#2474c4"/></svg>'),existing=await upload('fixture-existing-photo',a.token,image,'1970-existing.svg',201);library=(await request('fixture-library','POST','/api/libraries',201,{ownerId:a.id,name:'1970 gate library',importPaths:[root]},adminToken)).body;const share=(await request('fixture-share','POST','/api/shared-links',201,{type:'INDIVIDUAL',assetIds:[existing.id],allowUpload:true},a.token)).body;
 await configure('all');const before=Number(sql(`SELECT count(*)FROM asset WHERE "ownerId"=${uuid(a.id)}`));const photo=await upload('all-paused-owner-photo',a.token,Buffer.concat([image,Buffer.from('<!--paused1970-->')]),'1970-paused.svg',503);assert.equal(photo.message,'Photo backup is being prepared; retry later');await upload('all-paused-owner-video',a.token,Buffer.from('synthetic denied before decoding'),'1970-paused.mp4',503);assert.equal(Number(sql(`SELECT count(*)FROM asset WHERE "ownerId"=${uuid(a.id)}`)),before);const duplicate=await upload('all-paused-known-precheck',a.token,image,'1970-existing.svg',200,{'x-immich-checksum':createHash('sha1').update(image).digest('base64')});assert.equal(duplicate.id,existing.id);
 await upload('all-paused-other-user-normal',b.token,image,'1970-other.svg',201);const shared=await upload('all-paused-share-bypass',undefined,Buffer.concat([image,Buffer.from('<!--share1970-->')]),'1970-share.svg',201,{},share.key);assert.equal(sql(`SELECT count(*)FROM shared_link_asset WHERE "sharedLinkId"=${uuid(share.id)}AND "assetId"=${uuid(shared.id)}`),'1');checks.push('all-paused503 before new assets; known precheck200; unrelated user and permitted shared upload bypass');
 await configure('videos');const video=await upload('videos-paused-owner',a.token,Buffer.from('synthetic denied after multipart'),'1970-video.MP4',503);assert.equal(video.message,'Video backup is paused; photos only for now');await upload('videos-paused-other-user-normal',b.token,Buffer.concat([image,Buffer.from('<!--other1970-->')]),'1970-other-two.svg',201);checks.push('video-only503 uses actual filename type; unrelated user keeps ordinary upload');
}catch(error){failure={message:error.message,stack:error.stack};}
finally{try{if(configured)await configure('reset');if(library){await request('cleanup-library','DELETE','/api/libraries/'+library.id,204,undefined,adminToken);}for(const user of users)await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);const ids=users.map(v=>uuid(v.id)).join(',');const end=Date.now()+60000;if(ids){while(sql(`SELECT count(*)FROM "user"WHERE id IN(${ids})`)!=='0'){assert(Date.now()<end,'Owned user cleanup timed out');await new Promise(done=>setTimeout(done,200));}assert.equal(sql(`SELECT count(*)FROM asset WHERE "ownerId"IN(${ids})`),'0');}cleanup={originalAPIEnvironmentRestored:!configured,remainingUsers:0,remainingAssets:0};}catch(error){failure??={message:error.message};cleanup={error:error.message};}const summary={kind:'configured_iphone_upload_gate_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(v=>v.result==='passed').length,failed:records.filter(v=>v.result==='failed').length,assertionsPassed:!failure,failure,cleanup,checks,scope:'Dedicated synthetic library: all uploads paused, videos paused, known duplicate precheck, nonowner/shared bypass; configured-owner external publication remains unverified and incomplete',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;}

