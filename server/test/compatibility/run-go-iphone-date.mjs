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
const runID=`iphonedate1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

assert(['iphone-upload-state-r308','iphone-upload-reference-r308'].includes(state.split('/').at(-1)));const original=JSON.parse(readFileSync(resolve(state,'compose.json'))),root='/data/'+runID,archiveRoot=root+'/archive',historyRoot=root+'/history',snapshotRoot=root+'/private';let configured=false,library,ownedRoot=false;const proofs=[],ownedFiles=new Set();
/** ready 只观察本栈API恢复，不重放写请求。 */
async function ready(){const end=Date.now()+120000;while(true){try{if((await fetch(base+'/api/server/ping',{signal:AbortSignal.timeout(1500)})).ok)return;}catch{}assert(Date.now()<end,'API readiness timed out');await new Promise(done=>setTimeout(done,150));}}
/** configure 只替换当前独立API的备份配置；原worker/身份/卷保持不变，结束必须reset。 */
async function configure(extra={},reset=false){const config=structuredClone(original);if(!reset)Object.assign(config.services.api.environment,{IMMICH_FORK_IPHONE_BACKUP_LIBRARY_ID:library.id,IMMICH_FORK_IPHONE_BACKUP_ROOT:archiveRoot,IMMICH_FORK_IPHONE_BACKUP_TIME_ZONE:'Asia/Shanghai',IMMICH_FORK_IPHONE_BACKUP_SNAPSHOT_ROOT:snapshotRoot,...extra});configured=!reset;writeFileSync(resolve(state,'compose.json'),JSON.stringify(config,null,2));chmodSync(resolve(state,'compose.json'),0o600);execFileSync('docker',['compose','-p',identity.project,'-f',resolve(state,'compose.json'),'up','-d','--no-deps','--force-recreate','api'],{stdio:'pipe'});const c=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(c.Image,identity.api);base='http://'+c.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';await ready();}
/** files 仅操作本轮新建root，普通API测试不借此生成资产或伪造恢复结果。 */
function files(action,data={}){const program=`const fs=require('fs'),crypto=require('crypto'),assert=require('assert/strict'),v=JSON.parse(fs.readFileSync(0)),r=v.root;assert(new RegExp('^/data/iphonedate1970-[0-9]+-[a-f0-9]+$').test(r));const own=p=>{assert(typeof p==='string'&&p.startsWith(r+'/')&&!p.includes('/../'));return p};let result;if(v.action==='create'){assert(!fs.existsSync(r));fs.mkdirSync(r,{mode:0o700});for(const n of['archive','history','private','outside'])fs.mkdirSync(r+'/'+n,{mode:n==='private'?0o700:0o755});fs.chmodSync(r+'/private',0o700);result=true;}else if(v.action==='read'){const p=own(v.data.path),b=fs.readFileSync(p),s=fs.statSync(p,{bigint:true});result={bytes:b.length,sha1:crypto.createHash('sha1').update(b).digest('hex'),mode:Number(s.mode&0o777n),signature:s.dev+':'+s.ino+':'+s.size+':'+s.mtimeNs+':'+s.ctimeNs,inode:s.dev+':'+s.ino};}else if(v.action==='marker'){const p=own(v.data.path);fs.mkdirSync(require('path').dirname(p),{recursive:true});fs.writeFileSync(p,v.data.text,{flag:'wx'});result=true;}else if(v.action==='rename'){fs.renameSync(own(v.data.from),own(v.data.to));result=true;}else if(v.action==='link'){fs.symlinkSync(own(v.data.target),own(v.data.path));result=true;}else if(v.action==='unlink'){fs.unlinkSync(own(v.data.path));result=true;}else if(v.action==='exists'){result=fs.existsSync(own(v.data.path));}else if(v.action==='cleanup'){assert(fs.existsSync(r));fs.rmSync(r,{recursive:true});result=true;}else throw Error('Unknown owned file action');console.log(JSON.stringify(result));`;return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',program],{input:JSON.stringify({action,root,data}),encoding:'utf8'}));}
/** image 生成固定合成SVG，label只保证各用例内容不同，所有时间仍为1970年。 */
function image(label){return Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32"><rect width="32" height="32" fill="#2474c4"/><desc>${label}</desc></svg>`);}
/** upload 发送真实multipart并保存完整状态/错误正文；extra为原DTO，sidecar为可选原始XMP。 */
async function upload(label,token,bytes,name,expected=201,extra={},headers={},sidecar){const form=new FormData();for(const[k,v]of Object.entries({fileCreatedAt:'1970-01-02T12:00:00Z',fileModifiedAt:'1970-01-02T13:00:00Z',...extra}))form.set(k,v);form.set('assetData',new Blob([bytes]),name);if(sidecar)form.set('sidecarData',new Blob([sidecar]),name+'.xmp');const r=await fetch(base+'/api/assets',{method:'POST',headers:{Authorization:'Bearer '+token,...headers},body:form,signal:AbortSignal.timeout(30000)}),value=await r.json();records.push({label,method:'POST',path:'/api/assets',status:r.status,expectedStatus:expected,result:r.status===expected?'passed':'failed',inputSHA1:createHash('sha1').update(bytes).digest('hex'),response:redact(value)});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(r.status,expected,label);return value;}
/** published 独立核对外部资产/可信来源/原片，不把201或worker事件当文件存在证据。 */
function published(label,id,bytes,suffix,privateExpected=false){const row=JSON.parse(sql(`SELECT json_build_object('id',a.id,'ownerId',a."ownerId",'libraryId',a."libraryId",'path',a."originalPath",'external',a."isExternal",'algorithm',a."checksumAlgorithm",'checksum',encode(a.checksum,'hex'),'content',encode(a."contentChecksum",'hex'),'origin',(SELECT json_build_object('path',o."originalPath",'checksum',encode(o.checksum,'hex'),'recovery',encode(o.recovery,'base64'),'snapshot',o.snapshot)FROM fork_iphone_upload_origin o WHERE o."assetId"=a.id),'retained',(SELECT json_build_object('path',s.path,'checksum',encode(s.checksum,'hex'),'signature',s.signature)FROM fork_iphone_source_snapshot s WHERE s."sourceId"=a.id))FROM asset a WHERE id=${uuid(id)}`));assert.equal(row.libraryId,library.id,label);assert.equal(row.external,true);assert.equal(row.algorithm,'sha1-path');assert.equal(row.path,root+suffix);const sha=createHash('sha1').update(bytes).digest('hex');assert.equal(row.content,sha);assert.equal(row.checksum,createHash('sha1').update('path:'+row.path).digest('hex'));assert(row.origin);assert.equal(row.origin.path,row.path);assert.equal(row.origin.checksum,sha);const disk=files('read',{path:row.path});assert.equal(disk.sha1,sha);assert.equal(disk.bytes,bytes.length);if(privateExpected){assert(row.retained);assert(row.retained.path.startsWith(snapshotRoot+'/'+id+'/'));const retained=files('read',{path:row.retained.path});assert.equal(retained.sha1,sha);assert.equal(retained.mode,0o600);assert.equal(retained.signature,row.retained.signature);assert.notEqual(retained.inode,disk.inode);assert(row.origin.recovery);const recipe=JSON.parse((awaitGunzip(row.origin.recovery)));assert.equal(recipe.checksum,sha);}else{assert.equal(row.retained,null);assert.equal(row.origin.recovery,null);}ownedFiles.add(row.path);proofs.push({label,row,disk,privateExpected,inputSHA1:sha});return row;}
/** awaitGunzip 只解压本轮可信来源记录，用于独立比较配方JSON，不执行服务恢复代码。 */
function awaitGunzip(value){return gunzipSync(Buffer.from(value,'base64')).toString('utf8');}
const{gunzipSync}=await import('node:zlib');
try{await ready();let admin;if(existsSync(resolve(state,'admin.json')))admin=JSON.parse(readFileSync(resolve(state,'admin.json')));else{admin={email:'iphone-publication-admin@example.invalid',password:randomBytes(24).toString('hex'),name:'1970 publication admin'};await request('fixture-admin','POST','/api/auth/admin-sign-up',201,admin);writeFileSync(resolve(state,'admin.json'),JSON.stringify(admin),{mode:0o600});}adminToken=(await request('admin-login','POST','/api/auth/login',201,admin)).body.accessToken;const credentials={email:runID+'@example.invalid',password:randomBytes(24).toString('hex'),name:'1970 publication',shouldChangePassword:false,quotaSizeInBytes:0},user=(await request('fixture-user','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const token=(await request('fixture-login','POST','/api/auth/login',201,credentials)).body.accessToken;files('create');ownedRoot=true;library=(await request('fixture-library','POST','/api/libraries',201,{ownerId:user.id,name:'1970 publication',importPaths:[archiveRoot,historyRoot],exclusionPatterns:[]},adminToken)).body;await configure();
 const fixture=JSON.parse(readFileSync(resolve(repository,'server/go-api/internal/adapters/storage/testdata/backup-date-reference.json'))),collisions=new Map();
 // 路径预期来自冻结原版的真实元数据读取，不能用Go解析结果反过来生成预期。
 for(const sample of fixture.rows){const bytes=Buffer.from(sample.bytes,'base64'),result=await upload('date-'+sample.label,token,bytes,sample.label+'.jpg');const clock=sample.clock??'19700102_200000',index=collisions.get(clock)??0;collisions.set(clock,index+1);const suffix='/archive/'+clock.slice(0,4)+'/'+clock.slice(4,6)+'/IMG_'+clock+(index?'+'+index:'')+'.jpg';published('date-'+sample.label,result.id,bytes,suffix,true);}
}catch(error){failure={message:error.message,stack:error.stack};}
finally{try{if(configured)await configure({},true);if(library)await request('cleanup-library','DELETE','/api/libraries/'+library.id,204,undefined,adminToken);for(const user of users)await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);const ids=users.map(v=>uuid(v.id)).join(','),end=Date.now()+60000;if(ids){while(sql(`SELECT count(*)FROM "user"WHERE id IN(${ids})`)!=='0'){assert(Date.now()<end,'Owned publication cleanup timed out');await new Promise(done=>setTimeout(done,200));}assert.equal(sql(`SELECT count(*)FROM asset WHERE "ownerId"IN(${ids})`),'0');}if(ownedRoot){files('cleanup');ownedRoot=false;}cleanup={originalAPIEnvironmentRestored:!configured,remainingUsers:0,remainingAssets:0,ownedPublicationRootRemoved:!ownedRoot};}catch(error){failure??={message:error.message};cleanup={error:error.message};}const summary={kind:'configured_external_iphone_date_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(v=>v.result==='passed').length,failed:records.filter(v=>v.result==='failed').length,assertionsPassed:!failure,failure,cleanup,proofs,scope:'Synthetic1970 JPEG actual EXIF/XMP date selection, priority, offsets, invalid fallback, midnight rollover and loose formats; complete camera/vendor/timezone/backfill behavior not yet accepted',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));writeFileSync(resolve(output,'publication-proofs.json'),JSON.stringify(proofs,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;}

