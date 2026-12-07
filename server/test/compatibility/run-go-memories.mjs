/** 通过独立 HTTP 客户端验证回忆 CRUD、成员过滤与统计；只接受归属明确的隔离栈。 */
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
const runID=`memory1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 const creds=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,creds)).body.accessToken;
 const actors=[];for(const name of ['a','b']){const credentials={email:runID+'-'+name+'@example.invalid',password:randomBytes(20).toString('hex'),name,shouldChangePassword:false};const u=(await request('create-'+name,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:u.id});actors.push({...((await request('login-'+name,'POST','/api/auth/login',201,credentials)).body),id:u.id});}const [a,b]=actors;
 const input={type:'on_this_day',data:{year:1970},memoryAt:'1970-01-02T12:00:00.000Z'};
 assert.deepEqual((await request('initial-list','GET','/api/memories',200,undefined,a.accessToken)).body,[]);
 const empty=(await request('empty-create','POST','/api/memories',201,input,a.accessToken)).body;assert.deepEqual(empty.assets,[]);assert.equal(empty.isSaved,false);assert.equal('seenAt'in empty,false);assert.equal('showAt'in empty,false);assert.equal('hideAt'in empty,false);assert.equal('deletedAt'in empty,false);
 assert.deepEqual((await request('empty-search-hidden','GET','/api/memories',200,undefined,a.accessToken)).body,[]);assert.deepEqual((await request('empty-counts','GET','/api/memories/statistics',200,undefined,a.accessToken)).body,{total:1});assert.equal((await request('stats-ignore-id','GET','/api/memories/statistics?id='+randomUUID()+'&size=1&page=2',200,undefined,a.accessToken)).body.total,1);
 const media=[];for(const [name,actor,visibility]of [['first',a,'timeline'],['second',a,'timeline'],['hidden',a,'hidden'],['locked',a,'locked'],['other',b,'timeline']]){const bytes=Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="blue"/><desc>memory-'+name+'</desc></svg>');const v=await upload('upload-'+name,actor.accessToken,bytes,name+'.svg',201,{visibility});assets.push(v.id);await metadata(v.id,actor.id);media.push({id:v.id,bytes,actor,name});}const [first,second,hidden,locked,other]=media;const missing=randomUUID();
 const primary=(await request('create-filtered-members','POST','/api/memories',201,{...input,showAt:'1970-01-02T00:00:00.000Z',hideAt:'1970-01-02T23:59:59.999Z',assetIds:[first.id,first.id,hidden.id,locked.id,other.id,missing]},a.accessToken)).body;assert.deepEqual(primary.assets.map(x=>x.id),[first.id]);assert.equal(primary.assets[0].ownerId,a.id);assert.equal('owner'in primary.assets[0],false);assert.equal('exifInfo'in primary.assets[0],false);assert.equal('tags'in primary.assets[0],false);assert.equal(sql('SELECT count(*) FROM memory_asset WHERE "memoriesId"='+uuid(primary.id)+';'),'2');
 const birthday=(await request('birthday-create','POST','/api/memories',201,{type:'birthday',data:{year:1970,personId:randomUUID(),personName:'测试人物'},memoryAt:'2099-01-02T00:00:00.000Z',showAt:'2099-01-01T00:00:00.000Z',hideAt:'2099-01-03T00:00:00.000Z',assetIds:[second.id]},a.accessToken)).body;assert.equal(birthday.data.personName,'测试人物');
 assert.deepEqual((await request('search-default','GET','/api/memories',200,undefined,a.accessToken)).body.map(x=>x.id),[birthday.id,primary.id]);assert.deepEqual((await request('search-ascending','GET','/api/memories?order=asc',200,undefined,a.accessToken)).body.map(x=>x.id),[primary.id,birthday.id]);assert.equal((await request('search-random','GET','/api/memories?order=random',200,undefined,a.accessToken)).body.length,2);
 assert.deepEqual((await request('search-for-date','GET','/api/memories?for=1970-01-02',200,undefined,a.accessToken)).body.map(x=>x.id),[primary.id]);assert.equal((await request('stats-for-date','GET','/api/memories/statistics?for=1970-01-02',200,undefined,a.accessToken)).body.total,2);
 assert.deepEqual((await request('search-upcoming','GET','/api/memories?isUpcoming=true',200,undefined,a.accessToken)).body.map(x=>x.id),[birthday.id]);assert.deepEqual((await request('search-not-upcoming','GET','/api/memories?isUpcoming=false',200,undefined,a.accessToken)).body.map(x=>x.id),[primary.id]);assert.deepEqual((await request('search-type','GET','/api/memories?type=birthday',200,undefined,a.accessToken)).body.map(x=>x.id),[birthday.id]);assert.deepEqual((await request('search-page','GET','/api/memories?order=asc&size=1&page=2',200,undefined,a.accessToken)).body.map(x=>x.id),[birthday.id]);assert.deepEqual((await request('search-id','GET','/api/memories?id='+primary.id,200,undefined,a.accessToken)).body.map(x=>x.id),[primary.id]);assert.deepEqual((await request('search-other-owner','GET','/api/memories',200,undefined,b.accessToken)).body,[]);
 const saved=(await request('update-saved-seen-date','PUT','/api/memories/'+primary.id,200,{isSaved:true,seenAt:'1970-01-03T12:00:00.123456+08:00',memoryAt:'1970-01-02T20:00:00.000+08:00'},a.accessToken)).body;assert.equal(saved.seenAt,'1970-01-03T04:00:00.123Z');assert.equal(saved.memoryAt,input.memoryAt);assert.equal(saved.isSaved,true);assert.deepEqual((await request('search-saved','GET','/api/memories?isSaved=true',200,undefined,a.accessToken)).body.map(x=>x.id),[primary.id]);assert.equal((await request('stats-saved','GET','/api/memories/statistics?isSaved=true',200,undefined,a.accessToken)).body.total,1);
 const unsaved=(await request('patch-alias','PATCH','/api/memories/'+primary.id,200,{isSaved:false},a.accessToken)).body;assert.equal(unsaved.isSaved,false);
 const added=(await request('bulk-add','PUT','/api/memories/'+primary.id+'/assets',200,{ids:[first.id,second.id,second.id,other.id,locked.id,missing]},a.accessToken)).body;assert.deepEqual(added.map(x=>[x.success,x.error??null]),[[false,'duplicate'],[true,null],[false,'duplicate'],[false,'no_permission'],[false,'no_permission'],[false,'no_permission']]);
 const removed=(await request('bulk-remove','DELETE','/api/memories/'+primary.id+'/assets',200,{ids:[first.id,first.id,other.id]},a.accessToken)).body;assert.deepEqual(removed.map(x=>[x.success,x.error??null]),[[true,null],[false,'not_found'],[false,'not_found']]);assert.equal((await request('get-after-members','GET','/api/memories/'+primary.id,200,undefined,a.accessToken)).body.assets[0].id,second.id);
 const before=(await request('get-before-empty-bulk','GET','/api/memories/'+primary.id,200,undefined,a.accessToken)).body.updatedAt;assert.deepEqual((await request('bulk-add-empty','PUT','/api/memories/'+primary.id+'/assets',200,{ids:[]},a.accessToken)).body,[]);assert.equal((await request('get-after-empty-bulk','GET','/api/memories/'+primary.id,200,undefined,a.accessToken)).body.updatedAt,before);
 await request('low-rating','PUT','/api/assets/'+second.id,200,{rating:1},a.accessToken);assert.deepEqual((await request('low-rating-get','GET','/api/memories/'+primary.id,200,undefined,a.accessToken)).body.assets,[]);assert.equal(sql('SELECT count(*) FROM memory_asset WHERE "memoriesId"='+uuid(primary.id)+';'),'2');await request('restore-rating','PUT','/api/assets/'+second.id,200,{rating:3},a.accessToken);assert.equal((await request('restored-rating-get','GET','/api/memories/'+primary.id,200,undefined,a.accessToken)).body.assets.length,1);
 for(const [label,method,path,data]of [['get','GET','/api/memories/'+primary.id,undefined],['update','PUT','/api/memories/'+primary.id,{isSaved:true}],['patch','PATCH','/api/memories/'+primary.id,{isSaved:true}],['delete','DELETE','/api/memories/'+primary.id,undefined],['add','PUT','/api/memories/'+primary.id+'/assets',{ids:[first.id]}],['remove','DELETE','/api/memories/'+primary.id+'/assets',{ids:[second.id]}]]){await request('stranger-'+label,method,path,400,data,b.accessToken);await request('anonymous-'+label,method,path,401,data);}
 await request('anonymous-list','GET','/api/memories',401);await request('anonymous-create','POST','/api/memories',401,input);await request('anonymous-stats','GET','/api/memories/statistics',401);
 for(const [label,data]of [['type',{...input,type:'bad'}],['year',{...input,data:{year:999}}],['birthday',{...input,type:'birthday'}],['date',{...input,memoryAt:'1970-01-02'}]])await request('invalid-create-'+label,'POST','/api/memories',400,data,a.accessToken);await request('invalid-empty-update','PUT','/api/memories/'+primary.id,400,{},a.accessToken);await request('invalid-query','GET','/api/memories?isSaved=TRUE',400,undefined,a.accessToken);
 const key=(await request('key-create','POST','/api/api-keys',201,{name:runID,permissions:['memory.read']},a.accessToken)).body;await request('key-read','GET','/api/memories/'+primary.id,200,undefined,undefined,{'x-api-key':key.secret});await request('key-create-denied','POST','/api/memories',403,input,undefined,{'x-api-key':key.secret});await request('key-stats-denied','GET','/api/memories/statistics',403,undefined,undefined,{'x-api-key':key.secret});
 await request('delete-memory','DELETE','/api/memories/'+primary.id,204,undefined,a.accessToken);await request('deleted-get','GET','/api/memories/'+primary.id,400,undefined,a.accessToken);assert.equal(sql('SELECT count(*) FROM memory_asset WHERE "memoriesId"='+uuid(primary.id)+';'),'0');
 for(const m of media){if(m===locked)continue;const response=await fetch(base+'/api/assets/'+m.id+'/original',{headers:{Authorization:'Bearer '+m.actor.accessToken},signal:AbortSignal.timeout(10000)});const bytes=Buffer.from(await response.arrayBuffer());records.push({label:'original-unchanged-'+m.name,method:'GET',path:'/api/assets/'+m.id+'/original',status:response.status,expectedStatus:200,result:response.status===200&&bytes.equals(m.bytes)?'passed':'failed'});assert.equal(response.status,200);assert(bytes.equals(m.bytes));}writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));
 protocolEvidence.push({kind:'HTTP memory CRUD/filtering/statistics/bulk membership, original source visibility/rating and permission semantics',realHTTPMedia:5,originalByteChecks:4,originalBytesPreserved:true,fixtures:'HTTP business setup, SQL read-only',pending:'Hidden-person search filter, soft-deleted memories, timezone clock boundaries, complete DTO issues, concurrency and sync remain unverified'});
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
 const summary={kind:'partial_memory_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Memory subset; hidden people, soft deletion, timezones, full DTO errors, concurrency and sync entities remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
