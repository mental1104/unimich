/** 通过独立 HTTP 客户端验证独立 JSON 元数据的持久化、权限和批量边界；只接受归属明确的隔离栈。 */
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
const runID=`kv1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 * 此入口只读核验本轮持久化及清理终态，不作为业务写 API 的替代。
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


try{
 const adminCredentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body.accessToken;
 const actors=[];for(const suffix of ['a','b']){const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});actors.push({...((await request('login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id});}const [a,b]=actors;
 const media=[];for(const [name,actor,visibility]of [['first',a,'timeline'],['second',a,'timeline'],['locked',a,'locked'],['other',b,'timeline']]){const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="#2171b5"/><desc>${runID}-${name}</desc></svg>`);const created=await upload('kv-upload-'+name,actor.accessToken,bytes,name+'.svg',201,{visibility});assets.push(created.id);await metadata(created.id,actor.id);media.push({id:created.id,bytes,name});}const [first,second,locked,other]=media;
 assert.equal(sql(`SELECT count(*) FROM asset WHERE id IN (${media.map(x=>uuid(x.id)).join(',')}) AND "fileCreatedAt">='1970-01-01T00:00:00Z' AND "fileCreatedAt"<'1971-01-01T00:00:00Z';`),'4');
 const path='/api/assets/'+first.id+'/metadata';const key='测试 空格 % / ? #';const keyPath=path+'/'+encodeURIComponent(key);const value={text:'中文 <b>data</b>',nested:{number:1,zero:0,bool:false,missing:null,arr:['x',{},[true,1.25]]},'__safe__':'value'};
 assert.deepEqual((await request('kv-initial-list','GET',path,200,undefined,a.accessToken)).body,[]);
 const written=(await request('kv-single-upsert','PUT',path,200,{items:[{key,value},{key:'',value:{}}]},a.accessToken)).body;assert.equal(written.length,2);assert.deepEqual(written[0].value,value);assert.deepEqual(Object.keys(written[0]).sort(),['key','updatedAt','value']);assert.match(written[0].updatedAt,/^\d{4}-.*\.\d{3}Z$/);assert.equal(written[1].key,'');
 const persisted=JSON.parse(sql(`SELECT json_agg(json_build_object('key',key,'value',value,'updatedAt',"updatedAt")) FROM asset_metadata WHERE "assetId"=${uuid(first.id)};`));assert.deepEqual(persisted.find(x=>x.key===key).value,value);
 assert.deepEqual((await request('kv-encoded-key-read','GET',keyPath,200,undefined,a.accessToken)).body,written[0]);
 const listed=(await request('kv-list-readback','GET',path,200,undefined,a.accessToken)).body;assert.equal(listed.length,2);assert.deepEqual(listed.find(x=>x.key===key),written[0]);
 const replacement={replace:true};await new Promise(resolve=>setTimeout(resolve,10));const rewritten=(await request('kv-replace-not-merge','PUT',path,200,{items:[{key,value:replacement}]},a.accessToken)).body;assert.deepEqual(rewritten[0].value,replacement);assert(new Date(rewritten[0].updatedAt)>new Date(written[0].updatedAt));
 const duplicate=(await request('kv-duplicate-single','PUT',path,400,{items:[{key,value:{}},{key,value:{changed:true}}]},a.accessToken)).body;assert.equal(duplicate.message,`Duplicate items are not allowed: "${key}"`);assert.deepEqual((await request('kv-duplicate-no-partial-write','GET',keyPath,200,undefined,a.accessToken)).body.value,replacement);
 assert.deepEqual((await request('kv-single-empty','PUT',path,200,{items:[]},a.accessToken)).body,[]);
 for(const body of [{},{items:null},{Items:[]},{items:{}},{items:[null]},{items:[{}]},{items:[{key:null,value:{}}]},{items:[{key:'bad'}]},{items:[{key:'bad',value:null}]},{items:[{key:'bad',value:[]}]},{items:[{key:'bad',value:1}]},{items:[{key:'bad',value:'text'}]}])await request('kv-invalid-body-'+records.length,'PUT',path,400,body,a.accessToken);
 /** item 为本轮 assetId 构造指定键 k 和 JSON 对象 v 的批量项，不修改输入对象。 */
 const item=(assetId,k,v)=>({assetId,key:k,value:v});
 const bulk=(await request('kv-bulk-upsert','PUT','/api/assets/metadata',200,{items:[item(first.id,'bulk',{n:1}),item(second.id,'bulk',{n:2})]},a.accessToken)).body;assert.equal(bulk.length,2);assert.deepEqual(bulk.map(x=>[x.assetId,x.key,x.value]),[[first.id,'bulk',{n:1}],[second.id,'bulk',{n:2}]]);assert(bulk.every(x=>Object.keys(x).sort().join(',')==='assetId,key,updatedAt,value'));
 const collision=(await request('kv-duplicate-bulk','PUT','/api/assets/metadata',400,{items:[item(first.id,'bulk',{}),item(first.id,'bulk',{})]},a.accessToken)).body;assert.equal(collision.message,`Duplicate items are not allowed: "(${first.id}, bulk)"`);
 await request('kv-bulk-empty-source-error','PUT','/api/assets/metadata',500,{items:[]},a.accessToken);await request('kv-bulk-invalid-id','PUT','/api/assets/metadata',400,{items:[item('bad','x',{})]},a.accessToken);
 await request('kv-mixed-upsert-denied','PUT','/api/assets/metadata',400,{items:[item(first.id,'bulk',{bad:true}),item(other.id,'bulk',{bad:true})]},a.accessToken);assert.deepEqual((await request('kv-mixed-upsert-atomic','GET',path+'/bulk',200,undefined,a.accessToken)).body.value,{n:1});
 await request('kv-mixed-delete-denied','DELETE','/api/assets/metadata',400,{items:[{assetId:first.id,key:'bulk'},{assetId:other.id,key:'bulk'}]},a.accessToken);assert.deepEqual((await request('kv-mixed-delete-atomic','GET',path+'/bulk',200,undefined,a.accessToken)).body.value,{n:1});
 await request('kv-other-read-denied','GET',path,400,undefined,b.accessToken);await request('kv-admin-no-bypass','PUT',path,400,{items:[]},adminToken);await request('kv-invalid-route-id','GET','/api/assets/bad/metadata',400,undefined,a.accessToken);await request('kv-missing-asset','GET','/api/assets/00000000-0000-4000-8000-000000000001/metadata',400,undefined,a.accessToken);
 await request('kv-shared-album','POST','/api/albums',201,{albumName:runID,assetIds:[first.id],albumUsers:[{userId:b.id,role:'editor'}]},a.accessToken);assert.deepEqual((await request('kv-editor-read','GET',keyPath,200,undefined,b.accessToken)).body.value,replacement);await request('kv-editor-write-denied','PUT',path,400,{items:[{key:'forbidden',value:{}}]},b.accessToken);await request('kv-editor-delete-denied','DELETE',keyPath,400,undefined,b.accessToken);
 const readKey=(await request('kv-read-key-create','POST','/api/api-keys',201,{name:runID+'-read',permissions:['asset.read']},a.accessToken)).body;assert.deepEqual((await request('kv-read-key-read','GET',keyPath,200,undefined,undefined,{'x-api-key':readKey.secret})).body.value,replacement);await request('kv-read-key-write-denied','PUT',path,403,{items:[]},undefined,{'x-api-key':readKey.secret});
 const writeKey=(await request('kv-write-key-create','POST','/api/api-keys',201,{name:runID+'-write',permissions:['asset.update']},a.accessToken)).body;await request('kv-write-key-write','PUT',path,200,{items:[{key:'key-only',value:{scope:true}}]},undefined,{'x-api-key':writeKey.secret});await request('kv-write-key-read-denied','GET',path,403,undefined,undefined,{'x-api-key':writeKey.secret});
 await request('kv-locked-read-denied','GET','/api/assets/'+locked.id+'/metadata',400,undefined,a.accessToken);await request('kv-locked-write-denied','PUT','/api/assets/'+locked.id+'/metadata',400,{items:[]},a.accessToken);await request('kv-pin-set','POST','/api/auth/pin-code',204,{pinCode:'246810'},a.accessToken);await request('kv-pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'246810'},a.accessToken);await request('kv-locked-write-unlocked','PUT','/api/assets/'+locked.id+'/metadata',200,{items:[{key:'lock',value:{pin:true}}]},a.accessToken);assert.deepEqual((await request('kv-locked-read-unlocked','GET','/api/assets/'+locked.id+'/metadata/lock',200,undefined,a.accessToken)).body.value,{pin:true});
 await request('kv-bulk-delete-repeat','DELETE','/api/assets/metadata',204,{items:[{assetId:first.id,key:'bulk'},{assetId:first.id,key:'bulk'},{assetId:second.id,key:'bulk'}]},a.accessToken);await request('kv-bulk-delete-empty','DELETE','/api/assets/metadata',204,{items:[]},a.accessToken);await request('kv-delete-encoded','DELETE',keyPath,204,undefined,a.accessToken);await request('kv-delete-missing-idempotent','DELETE',keyPath,204,undefined,a.accessToken);const absent=(await request('kv-missing-key-read','GET',keyPath,400,undefined,a.accessToken)).body;assert.equal(absent.message,`Metadata with key "${key}" not found for asset with id "${first.id}"`);
 assert.equal(sql(`SELECT count(*) FROM asset_metadata WHERE "assetId" IN (${[first.id,second.id].map(uuid).join(',')}) AND key='bulk';`),'0');
 for(const image of media){const uri='/api/assets/'+image.id+'/original';const response=await fetch(base+uri,{headers:{Authorization:'Bearer '+(image.id===other.id?b:a).accessToken},signal:AbortSignal.timeout(10000)});const bytes=Buffer.from(await response.arrayBuffer());records.push({label:'kv-original-unchanged-'+image.name,method:'GET',path:uri,status:response.status,expectedStatus:200,result:response.status===200&&bytes.equals(image.bytes)?'passed':'failed',sha1:createHash('sha1').update(bytes).digest('hex')});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,200);assert(bytes.equals(image.bytes));}
 protocolEvidence.push({kind:'HTTP asset metadata upsert/read/delete with independent read-only PostgreSQL checks',realHTTPMedia:4,originalBytesPreserved:true,fixtures:'All users, assets, albums and keys are HTTP-created; SQL is read-only',pending:'Shared-link identity, metadata sync entities, concurrent writers and storage faults remain unverified'});

}catch(error){failure={message:error.message};}
finally{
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
 const summary={kind:'partial_asset_metadata_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Asset metadata subset; shared links, sync metadata entities, concurrency and storage failures remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
