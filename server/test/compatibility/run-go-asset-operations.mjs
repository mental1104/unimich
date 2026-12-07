/** 通过独立 HTTP 客户端验证资产统计、批量上传判重与真实任务队列/账本；只接受归属明确的隔离栈。 */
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
const runID=`assetops1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

const queueNames=['metadataExtraction','thumbnailGeneration','faceDetection','videoConversion'];const pauses=[];const jobReceipts=[];const mediaInputs=[];
/** control 使用已核验 worker 中的原 BullMQ，只读取/暂停/恢复本项目固定队列；不制造完成状态或清空队列。 */
function control(action,name,data={}){assert(queueNames.includes(name));const program=`const{Queue}=require('/usr/src/app/server/node_modules/bullmq');let input='';process.stdin.on('data',x=>input+=x).on('end',async()=>{let q;try{const v=JSON.parse(input);if(!['metadataExtraction','thumbnailGeneration','faceDetection','videoConversion'].includes(v.name))throw Error('Invalid fixture queue');q=new Queue(v.name,{connection:{host:process.env.REDIS_HOSTNAME||'redis',port:Number(process.env.REDIS_PORT||6379),password:process.env.REDIS_PASSWORD||undefined,db:Number(process.env.REDIS_DBINDEX||0)},prefix:'immich_bull',skipMetasUpdate:true});if(v.action==='pause')await q.pause();else if(v.action==='restore'){if(v.data.paused)await q.pause();else await q.resume();}else if(v.action!=='snapshot')throw Error('Invalid fixture action');const jobs=await q.getJobs(['wait','paused','prioritized','active','delayed','failed','completed'],0,-1,true);process.stdout.write(JSON.stringify({paused:await q.isPaused(),active:await q.getActiveCount(),jobs:jobs.map(j=>({id:j.id,name:j.name,data:j.data,opts:j.opts}))}));}catch(e){process.stderr.write(e.message);process.exitCode=1;}finally{if(q)await q.close();}});`;return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',program],{input:JSON.stringify({action,name,data}),encoding:'utf8',timeout:15000}));}
/** ledger 在只读事务中读取本次 assetID/task 的真实阶段，不更新任务状态或代次。 */
function ledger(assetID,task){assert(['metadata-extraction','thumbnail-generation','face-detection','video-encoding'].includes(task));return JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('status',status,'attempts',attempts,'generation',generation,'errorMessage',"errorMessage")),'[]'::json) FROM fork_asset_task_status WHERE "assetId"=${uuid(assetID)} AND "taskName"='${task}'; COMMIT;`))[0];}
/** waitFor 在 timeout 内观察 predicate 的实际终态；不改变系统状态或放宽失败断言。 */
async function waitFor(label,predicate,timeout=60000){const deadline=Date.now()+timeout;while(!predicate()){assert(Date.now()<deadline,label);await new Promise(resolve=>setTimeout(resolve,250));}}
/** statistics 独立 SQL 统计当前 actor 的过滤结果，要求与公开 HTTP 正文完全一致。 */
async function statistics(label,token,userID,query={}){const params=new URLSearchParams(query);const body=(await request(label,'GET','/api/assets/statistics'+(params.size?'?'+params:''),200,undefined,token)).body;const conditions=[`"ownerId"=${uuid(userID)}`];if(query.visibility)conditions.push(`visibility='${query.visibility}'`);else conditions.push("visibility IN ('timeline','archive')");if(query.isFavorite)conditions.push(`"isFavorite"=${query.isFavorite}`);conditions.push(query.isTrashed==='true'?"\"deletedAt\" IS NOT NULL AND status!='deleted'":"\"deletedAt\" IS NULL");const expected=JSON.parse(sql(`BEGIN READ ONLY; SELECT json_build_object('images',count(*) FILTER(WHERE type='IMAGE'),'videos',count(*) FILTER(WHERE type='VIDEO'),'total',count(*) FILTER(WHERE type IN ('IMAGE','VIDEO','AUDIO','OTHER'))) FROM asset WHERE ${conditions.join(' AND ')}; COMMIT;`));assert.deepEqual(body,expected);return body;}
/** precheck 比较 items 对应的原 results 数组，expected 包含原输入顺序和回收状态；无上传/数据库写入。 */
async function precheck(label,token,items,expected,headers={}){const body=(await request(label,'POST','/api/assets/bulk-upload-check',200,{assets:items},token,headers)).body;assert.deepEqual(body,{results:expected});return body;}
try{
 adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 const actors=[];for(const label of ['owner','other']){const credentials={email:runID+'-'+label+'@example.invalid',password:'SyntheticOps1970!',name:'Asset operations 1970 '+label};const user=(await request('create-'+label,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const token=(await request('login-'+label,'POST','/api/auth/login',201,credentials)).body.accessToken;actors.push({...user,token});}
 const [owner,other]=actors;const adminID=(await request('admin-me','GET','/api/users/me',200,undefined,adminToken)).body.id;
 assert.deepEqual(await statistics('statistics-empty',owner.token,owner.id),{images:0,videos:0,total:0});assert.deepEqual((await request('bulk-empty-original-sql-error','POST','/api/assets/bulk-upload-check',500,{assets:[]},owner.token)).body,{message:'Failed to check bulk upload'});
 for(let i=0;i<4;i++){const bytes=execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e',`const sharp=require('sharp');sharp({create:{width:40,height:30,channels:3,background:{r:${40+i*40},g:100,b:200}}}).withExif({IFD2:{DateTimeOriginal:'1970:01:02 12:00:00',OffsetTimeOriginal:'+00:00'}}).jpeg().toBuffer().then(x=>process.stdout.write(x));`]);const asset=await upload('upload-'+i,owner.token,bytes,'operations-'+i+'.jpg',201);assets.push(asset.id);await metadata(asset.id,owner.id);mediaInputs.push({...asset,bytes,checksum:createHash('sha1').update(bytes).digest('hex')});}
 await request('favorite-asset','PUT','/api/assets/'+mediaInputs[0].id,200,{isFavorite:true},owner.token);await request('archive-asset','PUT','/api/assets/'+mediaInputs[1].id,200,{visibility:'archive'},owner.token);await request('hidden-asset','PUT','/api/assets/'+mediaInputs[2].id,200,{visibility:'hidden'},owner.token);
 await request('pin-create','POST','/api/auth/pin-code',204,{pinCode:'246810'},owner.token);await request('pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'246810'},owner.token);await request('locked-asset','PUT','/api/assets/'+mediaInputs[3].id,200,{visibility:'locked'},owner.token);await request('pin-lock','POST','/api/auth/session/lock',204,undefined,owner.token);
 assert.equal((await statistics('default-excludes-hidden-locked',owner.token,owner.id)).total,2);for(const query of [{visibility:'timeline'},{visibility:'archive'},{visibility:'hidden'},{isFavorite:'true'},{isFavorite:'false'},{isTrashed:'true'},{visibility:'archive',isFavorite:'false'}])await statistics('statistics-'+JSON.stringify(query),owner.token,owner.id,query);
 await request('statistics-locked-denied','GET','/api/assets/statistics?visibility=locked',401,undefined,owner.token);await request('pin-reunlock','POST','/api/auth/session/unlock',204,{pinCode:'246810'},owner.token);assert.equal((await statistics('statistics-locked-elevated',owner.token,owner.id,{visibility:'locked'})).total,1);await statistics('other-user-zero',other.token,other.id);await statistics('admin-does-not-see-other-assets',adminToken,adminID);
 const known=mediaInputs[0],missing=createHash('sha1').update('not uploaded 1970').digest('hex');const mixed=[{id:'first',checksum:known.checksum},{id:'base64',checksum:Buffer.from(known.checksum,'hex').toString('base64')},{id:'repeat',checksum:known.checksum.toUpperCase()},{id:'new',checksum:missing},{id:'',checksum:''},{id:'odd-hex',checksum:known.checksum+'f'},{id:'invalid-tail',checksum:known.checksum+'Z!'}];const duplicate=id=>({id,action:'reject',reason:'duplicate',assetId:known.id,isTrashed:false});await precheck('bulk-mixed',owner.token,mixed,[duplicate('first'),duplicate('base64'),duplicate('repeat'),{id:'new',action:'accept'},{id:'',action:'accept'},duplicate('odd-hex'),duplicate('invalid-tail')]);await precheck('bulk-other-user',other.token,[mixed[0]],[{id:'first',action:'accept'}]);
 await request('trash-known','DELETE','/api/assets',204,{ids:[known.id]},owner.token);await precheck('bulk-trashed',owner.token,[mixed[0]],[{...duplicate('first'),isTrashed:true}]);await statistics('statistics-trash',owner.token,owner.id,{isTrashed:'true'});await statistics('statistics-live-after-trash',owner.token,owner.id);await request('restore-known','POST','/api/trash/restore/assets',200,{ids:[known.id]},owner.token);
 const key=(await request('operations-upload-key','POST','/api/api-keys',201,{name:runID,permissions:['asset.upload']},owner.token)).body;await precheck('bulk-upload-key',undefined,[mixed[0]],[duplicate('first')],{'x-api-key':key.secret});await request('upload-key-statistics-denied','GET','/api/assets/statistics',403,undefined,undefined,{'x-api-key':key.secret});
 const readKey=(await request('statistics-key','POST','/api/api-keys',201,{name:runID+' statistics',permissions:['asset.statistics']},owner.token)).body;await request('statistics-key-own','GET','/api/assets/statistics',200,undefined,undefined,{'x-api-key':readKey.secret});await request('statistics-key-locked-denied','GET','/api/assets/statistics?visibility=locked',401,undefined,undefined,{'x-api-key':readKey.secret});await request('statistics-key-bulk-denied','POST','/api/assets/bulk-upload-check',403,{assets:[]},undefined,{'x-api-key':readKey.secret});
 for(const [method,path,body]of [['GET','/api/assets/statistics',undefined],['POST','/api/assets/bulk-upload-check',{assets:[]}],['POST','/api/assets/jobs',{assetIds:[],name:'refresh-faces'}]])await request('anonymous-'+path,method,path,401,body);
 for(const query of ['visibility=bad','visibility=','isFavorite=TRUE','isTrashed=1','isFavorite=true&isFavorite=false','visibility=bad&isFavorite=x&isTrashed=x'])await request('statistics-invalid-'+query,'GET','/api/assets/statistics?'+query,400,undefined,owner.token);
 for(const body of [{},{assets:null},{assets:{}},{assets:[null]},{assets:[{}]},{assets:[{id:1,checksum:null}]},{assets:[{id:'valid'}]}])await request('bulk-invalid-'+JSON.stringify(body),'POST','/api/assets/bulk-upload-check',400,body,owner.token);
 for(const body of [{},{assetIds:null,name:'refresh-faces'},{assetIds:['bad',1],name:'unknown'},{assetIds:[],name:1}])await request('jobs-invalid-'+JSON.stringify(body),'POST','/api/assets/jobs',400,body,owner.token);
 await request('jobs-empty','POST','/api/assets/jobs',204,{assetIds:[],name:'refresh-faces'},owner.token);assert.deepEqual((await request('jobs-empty-metadata-original-sql-error','POST','/api/assets/jobs',500,{assetIds:[],name:'refresh-metadata'},owner.token)).body,{message:'Failed to run asset jobs'});
 const id=mediaInputs[1].id;
 // 只暂停本项目固定队列，等待已有作业自行完成，不清空任何队列或移除其他任务。
 for(const name of queueNames){await waitFor('Initial queue active jobs: '+name,()=>control('snapshot',name).active===0);const before=control('snapshot',name);pauses.push({name,paused:before.paused,initialIDs:before.jobs.map(x=>x.id)});control('pause',name);}
 const beforeInvalid=Object.fromEntries(queueNames.map(name=>[name,control('snapshot',name).jobs.map(x=>x.id)]));await request('jobs-foreign-denied','POST','/api/assets/jobs',400,{assetIds:[id],name:'regenerate-thumbnail'},other.token);await request('jobs-admin-not-owner','POST','/api/assets/jobs',400,{assetIds:[id],name:'regenerate-thumbnail'},adminToken);await request('jobs-mixed-missing-denied','POST','/api/assets/jobs',400,{assetIds:[id,randomUUID()],name:'regenerate-thumbnail'},owner.token);for(const name of queueNames)assert.deepEqual(control('snapshot',name).jobs.map(x=>x.id),beforeInvalid[name]);
 for(const [name,queue,task,jobName]of [['refresh-metadata','metadataExtraction','metadata-extraction','AssetExtractMetadata'],['regenerate-thumbnail','thumbnailGeneration','thumbnail-generation','AssetGenerateThumbnails'],['refresh-faces','faceDetection','face-detection','AssetDetectFaces']]){const previous=ledger(id,task);const snapshot=control('snapshot',queue),oldIDs=new Set(snapshot.jobs.map(x=>x.id));await request('jobs-'+name,'POST','/api/assets/jobs',204,{assetIds:[id,id],name},owner.token);const current=ledger(id,task);assert.equal(current.status,'queued');assert.equal(current.generation,(previous?.generation||0)+1);assert.equal(current.attempts,name==='refresh-metadata'?0:(previous?.attempts||0));const added=control('snapshot',queue).jobs.filter(job=>!oldIDs.has(job.id));assert.equal(added.length,name==='refresh-metadata'?1:2);for(const job of added){assert.equal(job.name,jobName);assert.deepEqual(job.data,name==='refresh-metadata'?{id,assetType:'IMAGE',force:true}:{id});if(name==='refresh-faces'){assert.equal(job.opts.attempts,3);assert.deepEqual(job.opts.backoff,{type:'exponential',delay:5000});}if(name==='refresh-metadata')assert.equal(job.opts.priority,1);}jobReceipts.push({name,queue,task,ledgerBefore:previous,ledgerAfter:current,jobs:added});}
 const videoBefore=control('snapshot','videoConversion');const taskBefore=ledger(id,'video-encoding');await request('jobs-disabled-transcode','POST','/api/assets/jobs',204,{assetIds:[id],name:'transcode-video'},owner.token);assert.deepEqual(control('snapshot','videoConversion'),videoBefore);assert.deepEqual(ledger(id,'video-encoding'),taskBefore);
 for(const pause of pauses)control('restore',pause.name,{paused:pause.paused});await waitFor('Original worker did not finish requested thumbnail',()=>['completed','skipped'].includes(ledger(id,'thumbnail-generation')?.status));await waitFor('Original worker did not finish forced metadata',()=>ledger(id,'metadata-extraction')?.status==='completed');await waitFor('Original worker did not finish requested face task',()=>['completed','skipped'].includes(ledger(id,'face-detection')?.status));
 const originalPath=sql(`SELECT "originalPath" FROM asset WHERE id=${uuid(known.id)};`);const actual=execFileSync('docker',['exec',identity.project+'-worker-1','cat',originalPath]);assert.deepEqual(actual,known.bytes);
 writeFileSync(resolve(output,'jobs.json'),JSON.stringify(jobReceipts,null,2));protocolEvidence.push({realHTTPMedia:4,ownerStatisticsComparedWithReadOnlySQL:true,hexBase64AndNodePrefixChecksum:true,trashedDuplicatesPreserved:true,preciseQueuePayloadsAndRetries:true,metadataGenerationIncrementAndAttemptReset:true,nonMetadataDuplicateJobsPreserved:true,disabledTranscodeNoOp:true,actualOriginalWorkerCompletion:true,originalBytesUnchanged:true});
}catch(error){failure={message:error.message};}
finally{
 try{for(const pause of pauses)control('restore',pause.name,{paused:pause.paused});for(const name of queueNames)await waitFor('Worker quiescence before cleanup: '+name,()=>control('snapshot',name).active===0,30000);for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor('User cleanup did not finish',()=>sql(`BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id=${uuid(user.id)}; COMMIT;`)==='0',30000);}if(users.length){const ids=users.map(x=>uuid(x.id)).join(',');assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM api_key WHERE "userId" IN (${ids});`),'0');}for(const user of users){uuid(user.id);for(const type of ['upload','thumbs','encoded-video','profile','library']){const path='/data/'+type+'/'+user.id;const files=execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -d "$1" || find "$1" -type f','fixture-files',path],{encoding:'utf8'}).trim();assert.equal(files,'');}}cleanup={remainingUsers:0,remainingAssets:0,remainingKeys:0,remainingCapturedFiles:0,queuesRestored:pauses.every(pause=>control('snapshot',pause.name).paused===pause.paused)};
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'asset_statistics_bulk_check_jobs_http_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(row=>row.result==='passed').length,failed:records.filter(row=>row.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Own statistics, permissive bulk checksum precheck, exact native queue/ledger and original worker completion; configured backup library, failed-job recovery and full concurrency/fault/client corpus need dedicated verification',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
