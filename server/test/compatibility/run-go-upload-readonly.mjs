/** 只读挂载本轮账号的API上传目录，核对已有原片、worker控制账号、拒写清理和恢复。 */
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
const runID=`readonlyupload1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

let actor,control,observed,configured=false;
const passwords=[],composeFile=resolve(state,'compose.json'),originalText=readFileSync(composeFile,'utf8'),originalCompose=JSON.parse(originalText);
assert.equal(originalCompose.name,identity.project);writeFileSync(resolve(output,'original-compose.json'),originalText,{mode:0o600});
const dataMount=container.Mounts.find(m=>m.Destination==='/data');assert.equal(dataMount.Type,'volume');assert(dataMount.Name.startsWith(identity.project+'_'));
const dataVolume=JSON.parse(execFileSync('docker',['volume','inspect',dataMount.Name]))[0];assert.equal(dataMount.Source,dataVolume.Mountpoint);
const peerBefore=Object.fromEntries(['worker','database','redis'].map(role=>[role,JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0]]));
/** safeText 隐藏本轮内存凭据，不记录请求头或原始环境。 */
function safeText(value){let text=String(value);for(const secret of[...passwords,adminToken,actor?.accessToken,control?.accessToken].filter(Boolean))text=text.replaceAll(secret,'<redacted>');return text;}
/** ready 只读等待本轮API真实ping，更新内部IP；不重放业务操作。 */
async function ready(){const deadline=Date.now()+60000;while(Date.now()<deadline){const api=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(api.Image,identity.api);assert.equal(api.Config.Labels['com.docker.compose.project'],identity.project);base='http://'+api.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';try{const r=await fetch(base+'/api/server/ping',{signal:AbortSignal.timeout(1000)});if(r.ok)return;}catch{}await new Promise(resolve=>setTimeout(resolve,200));}throw Error('Owned API readiness timeout');}
/** configure 仅重建API，为readonly=true挂载已验证自有卷内的owner子目录；false恢复原字节配置。
 * 子挂载不创建宿主路径、无外部卷；worker继续使用原来的可写命名卷。
 */
async function configure(readonly){uuid(actor.id);const next=structuredClone(originalCompose),target='/data/upload/'+actor.id,source=dataMount.Source+'/upload/'+actor.id;
 if(readonly)next.services.api.volumes.push({type:'bind',source,target,read_only:true,bind:{create_host_path:false}});
 configured=true;writeFileSync(composeFile,readonly?JSON.stringify(next,null,2):originalText,{mode:0o600});execFileSync('docker',['compose','-p',identity.project,'-f',composeFile,'up','-d','--no-deps','--force-recreate','api'],{stdio:'pipe'});await ready();
 const api=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(api.HostConfig.Privileged,false);assert(!(api.HostConfig.CapAdd||[]).includes('SYS_ADMIN'));const child=api.Mounts.find(m=>m.Destination===target);
 if(readonly){assert.equal(child.Type,'bind');assert.equal(child.Source,source);assert.equal(child.RW,false);assert.equal(api.Mounts.find(m=>m.Destination==='/data').Name,dataMount.Name);writeFileSync(resolve(output,'readonly-mount.json'),JSON.stringify({ownerID:actor.id,volume:dataMount.Name,source,target,readOnly:true}));}
 else {assert.equal(child,undefined);configured=false;}
}
/** logs 保存本轮API去敏日志，供原版文件系统错误和500封套独立复核。 */
function logs(stage){const r=spawnSync('docker',['logs','--timestamps',identity.project+'-api-1'],{encoding:'utf8',maxBuffer:16*1024*1024});writeFileSync(resolve(output,stage+'.log'),safeText((r.stdout||'')+(r.stderr||'')),{mode:0o600});}
/** snapshot 只读取owner的行数、任务账本和配额，不扫描其他用户内容。 */
function snapshot(owner){return JSON.parse(sql(`BEGIN READ ONLY; SELECT json_build_object('assets',(SELECT count(*) FROM asset WHERE "ownerId"=${uuid(owner)}),'tasks',(SELECT count(*) FROM fork_asset_task_status t JOIN asset a ON a.id=t."assetId" WHERE a."ownerId"=${uuid(owner)} AND t."taskName"='metadata-extraction'),'quota',(SELECT "quotaUsageInBytes" FROM "user" WHERE id=${uuid(owner)})); COMMIT;`));}
/** files 只枚举owner的原片目录，返回排序路径用于识别失败请求残留。 */
function files(owner){uuid(owner);const code=String.raw`const fs=require('node:fs'),id=process.argv[1],out=[];if(!/^[a-f0-9-]{36}$/i.test(id))throw Error('Invalid fixture owner');function walk(p){if(!fs.existsSync(p))return;for(const e of fs.readdirSync(p,{withFileTypes:true})){const q=p+'/'+e.name;if(e.isDirectory())walk(q);else out.push(q);}}for(const folder of ['upload','library'])walk('/data/'+folder+'/'+id);console.log(JSON.stringify(out.sort()));`;return JSON.parse(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e',code,owner],{encoding:'utf8'}));}
/** workerWriteProbe 只在本轮owner目录写入并移除明确的夹具文件，证明worker视图仍可写。 */
function workerWriteProbe(){const code=String.raw`const fs=require('node:fs'),id=process.argv[1],name=process.argv[2];if(!/^[a-f0-9-]{36}$/i.test(id)||!/^readonlyupload1970-[0-9]+-[a-f0-9]+$/.test(name))throw Error('Invalid fixture identity');const p='/data/upload/'+id+'/.fixture-'+name;fs.writeFileSync(p,'fixture-only',{flag:'wx'});if(fs.readFileSync(p,'utf8')!=='fixture-only')throw Error('Fixture readback failed');fs.unlinkSync(p);console.log(JSON.stringify({writable:true,probeRemoved:true}));`;return JSON.parse(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e',code,actor.id,runID],{encoding:'utf8'}));}
/** observeUpload 对本轮只读目录发起实际multipart，返回真实错误响应或有界网络错误。 */
async function observeUpload(bytes){const form=new FormData();form.set('fileCreatedAt','1970-01-02T12:00:00.000Z');form.set('fileModifiedAt','1970-01-02T12:00:00.000Z');form.set('assetData',new Blob([bytes]),'readonly.svg');const started=Date.now();try{const r=await fetch(base+'/api/assets',{method:'POST',headers:{Authorization:'Bearer '+actor.accessToken},body:form,signal:AbortSignal.timeout(15000)});return {status:r.status,body:await r.json(),elapsedMs:Date.now()-started};}catch(error){return {networkError:safeText(error.message),elapsedMs:Date.now()-started};}}
/** download 验证token可读取id原片且与expected完全相同，返回独立摘要与长度。 */
async function download(id,token,expected){const r=await fetch(base+'/api/assets/'+id+'/original',{headers:{Authorization:'Bearer '+token},signal:AbortSignal.timeout(10000)});assert.equal(r.status,200);const bytes=Buffer.from(await r.arrayBuffer());assert(bytes.equals(expected));return {id,bytes:bytes.length,sha256:createHash('sha256').update(bytes).digest('hex'),expectedSHA256:createHash('sha256').update(expected).digest('hex')};}
try{
 assert.equal(sql('BEGIN READ ONLY; SELECT count(*) FROM asset; COMMIT;'),'0');const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));passwords.push(credentials.password);adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const actors=[];for(const name of['target','control']){const input={email:runID+'-'+name+'@example.invalid',password:randomBytes(20).toString('hex'),name,avatarColor:'blue',shouldChangePassword:false};passwords.push(input.password);const user=(await request('create-'+name,'POST','/api/admin/users',201,input,adminToken)).body;users.push({id:user.id});actors.push({...((await request('login-'+name,'POST','/api/auth/login',201,input)).body),id:user.id});}[actor,control]=actors;
 const bytes=name=>Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><desc>${runID}-${name}</desc><rect width="96" height="64" fill="#557799"/></svg>`),warm=bytes('warm'),failed=bytes('failed'),other=bytes('control');
 const warmAsset=await upload('upload-owned',actor.accessToken,warm,'warm.svg',201);await metadata(warmAsset.id,actor.id);const initial=snapshot(actor.id),initialFiles=files(actor.id);assert.equal(initial.assets,1);assert.equal(initial.quota,warm.length);
 await configure(true);observed={initial,workerProbe:workerWriteProbe(),existingDuringFault:await download(warmAsset.id,actor.accessToken,warm)};const response=await observeUpload(failed);observed.response=response;observed.afterFailure=snapshot(actor.id);writeFileSync(resolve(output,'fault-observation.json'),JSON.stringify(observed,null,2));assert.deepEqual(observed.afterFailure,initial);assert.deepEqual(files(actor.id),initialFiles);
 const controlAsset=await upload('control-upload-during-fault',control.accessToken,other,'control.svg',201);const controlTask=await metadata(controlAsset.id,control.id);observed.control={id:controlAsset.id,state:controlTask.state,attempts:controlTask.attempts,snapshot:snapshot(control.id),original:await download(controlAsset.id,control.accessToken,other)};logs('fault-api');
 await configure(false);const recovered=await upload('recovery-same-content',actor.accessToken,failed,'readonly.svg',201);const recoveredTask=await metadata(recovered.id,actor.id);observed.recovery={id:recovered.id,state:recoveredTask.state,attempts:recoveredTask.attempts,snapshot:snapshot(actor.id),original:await download(recovered.id,actor.accessToken,failed)};observed.existingAfterRecovery=await download(warmAsset.id,actor.accessToken,warm);assert.equal(observed.recovery.snapshot.assets,2);assert.equal(observed.recovery.snapshot.quota,warm.length+failed.length);writeFileSync(resolve(output,'fault-observation.json'),JSON.stringify(observed,null,2));
}catch(error){failure={message:safeText(error.message)};}
finally{
 try{if(configured){logs('before-restore-api');await configure(false);}for(const user of users)await request('cleanup-owner','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);if(users.length){const deadline=Date.now()+30000;while(Number(sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id IN (${users.map(u=>uuid(u.id)).join(',')}); COMMIT;`))){assert(Date.now()<deadline,'Original worker cleanup timed out');await new Promise(resolve=>setTimeout(resolve,200));}for(const user of users)assert.deepEqual(files(user.id),[]);}
 assert.equal(sql('BEGIN READ ONLY; SELECT (SELECT count(*) FROM asset),(SELECT count(*) FROM "user" WHERE NOT "isAdmin"); COMMIT;'),'0|0');assert.equal(readFileSync(composeFile,'utf8'),originalText);for(const[role,before]of Object.entries(peerBefore)){const after=JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0];assert.equal(after.Id,before.Id);assert.equal(after.State.StartedAt,before.State.StartedAt);assert.equal(after.State.Running,true);}cleanup={configurationRestored:true,readonlyMountRemoved:true,users:0,assets:0,originalFiles:0,workerAndDependenciesNotRestarted:true};
 }catch(error){failure??={message:safeText(error.message)};}
 const summary={kind:'upload_readonly_http_evidence',runID,apiImage:identity.api,requests:records.length,passed:records.filter(row=>row.result==='passed').length,failed:records.filter(row=>row.result==='failed').length,assertionsPassed:!failure,failure,observed,cleanup,scope:'API-only read-only mount of own upload directory with original worker writable; existing media read, independent control upload, and same-content recovery. No disk-full/inode exhaustion/device loss/concurrency claim.',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}

