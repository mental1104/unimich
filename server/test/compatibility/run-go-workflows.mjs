/** 通过独立 HTTP 客户端验证工作流 CRUD、原核心插件执行、真实日志和资产事件；只接受归属明确的隔离栈。 */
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
const runID=`workflow1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

const keys=[],workflows=[],originalFiles=[],actorTokens=new Map();
/** waitFor 等待 predicate 的真实数据库终态，timeout 到期保留 label 说明未完成阶段。 */
async function waitFor(label,predicate,timeout=60000){const deadline=Date.now()+timeout;while(!predicate()){assert(Date.now()<deadline,label);await new Promise(resolve=>setTimeout(resolve,150));}}
/** createWorkflow 用 actor 的公开 HTTP 创建 label/input，记录真实 ID 供精确回收。 */
async function createWorkflow(label,actor,input){const row=(await request(label,'POST','/api/workflows',201,input,actor.accessToken)).body;workflows.push(row.id);return row;}
/** logCount 仅查询本轮 workflow 的持久化日志数，不向执行器或日志表写入夹具。 */
function logCount(workflow){return Number(sql(`SELECT count(*) FROM workflow_log WHERE "workflowId"=${uuid(workflow.id)};`));}

try{
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('user-create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actors.push({...((await request('user-login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id});}const[a,b]=actors;for(const actor of actors)actorTokens.set(actor.id,actor.accessToken);
 const corePluginID=sql("SELECT id FROM plugin WHERE name='immich-plugin-core';");uuid(corePluginID);writeFileSync(resolve(output,'plugin-identity.json'),JSON.stringify({name:'immich-plugin-core',id:corePluginID}));
 const triggers=(await request('triggers','GET','/api/workflows/triggers',200,undefined,a.accessToken)).body;assert.deepEqual(triggers.map(x=>x.trigger),['AssetCreate','AssetMetadataExtraction','AssetOcrExtraction','AssetTagged']);assert(triggers.every(x=>JSON.stringify(x.types)==='["AssetV1"]'));
 assert.deepEqual((await request('initial-empty','GET','/api/workflows',200,undefined,a.accessToken)).body,[]);
 const empty=await createWorkflow('create-empty',a,{trigger:'AssetOcrExtraction'});assert.equal(empty.name,null);assert.equal(empty.description,null);assert.equal(empty.enabled,true);assert.equal(empty.logging,false);assert.deepEqual(empty.steps,[]);
 assert.deepEqual((await request('get-empty','GET','/api/workflows/'+empty.id,200,undefined,a.accessToken)).body,empty);
 await request('uppercase-denied','GET','/api/workflows/'+empty.id.toUpperCase(),400,undefined,a.accessToken);
 const filter={method:'immich-plugin-core#assetTypeFilter',config:{allowedTypes:['IMAGE']}};
 const create=await createWorkflow('create-execution',a,{trigger:'AssetCreate',name:'1970-create',logging:true,steps:[filter,{method:'immich-plugin-core@ignored-version#assetFavorite',config:{}}]});assert.deepEqual(create.steps,[]);
 const persisted=(await request('get-persisted-steps','GET','/api/workflows/'+create.id,200,undefined,a.accessToken)).body;assert.equal(persisted.steps.length,2);assert.equal(persisted.steps[0].enabled,true);assert.equal(persisted.steps[1].method,'immich-plugin-core#assetFavorite');
 const disabled=await createWorkflow('create-disabled',a,{trigger:'AssetCreate',enabled:false,logging:true,name:'1970-disabled',steps:[filter]});
 const meta=await createWorkflow('create-metadata',a,{trigger:'AssetMetadataExtraction',logging:true,steps:[filter]});
 const halt=await createWorkflow('create-halt',a,{trigger:'AssetMetadataExtraction',logging:true,steps:[{...filter,config:{allowedTypes:['VIDEO']}},{method:'immich-plugin-core#assetFavorite',config:{inverse:true},enabled:false}]});
 const error=await createWorkflow('create-runtime-error',a,{trigger:'AssetMetadataExtraction',logging:true,steps:[{...filter,config:{}}]});
 const tag=await createWorkflow('create-tag',a,{trigger:'AssetTagged',logging:true,steps:[{method:'immich-plugin-core#assetFavorite',config:{inverse:true}}]});
 const other=await createWorkflow('create-foreign',b,{trigger:'AssetCreate',logging:true,steps:[filter]});
 assert.deepEqual((await request('share-steps','GET','/api/workflows/'+halt.id+'/share',200,undefined,a.accessToken)).body,{trigger:'AssetMetadataExtraction',name:null,description:null,steps:[{method:filter.method,config:{allowedTypes:['VIDEO']}},{method:'immich-plugin-core#assetFavorite',config:{inverse:true},enabled:false}]});
 const list=(await request('list-owned','GET','/api/workflows',200,undefined,a.accessToken)).body;assert.equal(list.length,7);assert(!list.some(x=>x.id===other.id));assert.deepEqual(list.map(x=>x.id),[...list].sort((a,b)=>Date.parse(b.createdAt)-Date.parse(a.createdAt)).map(x=>x.id));
 assert.equal((await request('search-ignored-text','GET','/api/workflows?name=absent&description=absent',200,undefined,a.accessToken)).body.length,7);
 assert.deepEqual((await request('search-id','GET','/api/workflows?id='+create.id,200,undefined,a.accessToken)).body,[persisted]);
 assert.equal((await request('search-trigger','GET','/api/workflows?trigger=AssetCreate',200,undefined,a.accessToken)).body.length,2);
 assert.deepEqual((await request('search-foreign-id','GET','/api/workflows?id='+other.id,200,undefined,a.accessToken)).body,[]);
 for(const token of [b.accessToken,adminToken]){for(const [method,path,body]of [['GET','',undefined],['GET','/share',undefined],['GET','/logs',undefined],['PUT','',{}],['PATCH','',{enabled:false}],['DELETE','',undefined]])await request('foreign-'+records.length,method,'/api/workflows/'+create.id+path,400,body,token);}
 for(const body of [null,{}, {trigger:'bad'},{trigger:null},{trigger:'AssetCreate',enabled:null},{trigger:'AssetCreate',steps:null},{trigger:'AssetCreate',steps:[{method:filter.method}]},{trigger:'AssetCreate',steps:[{method:filter.method,config:[]}]},{trigger:'AssetCreate',steps:[{method:filter.method,config:{},enabled:null}]}])await request('invalid-create-'+records.length,'POST','/api/workflows',400,body,a.accessToken);
 for(const method of ['bad','unknown#missing','immich-plugin-core#missing'])await request('unknown-method-'+method,'POST','/api/workflows',400,{trigger:'AssetCreate',steps:[{method,config:null}]},a.accessToken);
 for(const query of ['?enabled=true','?enabled=false','?logging=true','?id=bad','?trigger=bad','?name=a&name=b'])await request('invalid-query-'+records.length,'GET','/api/workflows'+query,400,undefined,a.accessToken);
 const before=(await request('before-noop','GET','/api/workflows/'+empty.id,200,undefined,a.accessToken)).body;
 assert.deepEqual((await request('noop-update','PUT','/api/workflows/'+empty.id,200,{},a.accessToken)).body,before);
 const patched=(await request('patch-null-and-empty','PATCH','/api/workflows/'+empty.id,200,{name:'',description:'1970',enabled:false,logging:true,steps:[]},a.accessToken)).body;assert.equal(patched.name,'');assert.equal(patched.enabled,false);
 const cleared=(await request('clear-null','PUT','/api/workflows/'+empty.id,200,{name:null,description:null},a.accessToken)).body;assert.equal(cleared.name,null);assert.equal(cleared.description,null);
 const nullStep=(await request('null-config-step','PUT','/api/workflows/'+empty.id,200,{steps:[{method:filter.method,config:null,enabled:false}]},a.accessToken)).body;assert.equal(nullStep.steps[0].config,null);assert.equal(sql(`SELECT count(*) FROM workflow_step WHERE "workflowId"=${uuid(empty.id)} AND config IS NULL;`),'1');
 await request('null-config-clear','PUT','/api/workflows/'+empty.id,200,{steps:[]},a.accessToken);
 assert.deepEqual((await request('logs-initial','GET','/api/workflows/'+create.id+'/logs',200,undefined,a.accessToken)).body,[]);
 const media=[];for(const suffix of ['first','second']){
 const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="80"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="120" height="80" fill="#2474c4"/><desc>${runID}-${suffix}</desc></svg>`);const asset=await upload('upload-'+suffix,a.accessToken,bytes,'1970-'+suffix+'.svg',201);assets.push(asset.id);await metadata(asset.id,a.id);const path=sql(`SELECT "originalPath" FROM asset WHERE id=${uuid(asset.id)};`);originalFiles.push(path);media.push({...asset,bytes,path});}
 for(const workflow of [create,meta,halt,error])await waitFor('Real workflow log missing',()=>logCount(workflow)===2);
 assert.equal(logCount(disabled),0);assert.equal(logCount(other),0);
 const completed=(await request('logs-completed','GET','/api/workflows/'+create.id+'/logs?result=completed',200,undefined,a.accessToken)).body;assert.equal(completed.length,2);assert(completed.every(x=>x.result==='completed'&&!('lastStep'in x)));assert.deepEqual(completed.map(x=>x.triggerDataId).sort(),media.map(x=>x.id).sort());
 const halted=(await request('logs-halted','GET','/api/workflows/'+halt.id+'/logs?result=halted',200,undefined,a.accessToken)).body;assert.equal(halted.length,2);assert(halted.every(x=>x.lastStep.index===0&&x.lastStep.method===corePluginID+'#assetTypeFilter'));
 const errors=(await request('logs-runtime-error','GET','/api/workflows/'+error.id+'/logs?result=error',200,undefined,a.accessToken)).body;assert.equal(errors.length,2);assert(errors.every(x=>x.lastStep.index===0&&x.lastStep.method===corePluginID+'#assetTypeFilter'));
 assert.deepEqual((await request('logs-limit','GET','/api/workflows/'+create.id+'/logs?limit=1',200,undefined,a.accessToken)).body,[completed[0]]);
 assert.deepEqual((await request('logs-before','GET','/api/workflows/'+create.id+'/logs?before='+encodeURIComponent(completed[0].at),200,undefined,a.accessToken)).body,[completed[1]]);
 assert.deepEqual((await request('logs-wrong-result','GET','/api/workflows/'+create.id+'/logs?result=halted',200,undefined,a.accessToken)).body,[]);
 for(const query of ['?limit=0','?limit=1.2','?result=bad','?before=1970','?before=bad'])await request('invalid-logs-'+records.length,'GET','/api/workflows/'+create.id+'/logs'+query,400,undefined,a.accessToken);
 for(const asset of media){assert.equal(sql(`SELECT "isFavorite"::text FROM asset WHERE id=${uuid(asset.id)};`),'true');assert.equal(sql(`SELECT count(*) FROM asset WHERE id=${uuid(asset.id)} AND "fileCreatedAt">='1970-01-01T00:00:00Z' AND "fileCreatedAt"<'1971-01-01T00:00:00Z';`),'1');}
 // 重复上传沿用原判重收据，不得再次生产 AssetCreate 工作流。
 assert.equal((await upload('duplicate-upload',a.accessToken,media[0].bytes,'same.svg',200)).id,media[0].id);assert.equal(logCount(create),2);
 const ownedTag=(await request('tag-create','POST','/api/tags',201,{name:'1970-workflow'},a.accessToken)).body;
 await request('tag-assets','PUT','/api/tags/'+ownedTag.id+'/assets',200,{ids:[media[0].id]},a.accessToken);await waitFor('AssetTagged workflow not run',()=>logCount(tag)===1);assert.equal(sql(`SELECT "isFavorite"::text FROM asset WHERE id=${uuid(media[0].id)};`),'false');
 await request('bulk-tag-assets','PUT','/api/tags/assets',200,{tagIds:[ownedTag.id],assetIds:[media[1].id]},a.accessToken);await waitFor('Bulk AssetTagged workflow not run',()=>logCount(tag)===2);assert.equal(sql(`SELECT "isFavorite"::text FROM asset WHERE id=${uuid(media[1].id)};`),'false');
 // 替换步骤使旧日志 lastStep FK 置空，而关闭 logging 在同一事务清掉整组日志。
 const haltBefore=(await request('halt-before-replace','GET','/api/workflows/'+halt.id,200,undefined,a.accessToken)).body;
 const haltAfter=(await request('replace-only-steps','PUT','/api/workflows/'+halt.id,200,{steps:[filter]},a.accessToken)).body;assert.equal(haltAfter.updatedAt,haltBefore.updatedAt);
 const oldLogs=(await request('logs-replaced-step-null','GET','/api/workflows/'+halt.id+'/logs',200,undefined,a.accessToken)).body;assert.equal(oldLogs.length,2);assert(oldLogs.every(x=>!('lastStep'in x)));
 await request('disable-logging-clears','PATCH','/api/workflows/'+error.id,200,{logging:false},a.accessToken);assert.equal(logCount(error),0);
 await request('bad-update-does-not-write','PUT','/api/workflows/'+create.id,400,{name:'must-not-save',steps:[{method:'bad',config:{}}]},a.accessToken);assert.equal((await request('bad-update-name-kept','GET','/api/workflows/'+create.id,200,undefined,a.accessToken)).body.name,'1970-create');
 for(const permission of ['workflow.read','workflow.logs','workflow.create','workflow.update','workflow.delete','person.read']){const key=(await request('key-create-'+permission,'POST','/api/api-keys',201,{name:runID,permissions:[permission]},a.accessToken)).body;keys.push({id:key.id,token:a.accessToken});const headers={'x-api-key':key.secret};await request('key-triggers-'+permission,'GET','/api/workflows/triggers',200,undefined,undefined,headers);await request('key-read-'+permission,'GET','/api/workflows/'+create.id,permission==='workflow.read'?200:403,undefined,undefined,headers);await request('key-logs-'+permission,'GET','/api/workflows/'+create.id+'/logs',permission==='workflow.logs'?200:403,undefined,undefined,headers);if(permission==='workflow.create'){const row=(await request('key-workflow-create','POST','/api/workflows',201,{trigger:'AssetOcrExtraction'},undefined,headers)).body;workflows.push(row.id);}if(permission==='workflow.update')await request('key-workflow-update','PUT','/api/workflows/'+empty.id,200,{name:'1970-key'},undefined,headers);if(permission==='workflow.delete')await request('key-workflow-delete','DELETE','/api/workflows/'+empty.id,204,undefined,undefined,headers);}
 await request('deleted-read-denied','GET','/api/workflows/'+empty.id,400,undefined,a.accessToken);
 await request('delete-with-steps-logs','DELETE','/api/workflows/'+halt.id,204,undefined,a.accessToken);assert.equal(logCount(halt),0);assert.equal(sql(`SELECT count(*) FROM workflow_step WHERE "workflowId"=${uuid(halt.id)};`),'0');
 for(const asset of media)assert.equal(execFileSync('docker',['exec',identity.project+'-worker-1','sha1sum',asset.path],{encoding:'utf8'}).split(' ')[0],createHash('sha1').update(asset.bytes).digest('hex'));
 await request('anonymous-list','GET','/api/workflows',401);await request('anonymous-triggers','GET','/api/workflows/triggers',401);
 protocolEvidence.push({routes:9,persistedNonemptySteps:true,createResponseEmptyStepsPreserved:true,ignoredMethodVersion:true,sourceSearchBooleanRejected:true,sourceIgnoredNameFilter:true,shareDisabledStepPreserved:true,createAndMetadataAndTagEvents:true,workerCompletedHaltedErrorLogs:true,firstStepIndexZero:true,stepReplacementNullsHistoricalStep:true,loggingFalseClearsLogs:true,createDuplicateNoEvent:true,disabledAndOtherOwnerDoNotExecute:true,scopedKeys:true,realHTTPMedia:2,originalSHA1Unchanged:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{
 for(const key of keys)await request('cleanup-key','DELETE','/api/api-keys/'+key.id,204,undefined,key.token);
 // 先停用本轮工作流，防止清理过程中尚未结束的元数据/旁车再生成业务运行。
 for(const id of workflows){if(sql(`SELECT count(*) FROM workflow WHERE id=${uuid(id)};`)==='0')continue;const owner=sql(`SELECT "ownerId" FROM workflow WHERE id=${uuid(id)};`);const token=actorTokens.get(owner);assert(token);await request('cleanup-disable-workflow','PATCH','/api/workflows/'+id,200,{enabled:false},token);}
 for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor('User cleanup timed out',()=>sql(`SELECT count(*) FROM "user" WHERE id=${uuid(user.id)};`)==='0');}
 if(users.length){const ids=users.map(u=>uuid(u.id)).join(',');assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM workflow WHERE "ownerId" IN (${ids});`),'0');}
 if(workflows.length){const ids=workflows.map(uuid).join(',');assert.equal(sql(`SELECT count(*) FROM workflow_step WHERE "workflowId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM workflow_log WHERE "workflowId" IN (${ids});`),'0');}
 if(keys.length)assert.equal(sql(`SELECT count(*) FROM api_key WHERE id IN (${keys.map(k=>uuid(k.id)).join(',')});`),'0');for(const path of originalFiles)execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -f "$1"','workflow-file-check',path]);
 cleanup={remainingUsers:0,remainingAssets:0,remainingWorkflows:0,remainingSteps:0,remainingLogs:0,remainingKeys:0,remainingCapturedOriginals:0};
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));const summary={kind:'workflows_http_original_worker_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Nine workflow management APIs, core plugin steps, native AssetCreate/AssetTagged and original metadata worker events with real completed/halted/error logs. OCR trigger execution, incompatible third-party plugin types, config mutation/webhooks, concurrency/fault/client acceptance remain open',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}

