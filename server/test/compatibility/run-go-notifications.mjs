/** 通过独立 HTTP 客户端验证通知用户/管理员 HTTP 和软删除行为；只接受归属明确的隔离栈。 */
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
const runID=`notification1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

try{
 const creds=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,creds)).body.accessToken;const actors=[];for(const name of ['a','b']){const credentials={email:runID+'-'+name+'@example.invalid',password:randomBytes(20).toString('hex'),name,shouldChangePassword:false};const u=(await request('create-'+name,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:u.id});actors.push({...((await request('login-'+name,'POST','/api/auth/login',201,credentials)).body),id:u.id});}const [a,b]=actors;
 assert.deepEqual((await request('initial-list','GET','/api/notifications',200,undefined,a.accessToken)).body,[]);
 const data={text:'中文 <b>notification</b>',nested:{array:[null,true,1.25,{x:'y'}]}};const first=(await request('admin-create-default','POST','/api/admin/notifications',201,{userId:a.id,title:'first',description:null,data,readAt:'1970-01-02T12:00:00.000Z'},adminToken)).body;assert.equal(first.level,'info');assert.equal(first.type,'Custom');assert.equal('readAt'in first,false);assert.equal('description'in first,false);assert.deepEqual(first.data,data);assert.deepEqual(Object.keys(first).sort(),['id','createdAt','level','type','title','data'].sort());
 const second=(await request('admin-create-warning','POST','/api/admin/notifications',201,{userId:a.id,title:'second',description:'',data:{},level:'warning',type:'JobFailed'},adminToken)).body;assert.equal(second.description,'');assert.deepEqual(second.data,{});
 const other=(await request('admin-create-other','POST','/api/admin/notifications',201,{userId:b.id,title:'other',level:'error',type:'BackupFailed'},adminToken)).body;
 assert.deepEqual((await request('list-owner','GET','/api/notifications',200,undefined,a.accessToken)).body,[second,first]);assert.deepEqual((await request('filter-id','GET','/api/notifications?id='+first.id,200,undefined,a.accessToken)).body,[first]);assert.deepEqual((await request('filter-level','GET','/api/notifications?level=warning',200,undefined,a.accessToken)).body,[second]);assert.deepEqual((await request('filter-type','GET','/api/notifications?type=Custom',200,undefined,a.accessToken)).body,[first]);
 assert.equal((await request('active-get-original-bug','GET','/api/notifications/'+first.id,400,undefined,a.accessToken)).body.message,'Notification not found');await request('cross-user-get','GET','/api/notifications/'+first.id,400,undefined,b.accessToken);await request('admin-not-owner','GET','/api/notifications/'+first.id,400,undefined,adminToken);
 const read=(await request('single-mark-read','PUT','/api/notifications/'+first.id,200,{readAt:'1970-01-02T20:00:00.123456+08:00'},a.accessToken)).body;assert.equal(read.readAt,'1970-01-02T12:00:00.123Z');assert.deepEqual((await request('only-unread','GET','/api/notifications?unread=true',200,undefined,a.accessToken)).body,[second]);assert.equal((await request('unread-false-all','GET','/api/notifications?unread=false',200,undefined,a.accessToken)).body.length,2);
 await request('empty-update-source-failure','PUT','/api/notifications/'+first.id,500,{},a.accessToken);const cleared=(await request('single-clear-read','PUT','/api/notifications/'+first.id,200,{readAt:null},a.accessToken)).body;assert.equal('readAt'in cleared,false);
 await request('mixed-update-denied','PUT','/api/notifications',400,{ids:[first.id,other.id],readAt:'1970-01-03T00:00:00.000Z'},a.accessToken);assert.equal(sql('SELECT count(*) FROM notification WHERE id='+uuid(first.id)+' AND "readAt" IS NULL;'),'1');await request('mixed-delete-denied','DELETE','/api/notifications',400,{ids:[first.id,other.id]},a.accessToken);assert.equal(sql('SELECT count(*) FROM notification WHERE id='+uuid(first.id)+' AND "deletedAt" IS NULL;'),'1');
 await request('bulk-mark','PUT','/api/notifications',204,{ids:[first.id,first.id,second.id],readAt:'1970-01-03T00:00:00.000Z'},a.accessToken);assert.deepEqual((await request('none-unread','GET','/api/notifications?unread=true',200,undefined,a.accessToken)).body,[]);await request('bulk-clear','PUT','/api/notifications',204,{ids:[first.id,second.id],readAt:null},a.accessToken);await request('bulk-empty-patch-source-failure','PUT','/api/notifications',500,{ids:[first.id]},a.accessToken);
 await request('single-delete','DELETE','/api/notifications/'+first.id,204,undefined,a.accessToken);assert.deepEqual((await request('deleted-get-original-behavior','GET','/api/notifications/'+first.id,200,undefined,a.accessToken)).body,first);assert.deepEqual((await request('deleted-hidden-from-search','GET','/api/notifications',200,undefined,a.accessToken)).body,[second]);await request('deleted-single-update-fails','PUT','/api/notifications/'+first.id,500,{readAt:null},a.accessToken);await request('deleted-bulk-update-allowed','PUT','/api/notifications',204,{ids:[first.id],readAt:'1970-01-04T00:00:00.000Z'},a.accessToken);assert.equal((await request('deleted-read-after-bulk','GET','/api/notifications/'+first.id,200,undefined,a.accessToken)).body.readAt,'1970-01-04T00:00:00.000Z');await request('delete-repeat','DELETE','/api/notifications/'+first.id,204,undefined,a.accessToken);await request('bulk-delete','DELETE','/api/notifications',204,{ids:[first.id,first.id,second.id]},a.accessToken);assert.deepEqual((await request('all-deleted-hidden','GET','/api/notifications',200,undefined,a.accessToken)).body,[]);
 await request('cross-user-update','PUT','/api/notifications/'+other.id,400,{readAt:null},a.accessToken);await request('missing-delete','DELETE','/api/notifications/'+randomUUID(),400,undefined,a.accessToken);await request('nonadmin-create','POST','/api/admin/notifications',403,{userId:a.id,title:'denied'},a.accessToken);await request('missing-user-fk','POST','/api/admin/notifications',500,{userId:randomUUID(),title:'missing'},adminToken);
 for(const [label,method,path,body]of [['list','GET','/api/notifications',undefined],['get','GET','/api/notifications/'+first.id,undefined],['update','PUT','/api/notifications/'+first.id,{readAt:null}],['delete','DELETE','/api/notifications/'+first.id,undefined],['update-all','PUT','/api/notifications',{ids:[first.id],readAt:null}],['delete-all','DELETE','/api/notifications',{ids:[first.id]}],['admin-create','POST','/api/admin/notifications',{userId:a.id,title:'anonymous'}]])await request('anonymous-'+label,method,path,401,body);
 for(const [label,method,path,body]of [['empty-ids','PUT','/api/notifications',{ids:[],readAt:null}],['empty-delete','DELETE','/api/notifications',{ids:[]}],['boolean-read','PUT','/api/notifications/'+first.id,{readAt:true}],['null-data','POST','/api/admin/notifications',{userId:a.id,title:'x',data:null}],['array-data','POST','/api/admin/notifications',{userId:a.id,title:'x',data:[]}],['level','POST','/api/admin/notifications',{userId:a.id,title:'x',level:'bad'}],['read-date','POST','/api/admin/notifications',{userId:a.id,title:'x',readAt:'bad'}]])await request('invalid-'+label,method,path,400,body,adminToken);
 const key=(await request('key-create','POST','/api/api-keys',201,{name:runID,permissions:['notification.read']},a.accessToken)).body;await request('key-list','GET','/api/notifications',200,undefined,undefined,{'x-api-key':key.secret});await request('key-delete-denied','DELETE','/api/notifications/'+first.id,403,undefined,undefined,{'x-api-key':key.secret});
 protocolEvidence.push({kind:'HTTP admin create and owned notification search/update/delete; original active-get/deleted-get differences; nullable readAt and mixed-batch authorization',realHTTPMedia:0,fixtures:'All business data through HTTP, SQL read-only checks',pending:'Event-generated notifications, cleanup jobs, email/templates, full DTO issue details and concurrency remain unverified'});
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
 const summary={kind:'partial_notification_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Notification HTTP subset; event-generated notifications, cleanup scheduling, email/templates, concurrent changes and complete validation issues remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
