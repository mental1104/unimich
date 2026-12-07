/** 用API专属数据库角色注入上传写入失败，核对错误、事务、配额、原片及恢复；原worker权限保持正常。 */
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
const runID=`dbwrite1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

const sockets=[],frames=[];
const composeFile=resolve(state,'compose.json'),originalText=readFileSync(composeFile,'utf8'),originalCompose=JSON.parse(originalText);
assert.equal(originalCompose.name,identity.project);assert.equal(originalCompose.services.api.environment.DB_DATABASE_NAME,'immich');assert(!originalCompose.services.api.environment.DB_URL);
const roleName='fixture_'+runID.replaceAll('-','_'),rolePassword=randomBytes(32).toString('hex');assert.match(roleName,/^fixture_dbwrite1970_[0-9]+_[a-f0-9]+$/);
writeFileSync(resolve(output,'original-compose.json'),originalText,{mode:0o600});writeFileSync(resolve(output,'db-role.json'),JSON.stringify({name:roleName}));
let roleCreated=false,configured=false,actor,member,media,album,observed;const fixturePasswords=[];
const peerBefore=Object.fromEntries(['worker','database','redis'].map(role=>[role,JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0]]));
for(const[role,peer]of Object.entries(peerBefore)){assert.equal(peer.Config.Labels['com.docker.compose.project'],identity.project);assert.equal(peer.Image,identity[role==='database'?'postgres':role]);}
/** safeText 只处理本轮私有日志/error文本，隐藏已知临时密码和内存会话；不输出原始环境。 */
function safeText(value){let text=String(value);for(const secret of [rolePassword,...fixturePasswords,adminToken,actor?.accessToken,member?.accessToken].filter(Boolean))text=text.replaceAll(secret,'<redacted>');return text;}
/** role 仅管理本轮固定角色；grant/deny改变测试API权限，默认postgres及原worker不变。
 * 返回独立权限及实际API会话探测；drop仅撤销本轮授权，不DROP OWNED或删除任何对象。
 */
function role(action){
 if(action==='create'){assert.equal(sql(`SELECT count(*) FROM pg_roles WHERE rolname='${roleName}';`),'0');sql(`CREATE ROLE "${roleName}" LOGIN PASSWORD '${rolePassword}';`);roleCreated=true;sql(`GRANT ALL PRIVILEGES ON DATABASE immich TO "${roleName}"; GRANT USAGE,CREATE ON SCHEMA public TO "${roleName}"; GRANT ALL PRIVILEGES ON ALL TABLES IN SCHEMA public TO "${roleName}"; GRANT ALL PRIVILEGES ON ALL SEQUENCES IN SCHEMA public TO "${roleName}"; GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA public TO "${roleName}";`);roleCreated=true;return {created:true};}
 if(action==='allow'){sql(`GRANT INSERT ON asset,asset_exif TO "${roleName}";`);return {granted:true};}
 if(action==='deny-asset'||action==='deny-exif'){sql(`REVOKE INSERT ON ${action==='deny-asset'?'asset':'asset_exif'} FROM "${roleName}";`);return {denied:true};}
 if(action==='probe')return JSON.parse(sql(`BEGIN READ ONLY; SELECT json_build_object('assetInsert',has_table_privilege('${roleName}','asset','INSERT'),'exifInsert',has_table_privilege('${roleName}','asset_exif','INSERT'),'assetSelect',has_table_privilege('${roleName}','asset','SELECT'),'userSelect',has_table_privilege('${roleName}','"user"','SELECT'),'workerInsert',has_table_privilege('postgres','asset','INSERT'),'apiSessions',(SELECT count(*) FROM pg_stat_activity WHERE usename='${roleName}')); COMMIT;`));
 if(action==='drop'){assert.equal(sql(`SELECT count(*) FROM pg_stat_activity WHERE usename='${roleName}';`),'0');sql(`REVOKE ALL PRIVILEGES ON ALL TABLES IN SCHEMA public FROM "${roleName}"; REVOKE ALL PRIVILEGES ON ALL SEQUENCES IN SCHEMA public FROM "${roleName}"; REVOKE ALL PRIVILEGES ON ALL FUNCTIONS IN SCHEMA public FROM "${roleName}"; REVOKE ALL PRIVILEGES ON SCHEMA public FROM "${roleName}"; REVOKE ALL PRIVILEGES ON DATABASE immich FROM "${roleName}"; DROP ROLE "${roleName}";`);roleCreated=false;return {deleted:true};}
 throw Error('Unknown role action');
}
/** configure 只重建API并等待真实ping；temporary选择本轮数据库角色，false按原字节恢复Compose。
 * 原worker/数据库/Redis容器必须保持身份和启动时间不变，任何就绪超时均进入finally恢复。
 */
async function configure(temporary){
 const next=structuredClone(originalCompose);if(temporary){next.services.api.environment.DB_USERNAME=roleName;next.services.api.environment.DB_PASSWORD=rolePassword;}
 writeFileSync(composeFile,temporary?JSON.stringify(next,null,2):originalText,{mode:0o600});configured=true;
 execFileSync('docker',['compose','-p',identity.project,'-f',composeFile,'up','-d','--no-deps','--force-recreate','api'],{stdio:'pipe'});
 await ready();
}
/** ready 只读等待当前API启动，按实时内部IP更新base，不重放业务操作。 */
async function ready(){const deadline=Date.now()+60000;while(Date.now()<deadline){const api=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(api.Image,identity.api);assert.equal(api.Config.Labels['com.docker.compose.project'],identity.project);base='http://'+api.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';try{const r=await fetch(base+'/api/server/ping',{signal:AbortSignal.timeout(1000)});if(r.ok)return;}catch{}await new Promise(resolve=>setTimeout(resolve,200));}throw Error('Owned API readiness timeout');}
/** logs 保存重建前的API日志，密码/会话从文本中移除；stage是固定本轮文件名。 */
function logs(stage){const value=spawnSync('docker',['logs','--timestamps',identity.project+'-api-1'],{encoding:'utf8',maxBuffer:16*1024*1024});writeFileSync(resolve(output,stage+'.log'),safeText((value.stdout||'')+(value.stderr||'')),{mode:0o600});}
/** snapshot 只读本轮账号的配额和资产/EXIF/任务行数，验证失败没有留下部分写入。 */
function snapshot(){return JSON.parse(sql(`BEGIN READ ONLY; SELECT json_build_object('assets',(SELECT count(*) FROM asset WHERE "ownerId"=${uuid(actor.id)}),'exif',(SELECT count(*) FROM asset_exif e JOIN asset a ON a.id=e."assetId" WHERE a."ownerId"=${uuid(actor.id)}),'tasks',(SELECT count(*) FROM fork_asset_task_status t JOIN asset a ON a.id=t."assetId" WHERE a."ownerId"=${uuid(actor.id)} AND t."taskName"='metadata-extraction'),'quota',(SELECT "quotaUsageInBytes" FROM "user" WHERE id=${uuid(actor.id)})); COMMIT;`));}
/** originalFiles 只枚举本轮owner原片目录，返回路径集合用于等待原worker清理未建档文件。 */
function originalFiles(){const program=String.raw`const fs=require('node:fs'),id=process.argv[1],files=[];if(!/^[a-f0-9-]{36}$/i.test(id))throw Error('Invalid fixture owner');function visit(path){if(!fs.existsSync(path))return;for(const e of fs.readdirSync(path,{withFileTypes:true})){const p=path+'/'+e.name;if(e.isDirectory())visit(p);else files.push(p);}}for(const folder of ['upload','library'])visit('/data/'+folder+'/'+id);console.log(JSON.stringify(files.sort()));`;return JSON.parse(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e',program,actor.id],{encoding:'utf8'}));}
/** observeUpload 上传bytes并保留故障期间实际HTTP，不把失败当成未写入；后续独立检查所有持久化状态。 */
async function observeUpload(bytes,filename){const form=new FormData();form.set('fileCreatedAt','1970-01-02T12:00:00.000Z');form.set('fileModifiedAt','1970-01-02T12:00:00.000Z');form.set('assetData',new Blob([bytes]),filename);const started=Date.now();try{const r=await fetch(base+'/api/assets',{method:'POST',headers:{Authorization:'Bearer '+actor.accessToken},body:form,signal:AbortSignal.timeout(15000)});return {status:r.status,body:await r.json(),elapsedMs:Date.now()-started};}catch(error){return {networkError:safeText(error.message),elapsedMs:Date.now()-started};}}

try{
 assert.equal(sql('BEGIN READ ONLY; SELECT count(*) FROM asset; COMMIT;'),'0');role('create');await configure(true);
 const probe=role('probe');assert(probe.assetInsert&&probe.exifInsert&&probe.assetSelect&&probe.userSelect&&probe.workerInsert&&probe.apiSessions>0);
 const adminCredentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));fixturePasswords.push(adminCredentials.password);adminToken=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body.accessToken;
 const credentials={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:runID,avatarColor:'blue',shouldChangePassword:false};fixturePasswords.push(credentials.password);const user=(await request('create-owner','POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actor={...(await request('login-owner','POST','/api/auth/login',201,credentials)).body,id:user.id};
 const bytes=label=>Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><desc>${runID}-${label}</desc><rect width="96" height="64" fill="#2171b5"/></svg>`),warm=bytes('warm');media=await upload('upload-owned',actor.accessToken,warm,'warm.svg',201);await metadata(media.id,actor.id);
 const initial=snapshot();assert.equal(initial.assets,1);assert.equal(initial.quota,warm.length);const initialFiles=originalFiles();observed={initial,cases:[]};
 for(const[target,name]of[['asset','denied-asset.svg'],['exif','denied-exif.svg']]){role('allow');role('deny-'+target);const permissions=role('probe');assert.equal(permissions[target==='asset'?'assetInsert':'exifInsert'],false);assert(permissions.assetSelect&&permissions.userSelect&&permissions.workerInsert&&permissions.apiSessions>0);const input=bytes(target),response=await observeUpload(input,name);const row={target,response,permissions,snapshot:snapshot()};observed.cases.push(row);writeFileSync(resolve(output,'fault-observation.json'),JSON.stringify(observed,null,2));assert.deepEqual(row.snapshot,initial);const deadline=Date.now()+15000;while(JSON.stringify(originalFiles())!==JSON.stringify(initialFiles)){assert(Date.now()<deadline,'Failed upload originals were not cleaned');await new Promise(resolve=>setTimeout(resolve,200));}row.originalFilesPreserved=true;}
 logs('fault-api');role('allow');observed.recovery=[];const inputs=[[media.id,warm]];
 for(const target of['asset','exif']){const input=bytes(target),created=await upload('recovery-'+target,actor.accessToken,input,'denied-'+target+'.svg',201);await metadata(created.id,actor.id);observed.recovery.push({target,id:created.id});inputs.push([created.id,input]);}
 observed.final=snapshot();assert.equal(observed.final.assets,3);assert.equal(observed.final.quota,inputs.reduce((sum,[,input])=>sum+input.length,0));observed.hashes=[];for(const[id,input]of inputs){const r=await fetch(base+'/api/assets/'+id+'/original',{headers:{Authorization:'Bearer '+actor.accessToken},signal:AbortSignal.timeout(10000)});assert.equal(r.status,200);const actual=Buffer.from(await r.arrayBuffer());assert(actual.equals(input));observed.hashes.push({id,bytes:actual.length,sha256:createHash('sha256').update(actual).digest('hex'),expectedSHA256:createHash('sha256').update(input).digest('hex')});}writeFileSync(resolve(output,'fault-observation.json'),JSON.stringify(observed,null,2));

}catch(error){failure={message:safeText(error.message)};}
finally{
 try{if(roleCreated)role('allow');if(configured){logs('before-restore-api');await configure(false);}if(roleCreated)role('drop');
 if(users.length){for(const user of users)await request('cleanup-owner','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);const deadline=Date.now()+30000;while(Number(sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id IN (${users.map(u=>uuid(u.id)).join(',')}); COMMIT;`))){assert(Date.now()<deadline,'Original worker cleanup timed out');await new Promise(resolve=>setTimeout(resolve,200));}assert.deepEqual(originalFiles(),[]);}
 assert.equal(sql('BEGIN READ ONLY; SELECT (SELECT count(*) FROM asset),(SELECT count(*) FROM "user" WHERE NOT "isAdmin"); COMMIT;'),'0|0');assert.equal(readFileSync(composeFile,'utf8'),originalText);
 for(const[role,before]of Object.entries(peerBefore)){const after=JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0];assert.equal(after.Id,before.Id);assert.equal(after.State.StartedAt,before.State.StartedAt);assert.equal(after.State.Running,true);}cleanup={configurationRestored:true,temporaryRoleDeleted:true,users:0,assets:0,originalFiles:0,workerAndDependenciesNotRestarted:true};
 }catch(error){failure??={message:safeText(error.message)};}
 const summary={kind:'database_write_fault_http_evidence',runID,apiImage:identity.api,requests:records.length,passed:records.filter(row=>row.result==='passed').length,failed:records.filter(row=>row.result==='failed').length,assertionsPassed:!failure,failure,observed,cleanup,scope:'API-only INSERT privilege denial on asset and asset_exif. Auth reads and original worker remain permitted. No database restart, disk full, sustained TCP outage or concurrency claim.',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
