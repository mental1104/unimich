/** 通过独立 HTTP 客户端验证共享相簿评论、点赞与统计；只接受归属明确的隔离栈。 */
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
const runID=`activity1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 const actors=[];for(const name of ['owner','viewer','stranger']){const credentials={email:runID+'-'+name+'@example.invalid',password:randomBytes(20).toString('hex'),name,shouldChangePassword:false};const u=(await request('create-'+name,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:u.id});actors.push({...((await request('login-'+name,'POST','/api/auth/login',201,credentials)).body),id:u.id});}const [a,b,c]=actors;for(const actor of actors)await request('stable-avatar-'+actors.indexOf(actor),'PUT','/api/users/me',200,{avatarColor:'blue'},actor.accessToken);
 const album=(await request('album-create','POST','/api/albums',201,{albumName:runID,albumUsers:[{userId:b.id,role:'viewer'}]},a.accessToken)).body;const q='?albumId='+album.id;
 assert.deepEqual((await request('initial-list','GET','/api/activities'+q,200,undefined,a.accessToken)).body,[]);
 const input={albumId:album.id,type:'comment',comment:'  中文 <b>comment</b>  '};const comment=(await request('viewer-comment','POST','/api/activities',201,input,b.accessToken)).body;assert.equal(comment.comment,input.comment);assert.equal(comment.assetId,null);assert.equal(comment.user.id,b.id);assert.deepEqual(Object.keys(comment).sort(),['id','createdAt','user','assetId','type','comment'].sort());assert.deepEqual(Object.keys(comment.user).sort(),['id','email','name','profileImagePath','avatarColor','profileChangedAt'].sort());
 const second=(await request('repeated-comment','POST','/api/activities',201,input,b.accessToken)).body;assert.notEqual(second.id,comment.id);
 const like=(await request('owner-like','POST','/api/activities',201,{albumId:album.id,type:'like'},a.accessToken)).body;assert.equal(like.comment,null);
 assert.deepEqual((await request('duplicate-like','POST','/api/activities',200,{albumId:album.id,type:'like',comment:''},a.accessToken)).body,like);
 assert.deepEqual((await request('list-order','GET','/api/activities'+q,200,undefined,b.accessToken)).body.map(x=>x.id),[comment.id,second.id,like.id]);
 assert.deepEqual((await request('filter-likes','GET','/api/activities'+q+'&type=like',200,undefined,a.accessToken)).body,[like]);
 assert.equal((await request('filter-user','GET','/api/activities'+q+'&userId='+b.id,200,undefined,a.accessToken)).body.length,2);
 assert.equal((await request('filter-comment','GET','/api/activities'+q+'&type=comment',200,undefined,a.accessToken)).body.length,2);
 assert.equal((await request('level-asset-no-id','GET','/api/activities'+q+'&level=asset',200,undefined,a.accessToken)).body.length,3);
 assert.equal((await request('level-album-ignore-id','GET','/api/activities'+q+'&level=album&assetId='+randomUUID(),200,undefined,a.accessToken)).body.length,3);
 assert.deepEqual((await request('stats','GET','/api/activities/statistics'+q,200,undefined,a.accessToken)).body,{comments:2,likes:1});assert.equal(sql('SELECT count(*) FROM activity WHERE "albumId"='+uuid(album.id)+';'),'3');
 for(const [label,method,path,data]of [['list','GET','/api/activities'+q,undefined],['stats','GET','/api/activities/statistics'+q,undefined],['create','POST','/api/activities',input],['delete','DELETE','/api/activities/'+comment.id,undefined]]){await request('anonymous-'+label,method,path,401,data);await request('stranger-'+label,method,path,400,data,c.accessToken);}
 await request('viewer-not-moderator','DELETE','/api/activities/'+like.id,400,undefined,b.accessToken);
 await request('disable','PATCH','/api/albums/'+album.id,200,{isActivityEnabled:false},a.accessToken);await request('disabled-create','POST','/api/activities',400,input,b.accessToken);assert.equal((await request('disabled-read','GET','/api/activities'+q,200,undefined,b.accessToken)).body.length,3);
 await request('remove-viewer','DELETE','/api/albums/'+album.id+'/user/'+b.id,204,undefined,a.accessToken);await request('removed-read-denied','GET','/api/activities'+q,400,undefined,b.accessToken);
 await request('author-delete-after-leave','DELETE','/api/activities/'+comment.id,204,undefined,b.accessToken);await request('owner-delete-other','DELETE','/api/activities/'+second.id,204,undefined,a.accessToken);await request('delete-again','DELETE','/api/activities/'+second.id,400,undefined,a.accessToken);await request('delete-own-like','DELETE','/api/activities/'+like.id,204,undefined,a.accessToken);
 assert.deepEqual((await request('stats-empty','GET','/api/activities/statistics'+q,200,undefined,a.accessToken)).body,{comments:0,likes:0});await request('enable','PATCH','/api/albums/'+album.id,200,{isActivityEnabled:true},a.accessToken);
 for(const [label,data]of [['blank',{...input,comment:'  '}],['missing',{albumId:album.id,type:'comment'}],['like-comment',{albumId:album.id,type:'like',comment:'x'}],['null',{...input,comment:null}],['type',{...input,type:'bad'}]])await request('invalid-'+label,'POST','/api/activities',400,data,a.accessToken);
 const key=(await request('create-key','POST','/api/api-keys',201,{name:runID,permissions:['activity.read']},a.accessToken)).body;await request('key-read','GET','/api/activities'+q,200,undefined,undefined,{'x-api-key':key.secret});await request('key-deny-stats','GET','/api/activities/statistics'+q,403,undefined,undefined,{'x-api-key':key.secret});await request('key-deny-create','POST','/api/activities',403,input,undefined,{'x-api-key':key.secret});
 const bytes=Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="red"/><desc>'+runID+'</desc></svg>');const media=await upload('media-upload',a.accessToken,bytes,'activity.svg',201);assets.push(media.id);await metadata(media.id,a.id);await request('album-add','PUT','/api/albums/'+album.id+'/assets',200,{ids:[media.id]},a.accessToken);
 const reaction=(await request('asset-comment','POST','/api/activities',201,{...input,assetId:media.id},a.accessToken)).body;assert.equal(reaction.assetId,media.id);assert.equal((await request('filter-asset','GET','/api/activities'+q+'&assetId='+media.id,200,undefined,a.accessToken)).body.length,1);assert.equal((await request('filter-album','GET','/api/activities'+q+'&level=album',200,undefined,a.accessToken)).body.length,0);assert.deepEqual((await request('asset-stats','GET','/api/activities/statistics'+q+'&assetId='+media.id,200,undefined,a.accessToken)).body,{comments:1,likes:0});await request('remove-asset','DELETE','/api/albums/'+album.id+'/assets',200,{ids:[media.id]},a.accessToken);assert.equal(sql('SELECT count(*) FROM activity WHERE id='+uuid(reaction.id)+';'),'0');
 protocolEvidence.push({kind:'HTTP comment/like CRUD, duplicate like, viewer/owner/author permissions, filtering, counts and asset membership cascade',realHTTPMedia:1,fixtures:'HTTP business setup, SQL read-only',pending:'Complete validation errors, concurrent likes and locked/deleted resources remain unverified'});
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
 const summary={kind:'partial_activity_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Activity subset; complete validation error details, concurrency and deleted/locked resource filtering remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
