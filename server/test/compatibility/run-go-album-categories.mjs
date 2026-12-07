/** 通过独立 HTTP 客户端验证个人相簿分类、可见组归属和目录搜索；只接受归属明确的隔离栈。 */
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
const runID=`category1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 const creds=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,creds)).body.accessToken;const actors=[];for(const name of ['a','b']){const credentials={email:runID+'-'+name+'@example.invalid',password:randomBytes(20).toString('hex'),name,shouldChangePassword:false};const u=(await request('create-'+name,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:u.id});actors.push({...((await request('login-'+name,'POST','/api/auth/login',201,credentials)).body),id:u.id});}const [a,b]=actors,p='/api/fork/album-categories';assert.deepEqual((await request('initial-state','GET',p,200,undefined,a.accessToken)).body,{categories:[],groups:[]});
 const media=[];for(const name of ['first','second']){const bytes=Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="purple"/><desc>category-'+name+'</desc></svg>');const v=await upload('upload-'+name,a.accessToken,bytes,name+'.svg',201);assets.push(v.id);await metadata(v.id,a.id);media.push({id:v.id,bytes,name});}
 const one=(await request('album-one','POST','/api/albums',201,{albumName:'One',assetIds:[media[0].id]},a.accessToken)).body;const two=(await request('album-shared-two','POST','/api/albums',201,{albumName:'Two',assetIds:[media[1].id],albumUsers:[{userId:b.id,role:'viewer'}]},a.accessToken)).body;const ungrouped=(await request('album-ungrouped','POST','/api/albums',201,{albumName:'Ungrouped'},a.accessToken)).body;await request('set-group-one','PATCH','/api/albums/'+one.id,200,{customGroupName:' GroupOne '},a.accessToken);await request('set-group-two','PATCH','/api/albums/'+two.id,200,{customGroupName:'GroupTwo'},a.accessToken);
 const c1=(await request('category-create-one','POST',p,201,{name:'  CategoryOne  ',userId:b.id},a.accessToken)).body;const c2=(await request('category-create-two','POST',p,201,{name:'CategoryTwo'},a.accessToken)).body;const cb=(await request('category-create-private','POST',p,201,{name:'Private'},b.accessToken)).body;assert.equal(c1.name,'CategoryOne');assert.deepEqual(Object.keys(c1).sort(),['id','name']);await request('duplicate-name','POST',p,409,{name:'CategoryOne'},a.accessToken);assert.equal((await request('virtual-default-create','POST',p,400,{name:' 默认 '},a.accessToken)).body.message,'Default album category is virtual');
 await request('assign-own-group','PUT',p+'/group',204,{groupName:'  GroupOne  ',categoryId:c1.id},a.accessToken);const initial=(await request('state-after-assignment','GET',p,200,undefined,a.accessToken)).body;assert.deepEqual(initial.categories,[c1,c2]);assert.deepEqual(initial.groups,[{groupName:'GroupOne',categoryId:c1.id}]);assert.equal(sql('SELECT count(*) FROM fork_album_group_category WHERE "userId"='+uuid(a.id)+' AND "groupName"=$$GroupOne$$;'),'1');
 assert.deepEqual((await request('search-category','POST','/api/search/metadata',200,{originalFileName:'CategoryOne'},a.accessToken)).body.assets.items.map(x=>x.id),[media[0].id]);assert.deepEqual((await request('search-virtual-default','POST','/api/search/metadata',200,{originalFileName:'默认'},a.accessToken)).body.assets.items.map(x=>x.id),[media[1].id]);
 await request('assign-foreign-category-denied','PUT',p+'/group',404,{groupName:'GroupOne',categoryId:cb.id},a.accessToken);await request('invisible-group-denied','PUT',p+'/group',404,{groupName:'GroupOne',categoryId:cb.id},b.accessToken);await request('missing-group-denied','PUT',p+'/group',404,{groupName:'Missing',categoryId:c1.id},a.accessToken);assert.deepEqual((await request('failed-assign-atomic','GET',p,200,undefined,a.accessToken)).body,initial);
 await request('viewer-personal-assignment','PUT',p+'/group',204,{groupName:'GroupTwo',categoryId:cb.id},b.accessToken);assert.deepEqual((await request('viewer-personal-state','GET',p,200,undefined,b.accessToken)).body.groups,[{groupName:'GroupTwo',categoryId:cb.id}]);assert.deepEqual((await request('owner-not-modified','GET',p,200,undefined,a.accessToken)).body,initial);
 await request('assign-ungrouped','PUT',p+'/group',204,{groupName:'   ',categoryId:c2.id},a.accessToken);assert((await request('ungrouped-state','GET',p,200,undefined,a.accessToken)).body.groups.some(g=>g.groupName===''&&g.categoryId===c2.id));await request('clear-ungrouped','PUT',p+'/group',204,{groupName:'',categoryId:null},a.accessToken);await request('clear-repeat','PUT',p+'/group',204,{groupName:'',categoryId:null},a.accessToken);
 await Promise.all([request('concurrent-assign-one','PUT',p+'/group',204,{groupName:'GroupOne',categoryId:c1.id},a.accessToken),request('concurrent-assign-two','PUT',p+'/group',204,{groupName:'GroupOne',categoryId:c2.id},a.accessToken)]);const mapping=JSON.parse(sql('SELECT json_agg("categoryId") FROM fork_album_group_category WHERE "userId"='+uuid(a.id)+' AND "groupName"=$$GroupOne$$;'));assert.equal(mapping.length,1);assert([c1.id,c2.id].includes(mapping[0]));await request('restore-assignment','PUT',p+'/group',204,{groupName:'GroupOne',categoryId:c1.id},a.accessToken);
 const renamed=(await request('rename-category','PATCH',p+'/'+c1.id,200,{name:'Renamed'},a.accessToken)).body;assert.equal(renamed.name,'Renamed');await request('rename-conflict','PATCH',p+'/'+c1.id,409,{name:'CategoryTwo'},a.accessToken);await request('rename-default-denied','PATCH',p+'/'+c1.id,400,{name:'默认'},a.accessToken);await request('cross-rename-denied','PATCH',p+'/'+c1.id,404,{name:'Stolen'},b.accessToken);await request('cross-delete-denied','DELETE',p+'/'+c1.id,404,undefined,b.accessToken);
 const before=(await request('album-before-category-delete','GET','/api/albums/'+one.id,200,undefined,a.accessToken)).body;await request('delete-category','DELETE',p+'/'+c1.id,204,undefined,a.accessToken);assert.equal((await request('deleted-category-state','GET',p,200,undefined,a.accessToken)).body.groups.length,0);assert.deepEqual((await request('album-unchanged','GET','/api/albums/'+one.id,200,undefined,a.accessToken)).body,before);await request('repeat-delete','DELETE',p+'/'+c1.id,404,undefined,a.accessToken);assert.deepEqual((await request('search-default-after-delete','POST','/api/search/metadata',200,{originalFileName:'默认'},a.accessToken)).body.assets.items.map(x=>x.id).sort(),media.map(x=>x.id).sort());
 await request('map-before-album-delete','PUT',p+'/group',204,{groupName:'GroupOne',categoryId:c2.id},a.accessToken);await request('delete-only-visible-group-album','DELETE','/api/albums/'+one.id,204,undefined,a.accessToken);assert.deepEqual((await request('stale-group-hidden','GET',p,200,undefined,a.accessToken)).body.groups,[]);assert.equal(sql('SELECT count(*) FROM fork_album_group_category WHERE "userId"='+uuid(a.id)+' AND "groupName"=$$GroupOne$$;'),'1');const recreated=(await request('recreate-group-album','POST','/api/albums',201,{albumName:'Recreated'},a.accessToken)).body;await request('recreate-group-name','PATCH','/api/albums/'+recreated.id,200,{customGroupName:'GroupOne'},a.accessToken);assert.deepEqual((await request('mapping-reappears','GET',p,200,undefined,a.accessToken)).body.groups,[{groupName:'GroupOne',categoryId:c2.id}]);
 for(const [label,method,path,data]of [['blank','POST',p,{name:' '}],['long','POST',p,{name:'😀'.repeat(51)}],['missing-group','PUT',p+'/group',{categoryId:c2.id}],['missing-category','PUT',p+'/group',{groupName:'GroupOne'}],['bad-id','PUT',p+'/group',{groupName:'GroupOne',categoryId:'bad'}]])await request('invalid-'+label,method,path,400,data,a.accessToken);
 const key=(await request('key-create','POST','/api/api-keys',201,{name:runID,permissions:['album.read']},a.accessToken)).body;await request('key-read','GET',p,200,undefined,undefined,{'x-api-key':key.secret});await request('key-create-denied','POST',p,403,{name:'Denied'},undefined,{'x-api-key':key.secret});for(const [label,method,path,data]of [['read','GET',p,undefined],['create','POST',p,{name:'Anonymous'}],['assign','PUT',p+'/group',{groupName:'GroupOne',categoryId:null}],['rename','PATCH',p+'/'+c2.id,{name:'Anonymous'}],['delete','DELETE',p+'/'+c2.id,undefined]])await request('anonymous-'+label,method,path,401,data);
 for(const m of media){const response=await fetch(base+'/api/assets/'+m.id+'/original',{headers:{Authorization:'Bearer '+a.accessToken},signal:AbortSignal.timeout(10000)});const bytes=Buffer.from(await response.arrayBuffer());records.push({label:'original-unchanged-'+m.name,method:'GET',path:'/api/assets/'+m.id+'/original',status:response.status,expectedStatus:200,result:response.status===200&&bytes.equals(m.bytes)?'passed':'failed'});assert.equal(response.status,200);assert(bytes.equals(m.bytes));}writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));
 protocolEvidence.push({kind:'HTTP personal album categories, member visibility, concurrent group assignment, default/catalog search and unchanged albums/originals',realHTTPMedia:2,originalBytesPreserved:true,fixtures:'HTTP XMP 1970 media, post-worker year checks; SQL read-only',pending:'Complete DTO issue details, concurrent category deletion, restart/database faults and UI/device acceptance remain unverified'});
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
 const summary={kind:'partial_album_category_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Album category subset; full DTO issues, concurrent category deletion, process/database faults and UI/device acceptance remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
