/** 通过独立 HTTP 客户端验证原插件目录、Schema、模板与真实工作流执行；只接受归属明确的隔离栈。 */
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
const runID=`plugins1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let cleanup;let adminToken;

/** redact 递归隐藏 value 中的会话和密钥字符串，保留正文结构供独立评审；布尔密码状态保留。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)&&!(key==='key'&&item.startsWith('immich-plugin-core#'))?'<redacted>':redact(item)]));return value;}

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

const keys=[],workflowIDs=[],originalFiles=[];let catalogBefore;
/** waitFor 等待 predicate 的真实终态，timeout 到期记录 label，不伪造插件执行日志。 */
async function waitFor(label,predicate,timeout=60000){const deadline=Date.now()+timeout;while(!predicate()){assert(Date.now()<deadline,label);await new Promise(resolve=>setTimeout(resolve,150));}}
/** catalogDigest 用只读 SQL 对目录/方法/模板及 WASM 摘要计算指纹，不导出可执行字节或改写原插件。 */
function catalogDigest(){return sql(`SELECT md5(coalesce((SELECT jsonb_agg(to_jsonb(p)-'wasmBytes' ORDER BY id)::text FROM plugin p),''))||'/'||md5(coalesce((SELECT jsonb_agg(to_jsonb(m) ORDER BY id)::text FROM plugin_method m),''))||'/'||coalesce((SELECT string_agg(md5("wasmBytes"),',' ORDER BY id) FROM plugin),'');`);}

try{
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('user-create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actors.push({...((await request('user-login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id});}const[a,b]=actors;
 catalogBefore=catalogDigest();
 const plugins=(await request('plugins-list','GET','/api/plugins',200,undefined,a.accessToken)).body;assert(plugins.length>0);assert.deepEqual(plugins.map(p=>p.name),plugins.map(p=>p.name).sort());const core=plugins.find(p=>p.name==='immich-plugin-core');assert(core);assert.equal(core.author,'Immich Team');assert.equal(core.methods.length,15);
 assert.deepEqual(Object.keys(core).sort(),['id','name','title','description','author','version','createdAt','updatedAt','methods'].sort());for(const method of core.methods){assert.deepEqual(Object.keys(method).sort(),['key','name','title','description','types','uiHints','schema','hostFunctions'].sort());assert.equal(method.key,core.name+'#'+method.name);assert(Array.isArray(method.uiHints));assert(Array.isArray(method.types));assert.equal(typeof method.hostFunctions,'boolean');}
 assert.deepEqual((await request('plugins-global-other-user','GET','/api/plugins',200,undefined,b.accessToken)).body,plugins);
 assert.deepEqual((await request('plugins-global-admin','GET','/api/plugins',200,undefined,adminToken)).body,plugins);
 assert.deepEqual((await request('plugin-get','GET','/api/plugins/'+core.id,200,undefined,a.accessToken)).body,core);
 assert.deepEqual((await request('plugin-uppercase-get','GET','/api/plugins/'+core.id.toUpperCase(),200,undefined,a.accessToken)).body,core);
 for(const [field,value]of [['id',core.id],['id',core.id.toUpperCase()],['name',core.name],['version',core.version],['title',core.title],['description',core.description]])assert.deepEqual((await request('plugin-filter-'+field+'-'+records.length,'GET','/api/plugins?'+field+'='+encodeURIComponent(value),200,undefined,a.accessToken)).body,[core]);
 for(const field of ['name','version','title','description']){assert.deepEqual((await request('plugin-empty-'+field,'GET','/api/plugins?'+field+'=',200,undefined,a.accessToken)).body,plugins);assert.deepEqual((await request('plugin-missing-'+field,'GET','/api/plugins?'+field+'=missing-'+runID,200,undefined,a.accessToken)).body,[]);}
 const missing=randomUUID();await request('plugin-not-found','GET','/api/plugins/'+missing,400,undefined,a.accessToken);assert.deepEqual((await request('plugin-filter-not-found','GET','/api/plugins?id='+missing,200,undefined,a.accessToken)).body,[]);
 const methods=(await request('methods-list','GET','/api/plugins/methods',200,undefined,a.accessToken)).body;assert.equal(methods.length,15);assert.deepEqual(methods.map(m=>m.name),methods.map(m=>m.name).sort());for(const method of methods)assert.deepEqual(method,core.methods.find(x=>x.key===method.key));
 const methodIDs=JSON.parse(sql(`SELECT jsonb_agg(jsonb_build_object('id',m.id,'name',m.name,'pluginName',p.name) ORDER BY m.name) FROM plugin_method m JOIN plugin p ON p.id=m."pluginId";`));writeFileSync(resolve(output,'method-identities.json'),JSON.stringify(methodIDs,null,2));
 const favorite=methods.find(m=>m.name==='assetFavorite'),favoriteID=methodIDs.find(m=>m.name===favorite.name&&m.pluginName===core.name).id;assert(favorite.schema?.type==='object');assert('properties'in favorite.schema);
 for(const[field,value]of [['id',favoriteID],['id',favoriteID.toUpperCase()],['name',favorite.name],['title',favorite.title],['description',favorite.description]])assert.deepEqual((await request('method-filter-'+field+'-'+records.length,'GET','/api/plugins/methods?'+field+'='+encodeURIComponent(value),200,undefined,a.accessToken)).body,[favorite]);
 for(const[field,value]of [['pluginName',core.name],['pluginVersion',core.version],['trigger','AssetCreate'],['trigger','AssetMetadataExtraction'],['trigger','AssetOcrExtraction'],['trigger','AssetTagged'],['name',''],['pluginName','']])assert.deepEqual((await request('methods-filter-'+field+'-'+records.length,'GET','/api/plugins/methods?'+field+'='+encodeURIComponent(value),200,undefined,a.accessToken)).body,methods);
 await request('methods-type-source-error','GET','/api/plugins/methods?type=AssetV1',500,undefined,a.accessToken);
 for(const field of ['name','title','description','pluginName','pluginVersion'])assert.deepEqual((await request('methods-missing-'+field,'GET','/api/plugins/methods?'+field+'=missing-'+runID,200,undefined,a.accessToken)).body,[]);
 assert.deepEqual((await request('methods-missing-id','GET','/api/plugins/methods?id='+missing,200,undefined,a.accessToken)).body,[]);
 for(const [path,query]of [['/api/plugins','?enabled=true'],['/api/plugins','?enabled=false'],['/api/plugins','?id=bad'],['/api/plugins','?name=a&name=b'],['/api/plugins/methods','?enabled=true'],['/api/plugins/methods','?type=bad'],['/api/plugins/methods','?trigger=bad'],['/api/plugins/methods','?id=bad'],['/api/plugins/methods','?pluginName=a&pluginName=b']])await request('invalid-query-'+records.length,'GET',path+query,400,undefined,a.accessToken);
 const templates=(await request('templates-list','GET','/api/plugins/templates',200,undefined,a.accessToken)).body;assert(templates.length>0);for(const template of templates){assert.deepEqual(Object.keys(template).sort(),['key','title','description','trigger','steps','uiHints'].sort());assert(template.key.startsWith(core.name+'#'));assert(Array.isArray(template.steps));assert(Array.isArray(template.uiHints));for(const step of template.steps){assert(methods.some(m=>m.key===step.method));assert('config'in step);}}
 assert.deepEqual((await request('templates-ignore-query','GET','/api/plugins/templates?enabled=true&type=bad',200,undefined,a.accessToken)).body,templates);
 // 用原模板直接创建，不伪造 workflow_step；官方 WASM 经原 host functions 创建相簿并归档匹配文件。
 const template=templates.find(t=>t.key===core.name+'#screenshots-smart-album');assert(template);const workflow=(await request('template-workflow-create','POST','/api/workflows',201,{name:'1970-template',trigger:template.trigger,logging:true,steps:template.steps},a.accessToken)).body;workflowIDs.push(workflow.id);
 assert.equal(sql(`SELECT count(*) FROM workflow_step WHERE "workflowId"=${uuid(workflow.id)};`),String(template.steps.length));
 const media=[];for(const name of ['ScreenShot-1970','ordinary-1970']){const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="80"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="120" height="80" fill="#2474c4"/><desc>${name}</desc></svg>`);const asset=await upload('upload-'+name,a.accessToken,bytes,name+'.svg',201);assets.push(asset.id);await metadata(asset.id,a.id);const path=sql(`SELECT "originalPath" FROM asset WHERE id=${uuid(asset.id)};`);originalFiles.push(path);media.push({...asset,bytes,path});}
 await waitFor('Template workflow logs missing',()=>sql(`SELECT count(*) FROM workflow_log WHERE "workflowId"=${uuid(workflow.id)};`)==='2');const logs=(await request('template-workflow-logs','GET','/api/workflows/'+workflow.id+'/logs',200,undefined,a.accessToken)).body;assert.equal(logs.find(x=>x.triggerDataId===media[0].id).result,'completed');const halted=logs.find(x=>x.triggerDataId===media[1].id);assert.equal(halted.result,'halted');assert.equal(halted.lastStep.index,0);
 assert.equal(sql(`SELECT visibility FROM asset WHERE id=${uuid(media[0].id)};`),'archive');assert.equal(sql(`SELECT visibility FROM asset WHERE id=${uuid(media[1].id)};`),'timeline');
 const albums=(await request('template-album-result','GET','/api/albums',200,undefined,a.accessToken)).body;const result=albums.find(x=>x.albumName==='Screenshots');assert(result);assert.equal(result.assetCount,1);assert.equal(sql(`SELECT count(*) FROM album_asset WHERE "albumId"=${uuid(result.id)} AND "assetId"=${uuid(media[0].id)};`),'1');
 assert.deepEqual((await request('template-album-other-owner','GET','/api/albums',200,undefined,b.accessToken)).body,[]);
 assert.deepEqual((await request('plugins-after-execution','GET','/api/plugins',200,undefined,a.accessToken)).body,plugins);assert.equal(catalogDigest(),catalogBefore);
 for(const permission of ['plugin.read','workflow.read']){const key=(await request('key-create-'+permission,'POST','/api/api-keys',201,{name:runID,permissions:[permission]},a.accessToken)).body;keys.push({id:key.id,token:a.accessToken});for(const path of ['/api/plugins','/api/plugins/methods','/api/plugins/templates','/api/plugins/'+core.id])await request('key-'+permission+'-'+records.length,'GET',path,permission==='plugin.read'?200:403,undefined,undefined,{'x-api-key':key.secret});}
 for(const path of ['/api/plugins','/api/plugins/methods','/api/plugins/templates','/api/plugins/'+core.id])await request('anonymous-'+records.length,'GET',path,401);
 for(const asset of media){assert.equal(execFileSync('docker',['exec',identity.project+'-worker-1','sha1sum',asset.path],{encoding:'utf8'}).split(' ')[0],createHash('sha1').update(asset.bytes).digest('hex'));assert.equal(sql(`SELECT count(*) FROM asset WHERE id=${uuid(asset.id)} AND "fileCreatedAt">='1970-01-01T00:00:00Z' AND "fileCreatedAt"<'1971-01-01T00:00:00Z';`),'1');}
 protocolEvidence.push({routes:4,globalReadForUsersAndAdmin:true,coreMethods:15,methodSchemaAndHostFlagsPreserved:true,queryExactAndEmptyStrings:true,booleanQueryRejected:true,pluginAndMethodUppercaseUUIDAccepted:true,templatesRoundTrip:true,actualCoreWASMAndHostFunctions:true,templateCreatedAlbumAndArchivedOnlyMatchingAsset:true,haltedNonmatch:true,otherOwnerIsolated:true,pluginCatalogAndWASMUnchanged:true,realHTTPMedia:2,originalSHA1Unchanged:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{
 for(const key of keys)await request('cleanup-key','DELETE','/api/api-keys/'+key.id,204,undefined,key.token);
 const ownedAlbums=users.length?JSON.parse(sql(`SELECT coalesce(jsonb_agg("albumId"),'[]'::jsonb) FROM album_user WHERE "userId" IN (${users.map(u=>uuid(u.id)).join(',')}) AND role='owner';`)):[];
 for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor('User cleanup timed out',()=>sql(`SELECT count(*) FROM "user" WHERE id=${uuid(user.id)};`)==='0');}
 if(users.length){const ids=users.map(u=>uuid(u.id)).join(',');for(const table of ['asset','workflow'])assert.equal(sql(`SELECT count(*) FROM ${table} WHERE "ownerId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM album_user WHERE "userId" IN (${ids});`),'0');if(ownedAlbums.length)assert.equal(sql(`SELECT count(*) FROM album WHERE id IN (${ownedAlbums.map(uuid).join(',')});`),'0');}
 if(workflowIDs.length){const ids=workflowIDs.map(uuid).join(',');assert.equal(sql(`SELECT count(*) FROM workflow_step WHERE "workflowId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM workflow_log WHERE "workflowId" IN (${ids});`),'0');}
 if(keys.length)assert.equal(sql(`SELECT count(*) FROM api_key WHERE id IN (${keys.map(k=>uuid(k.id)).join(',')});`),'0');for(const path of originalFiles)execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -f "$1"','plugin-file-check',path]);if(catalogBefore)assert.equal(catalogDigest(),catalogBefore);
 cleanup={remainingUsers:0,remainingAssets:0,remainingAlbums:0,remainingWorkflows:0,remainingSteps:0,remainingLogs:0,remainingKeys:0,remainingCapturedOriginals:0,pluginCatalogUnchanged:true};
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));const summary={kind:'plugins_http_original_wasm_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Four original plugin read APIs, installed core catalog/schema/templates and real template-derived workflow WASM/host album execution. Third-party disabled/incompatible plugins, nullable schemas/hints not represented in core, fault/concurrency/client acceptance remain open',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}

