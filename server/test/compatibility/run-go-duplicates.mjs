/** 通过独立 HTTP 客户端验证重复分组读取/解除及跨用户清理边界；只接受归属明确的隔离栈。 */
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
const runID=`duplicate1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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


/** setGroup 通过 actor 的真实批量修改接口将 ids 关联至 group，不以 SQL 伪造分组。 */
async function setGroup(label,actor,ids,group){await request(label,'PUT','/api/assets',204,{ids,duplicateId:group},actor.accessToken);}
try{
 const creds=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,creds)).body.accessToken;const actors=[];for(const name of ['a','b']){const credentials={email:runID+'-'+name+'@example.invalid',password:randomBytes(20).toString('hex'),name,shouldChangePassword:false};const u=(await request('create-'+name,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:u.id});actors.push({...((await request('login-'+name,'POST','/api/auth/login',201,credentials)).body),id:u.id});}const [a,b]=actors;
 assert.deepEqual((await request('initial-list','GET','/api/duplicates',200,undefined,a.accessToken)).body,[]);
 const media=[];for(const [i,name,actor,visibility]of [[0,'a1',a,'timeline'],[1,'a2',a,'timeline'],[2,'a3',a,'archive'],[3,'a4',a,'hidden'],[4,'a5',a,'timeline'],[5,'b1',b,'timeline'],[6,'b2',b,'timeline']]){const date='1970-01-'+String(i+2).padStart(2,'0');const bytes=Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="'+date+'T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="blue"/><desc>duplicate-'+name+'</desc></svg>');const v=await upload('upload-'+name,actor.accessToken,bytes,name+'.svg',201,{visibility});assets.push(v.id);await metadata(v.id,actor.id);media.push({id:v.id,bytes,actor,name});}const [a1,a2,a3,a4,a5,b1,b2]=media;
 const g1=randomUUID(),g2=randomUUID(),single=randomUUID(),gb=randomUUID();await setGroup('group-main',a,[a1.id,a2.id],g1);await setGroup('group-hidden',a,[a3.id,a4.id],g2);await setGroup('group-singleton',a,[a5.id],single);await setGroup('group-other',b,[b1.id,b2.id],gb);
 const listed=(await request('list-visible-group','GET','/api/duplicates',200,undefined,a.accessToken)).body;assert.equal(listed.length,1);assert.equal(listed[0].duplicateId,g1);assert.deepEqual(listed[0].assets.map(x=>x.id),[a1.id,a2.id]);assert.deepEqual(listed[0].suggestedKeepAssetIds,[a2.id]);assert(listed[0].assets.every(x=>Array.isArray(x.tags)&&x.exifInfo&&!('owner'in x)&&!('stack'in x)));assert.equal(sql('SELECT count(*) FROM asset WHERE id='+uuid(a5.id)+' AND "duplicateId" IS NULL;'),'1');assert.equal(sql('SELECT count(*) FROM asset WHERE "ownerId"='+uuid(a.id)+' AND "duplicateId"='+uuid(g2)+';'),'2');
 await request('richer-exif','PUT','/api/assets/'+a1.id,200,{description:'Richer EXIF'},a.accessToken);const tag=(await request('tag-create','POST','/api/tags',201,{name:'Duplicate tag'},a.accessToken)).body;await request('tag-associate','PUT','/api/tags/'+tag.id+'/assets',200,{ids:[a1.id]},a.accessToken);const richer=(await request('list-richer-suggestion','GET','/api/duplicates',200,undefined,a.accessToken)).body;assert.deepEqual(richer[0].suggestedKeepAssetIds,[a1.id]);assert.equal(richer[0].assets[0].tags[0].id,tag.id);
 await request('other-cannot-dismiss','DELETE','/api/duplicates/'+g1,400,undefined,b.accessToken);await request('mixed-bulk-denied','DELETE','/api/duplicates',400,{ids:[g1,gb]},a.accessToken);assert.equal(sql('SELECT count(*) FROM asset WHERE "ownerId"='+uuid(a.id)+' AND "duplicateId"='+uuid(g1)+';'),'2');await request('dismiss-main','DELETE','/api/duplicates/'+g1,204,undefined,a.accessToken);await request('dismiss-repeat-denied','DELETE','/api/duplicates/'+g1,400,undefined,a.accessToken);await request('dismiss-empty','DELETE','/api/duplicates',204,{ids:[]},a.accessToken);await request('dismiss-hidden-bulk','DELETE','/api/duplicates',204,{ids:[g2,g2]},a.accessToken);assert.deepEqual((await request('list-after-dismiss','GET','/api/duplicates',200,undefined,a.accessToken)).body,[]);assert.equal(sql('SELECT count(*) FROM asset WHERE "ownerId"='+uuid(a.id)+' AND "duplicateId" IS NOT NULL;'),'0');assert.equal((await request('other-group-preserved','GET','/api/duplicates',200,undefined,b.accessToken)).body[0].duplicateId,gb);
 const key=(await request('key-create','POST','/api/api-keys',201,{name:runID,permissions:['duplicate.read']},a.accessToken)).body;await request('key-read','GET','/api/duplicates',200,undefined,undefined,{'x-api-key':key.secret});await request('key-dismiss-denied','DELETE','/api/duplicates/'+gb,403,undefined,undefined,{'x-api-key':key.secret});await request('anonymous-list','GET','/api/duplicates',401);await request('anonymous-dismiss','DELETE','/api/duplicates/'+gb,401);await request('anonymous-bulk','DELETE','/api/duplicates',401,{ids:[gb]});await request('invalid-id','DELETE','/api/duplicates/not-a-uuid',400,undefined,a.accessToken);await request('invalid-body','DELETE','/api/duplicates',400,{},a.accessToken);
 // 只使用本轮新建账号与图片复现原跨账号 UUID 清理副作用；候选明确采用 owner 限定，该差异不宣称基线等价。
 const collision=randomUUID();await setGroup('collision-singleton-a',a,[a1.id],collision);await setGroup('collision-pair-b',b,[b1.id,b2.id],collision);await request('collision-trigger-cleanup','GET','/api/duplicates',200,undefined,a.accessToken);const otherRemaining=Number(sql('SELECT count(*) FROM asset WHERE "ownerId"='+uuid(b.id)+' AND "duplicateId"='+uuid(collision)+';'));const reference=identity.api==='sha256:ef5e7436f168ec59ea40a5d682bd57d4982b2398373bafacaa38280154870166';assert.equal(otherRemaining,reference?0:2,'Explicit singleton owner-scope compatibility difference');protocolEvidence.push({kind:'intentional_reference_side_effect_difference',sourceExpectedOtherOwnerGroupRows:0,sourceGroupMemberCountBefore:2,observedOtherOwnerGroupRows:otherRemaining,ownerScopedCandidateRequired:!reference,scope:'Same duplicate UUID assigned by HTTP to two owned temporary accounts. Candidate fixes original cleanup UPDATE owner omission; this is recorded divergence, not full equivalence acceptance.'});
 for(const m of media){const response=await fetch(base+'/api/assets/'+m.id+'/original',{headers:{Authorization:'Bearer '+m.actor.accessToken},signal:AbortSignal.timeout(10000)});const bytes=Buffer.from(await response.arrayBuffer());records.push({label:'original-unchanged-'+m.name,method:'GET',path:'/api/assets/'+m.id+'/original',status:response.status,expectedStatus:200,result:response.status===200&&bytes.equals(m.bytes)?'passed':'failed'});assert.equal(response.status,200);assert(bytes.equals(m.bytes));}writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));protocolEvidence.push({kind:'HTTP duplicate list/dismiss with real EXIF/tag suggestion, mixed-owner authorization, singleton and hidden filtering',realHTTPMedia:7,originalBytesPreserved:true,fixtures:'HTTP XMP 1970 media and read-only SQL checks',pending:'Resolve endpoint, full DTO errors, stack/deletion/concurrency/fault boundaries and full parity remain open'});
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
 const summary={kind:'partial_duplicate_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Duplicate list/dismiss subset only; resolve remains unimplemented. Intentional owner-scoped singleton cleanup difference recorded; full contracts remain open',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
