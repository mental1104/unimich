/** 通过独立 HTTP 客户端验证已保存搜索原子条件、目录和事务排序；只接受归属明确的隔离栈。 */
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
const runID=`preset1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
async function metadata(id,ownerID){const deadline=Date.now()+60000;while(true){const rows=JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('id',a.id,'width',a.width,'height',a.height,'state',t.status,'attempts',t.attempts,'thumbnail',f.path,'size',e."fileSizeInByte")),'[]'::json) FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='thumbnail' AND NOT f."isEdited" WHERE a.id=${uuid(id)} AND a."ownerId"=${uuid(ownerID)}; COMMIT;`));const row=rows[0];assert(row?.state!=='failed',JSON.stringify(row));if(row?.state==='completed'){assert.equal(sql("SELECT count(*) FROM asset WHERE id="+uuid(id)+" AND \"fileCreatedAt\">='1970-01-01T00:00:00Z' AND \"fileCreatedAt\"<'1971-01-01T00:00:00Z';"),'1','Worker media timestamp must remain in 1970');return row};assert(Date.now()<deadline,'Original worker did not complete actual metadata');await new Promise(resolve=>setTimeout(resolve,300));}}


try{
 const creds=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,creds)).body.accessToken;const actors=[];for(const name of ['a','b']){const credentials={email:runID+'-'+name+'@example.invalid',password:randomBytes(20).toString('hex'),name,shouldChangePassword:false};const u=(await request('create-'+name,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:u.id});actors.push({...((await request('login-'+name,'POST','/api/auth/login',201,credentials)).body),id:u.id});}const [a,b]=actors;const basePath='/api/fork/search-presets';
 assert.deepEqual((await request('initial-list','GET',basePath,200,undefined,a.accessToken)).body,[]);assert.deepEqual((await request('initial-catalog','GET',basePath+'/catalog',200,undefined,a.accessToken)).body,{presets:[],folders:[]});
 const f1=(await request('folder-create-1','POST',basePath+'/folders',201,{name:'  First  '},a.accessToken)).body;const f2=(await request('folder-create-2','POST',basePath+'/folders',201,{name:'Second'},a.accessToken)).body;const foreign=(await request('folder-other-owner','POST',basePath+'/folders',201,{name:'Private'},b.accessToken)).body;assert.equal(f1.name,'First');await request('folder-duplicate','POST',basePath+'/folders',409,{name:'First'},a.accessToken);await request('folder-strict','POST',basePath+'/folders',400,{name:'X',parentId:f1.id},a.accessToken);
 const conditions={query:{value:'test',type:'metadata',ignored:'strip'},queryAssetId:'00000000-0000-7000-8000-000000000001',personIds:[randomUUID()],tagIds:null,country:'',state:'Synthetic',city:'City',make:'Camera',model:'Model',lensModel:'Lens',deviceModels:['One','Two'],takenAfter:'1970-01-01',takenBefore:'1970-12-31',isArchive:true,isFavorite:true,albumStatus:'notIn',mediaType:'image',isPanorama:true,mediaCategory:'3ds-screenshot',resolution:'4k',orientation:'landscape',rating:null,exifConditions:[{field:'iso',operator:'gte',value:400},{field:'iso',operator:'lte',value:1600},{field:'exposureTime',operator:'lte',value:0.008}]};
 const z=(await request('rule-create-rich','POST',basePath,201,{name:'  Zeta  ',conditions,folderId:f1.id,userId:b.id},a.accessToken)).body;const expected={...conditions,query:{value:'test',type:'metadata'}};assert.equal(z.name,'Zeta');assert.deepEqual(z.conditions,expected);assert.deepEqual(Object.keys(z).sort(),['id','name','conditions'].sort());
 const x=(await request('rule-create-favorite','POST',basePath,201,{name:'Alpha',conditions:{isFavorite:true},folderId:f1.id},a.accessToken)).body;const y=(await request('rule-create-null','POST',basePath,201,{name:'Beta',conditions:{rating:null,tagIds:null},folderId:f2.id},a.accessToken)).body;await request('rule-duplicate','POST',basePath,409,{name:'Alpha',conditions:{isFavorite:true}},a.accessToken);await request('foreign-folder-denied','POST',basePath,404,{name:'Foreign',conditions:{isFavorite:true},folderId:foreign.id},a.accessToken);
 assert.deepEqual((await request('legacy-name-order','GET',basePath,200,undefined,a.accessToken)).body.map(p=>p.name),['Alpha','Beta','Zeta']);assert.deepEqual((await request('other-cannot-list','GET',basePath,200,undefined,b.accessToken)).body,[]);
 await request('move-z-before-x','PATCH',basePath+'/'+z.id+'/position',204,{folderId:f1.id,beforeId:x.id},a.accessToken);let catalog=(await request('catalog-after-first-move','GET',basePath+'/catalog',200,undefined,a.accessToken)).body;assert.deepEqual(catalog.presets.filter(p=>p.folderId===f1.id).map(p=>p.id),[z.id,x.id]);
 await request('move-y-between','PATCH',basePath+'/'+y.id+'/position',204,{folderId:f1.id,beforeId:x.id},a.accessToken);catalog=(await request('catalog-after-second-move','GET',basePath+'/catalog',200,undefined,a.accessToken)).body;assert.deepEqual(catalog.presets.map(p=>p.id),[z.id,y.id,x.id]);
 await request('self-anchor-denied','PATCH',basePath+'/'+z.id+'/position',404,{folderId:f1.id,beforeId:z.id},a.accessToken);await request('foreign-target-denied','PATCH',basePath+'/'+z.id+'/position',404,{folderId:foreign.id,beforeId:null},a.accessToken);assert.deepEqual((await request('failed-move-atomic','GET',basePath+'/catalog',200,undefined,a.accessToken)).body,catalog);
 await Promise.all([request('concurrent-move-1','PATCH',basePath+'/'+z.id+'/position',204,{folderId:f1.id,beforeId:y.id},a.accessToken),request('concurrent-move-2','PATCH',basePath+'/'+y.id+'/position',204,{folderId:f1.id,beforeId:z.id},a.accessToken)]);const raced=(await request('after-concurrent-moves','GET',basePath+'/catalog',200,undefined,a.accessToken)).body;const racedIDs=raced.presets.filter(p=>p.folderId===f1.id).map(p=>p.id);assert([JSON.stringify([z.id,y.id,x.id]),JSON.stringify([y.id,z.id,x.id])].includes(JSON.stringify(racedIDs)));assert.equal(sql('SELECT count(DISTINCT "sortOrder") FROM fork_search_preset WHERE "userId"='+uuid(a.id)+' AND "folderId"='+uuid(f1.id)+';'),'3');assert.deepEqual(raced.presets.find(p=>p.id===z.id).conditions,expected);
 const updated=(await request('rule-update-retain-folder','PATCH',basePath+'/'+z.id,200,{name:'Zeta new',conditions:{rating:0,tagIds:[randomUUID()]}},a.accessToken)).body;assert.equal(updated.name,'Zeta new');assert.equal((await request('retained-folder','GET',basePath+'/catalog',200,undefined,a.accessToken)).body.presets.find(p=>p.id===z.id).folderId,f1.id);await request('rule-rename-conflict','PATCH',basePath+'/'+z.id,409,{name:'Alpha',conditions:{isFavorite:true}},a.accessToken);await request('rule-detach-explicit-null','PATCH',basePath+'/'+z.id,200,{name:'Zeta new',conditions:{rating:null},folderId:null},a.accessToken);
 await request('folder-rename','PATCH',basePath+'/folders/'+f1.id,200,{name:'Renamed'},a.accessToken);await request('folder-rename-conflict','PATCH',basePath+'/folders/'+f1.id,409,{name:'Second'},a.accessToken);await request('folder-delete-preserves-rules','DELETE',basePath+'/folders/'+f1.id,204,undefined,a.accessToken);const detached=(await request('rules-preserved-unfiled','GET',basePath+'/catalog',200,undefined,a.accessToken)).body;assert.equal(detached.presets.length,3);assert(detached.presets.every(p=>p.folderId===null));assert.equal(detached.folders.length,1);
 for(const [label,method,path,data]of [['update-rule','PATCH',basePath+'/'+x.id,{name:'Stolen',conditions:{isFavorite:true}}],['delete-rule','DELETE',basePath+'/'+x.id,undefined],['move-rule','PATCH',basePath+'/'+x.id+'/position',{folderId:null,beforeId:null}],['update-folder','PATCH',basePath+'/folders/'+f2.id,{name:'Stolen'}],['delete-folder','DELETE',basePath+'/folders/'+f2.id,undefined]])await request('cross-user-'+label,method,path,404,data,b.accessToken);
 const invalid=[{}, {userId:a.id}, {filter:{rating:1}}, {isFavorite:false}, {tagIds:[]}, {personIds:[]}, {takenAfter:'1970-02-30'}, {rating:1.5}, {query:{value:'',type:'metadata'}}, {deviceModels:['']}, {exifConditions:[{field:'iso',operator:'gte',value:1},{field:'iso',operator:'gte',value:2}]}, {exifConditions:[{field:'iso',operator:'eq',value:-1}]}, {exifConditions:[{field:'iso',operator:'eq',value:1,extra:true}]}];for(const [i,c]of invalid.entries())await request('invalid-condition-'+i,'POST',basePath,400,{name:'Invalid '+i,conditions:c},a.accessToken);await request('invalid-name-utf16','POST',basePath,400,{name:'😀'.repeat(51),conditions:{isFavorite:true}},a.accessToken);await request('invalid-partial-update','PATCH',basePath+'/'+x.id,400,{name:'Only name'},a.accessToken);await request('invalid-position-missing','PATCH',basePath+'/'+x.id+'/position',400,{folderId:null},a.accessToken);await request('invalid-position-extra','PATCH',basePath+'/'+x.id+'/position',400,{folderId:null,beforeId:null,name:'Injected'},a.accessToken);
 const media=[];for(const [name,favorite]of [['favorite',true],['ordinary',false]]){const bytes=Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="green"/><desc>preset-'+name+'</desc></svg>');const m=await upload('upload-'+name,a.accessToken,bytes,name+'.svg',201,{isFavorite:String(favorite)});assets.push(m.id);await metadata(m.id,a.id);media.push(m.id);}const saved=(await request('read-for-restoration','GET',basePath,200,undefined,a.accessToken)).body.find(p=>p.id===x.id);assert.deepEqual((await request('restored-favorite-search','POST','/api/search/metadata',200,{isFavorite:saved.conditions.isFavorite},a.accessToken)).body.assets.items.map(p=>p.id),[media[0]]);
 const key=(await request('key-create','POST','/api/api-keys',201,{name:runID,permissions:['userPreference.read']},a.accessToken)).body;await request('key-read','GET',basePath,200,undefined,undefined,{'x-api-key':key.secret});await request('key-create-denied','POST',basePath,403,{name:'Denied',conditions:{isFavorite:true}},undefined,{'x-api-key':key.secret});
 for(const [label,method,path,data]of [['list','GET',basePath,undefined],['catalog','GET',basePath+'/catalog',undefined],['create','POST',basePath,{name:'Anon',conditions:{isFavorite:true}}],['folder-create','POST',basePath+'/folders',{name:'Anon'}],['folder-update','PATCH',basePath+'/folders/'+f2.id,{name:'Anon'}],['folder-delete','DELETE',basePath+'/folders/'+f2.id,undefined],['move','PATCH',basePath+'/'+x.id+'/position',{folderId:null,beforeId:null}],['update','PATCH',basePath+'/'+x.id,{name:'Anon',conditions:{isFavorite:true}}],['delete','DELETE',basePath+'/'+x.id,undefined]])await request('anonymous-'+label,method,path,401,data);
 for(const p of [x,y,z])await request('delete-rule-'+p.name,'DELETE',basePath+'/'+p.id,204,undefined,a.accessToken);await request('repeat-delete','DELETE',basePath+'/'+x.id,404,undefined,a.accessToken);assert.deepEqual((await request('final-empty-list','GET',basePath,200,undefined,a.accessToken)).body,[]);
 protocolEvidence.push({kind:'HTTP saved search CRUD/strict atomic conditions, nullable fields, account isolation, folder deletion, transactional concurrent ordering and actual restored favorite search',realHTTPMedia:2,fixtures:'HTTP XMP 1970 media, post-worker year assertion and read-only SQL position checks',pending:'Full Zod issues, every Web restore combination, process/database faults and sustained concurrency remain unverified'});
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
 const summary={kind:'partial_search_preset_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Search preset subset; complete Zod issues, every UI restoration combination and process/database failure recovery remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
