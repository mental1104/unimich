/** 通过独立 HTTP 客户端验证人物版本 CRUD、分页和 scope/资源权限；只接受归属明确的隔离栈。 */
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
const runID=`people1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

/** 只读 SQL 独立核对本轮 UUID 的持久化状态；连接强制 read-only，不用于创建人物或伪造面孔。 */
function sql(statement){return execFileSync('docker',['exec','-i','-e','PGOPTIONS=-c default_transaction_read_only=on',`${identity.project}-database-1`,'psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}

/** uuid 只允许本轮记录的 UUID 进入只读 oracle，返回带引号的数据库 UUID 字面量。 */
function uuid(value){assert.match(value,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);return `'${value}'`;}

const keys=[];
try{
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));
 adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const actors=[];
 for(const suffix of ['a','b']){
  const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false};
  const user=(await request('user-create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});
  actors.push({...((await request('user-login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id});
 }
 const [a,b]=actors;
 const blank=(await request('create-empty','POST','/api/people',201,{},a.accessToken)).body;
 assert.equal(blank.name,'');assert.equal(blank.birthDate,null);assert.equal(blank.thumbnailPath,'');assert.equal(blank.isHidden,false);assert.equal(blank.isFavorite,false);assert(!('color' in blank));
 assert.deepEqual(blank.otherPeople,[]);assert.deepEqual(blank.sharedBy,[]);assert.deepEqual(blank.sharedWith,[]);
 assert.deepEqual(Object.keys(blank).sort(),['id','name','birthDate','thumbnailPath','isHidden','isFavorite','updatedAt','otherPeople','sharedBy','sharedWith'].sort());
 const person=(await request('create-fields','POST','/api/people',201,{name:'人物1970-é',birthDate:'1970-01-02',isHidden:true,isFavorite:true,color:'AbC',unknown:'ignored'},a.accessToken)).body;
 assert.equal(person.birthDate,'1970-01-02');assert.equal(person.color,'#AbC');assert.equal(person.isHidden,true);assert.equal(person.isFavorite,true);
 assert.deepEqual((await request('get','GET','/api/people/'+person.id,200,undefined,a.accessToken)).body,person);
 await request('get-uppercase','GET','/api/people/'+person.id.toUpperCase(),400,undefined,a.accessToken);
 assert.equal(sql(`SELECT "birthDate"::text||'/'||color FROM person WHERE "ownerId"=${uuid(a.id)} AND "personGroupId"=${uuid(person.id)};`),'1970-01-02/#AbC');
 const other=(await request('other-create','POST','/api/people',201,{name:'foreign'},b.accessToken)).body;
 for(const token of [b.accessToken,adminToken]){
  await request('foreign-get-'+records.length,'GET','/api/people/'+person.id,400,undefined,token);
  await request('foreign-update-'+records.length,'PATCH','/api/people/'+person.id,400,{name:'forbidden'},token);
  await request('foreign-delete-'+records.length,'DELETE','/api/people/'+person.id,400,undefined,token);
 }
 const updated=(await request('update-clear','PUT','/api/people/'+person.id,200,{name:'renamed',birthDate:null,isHidden:false,isFavorite:false,color:null},a.accessToken)).body;
 assert.equal(updated.name,'renamed');assert.equal(updated.birthDate,null);assert.equal(updated.isHidden,false);assert(!('color' in updated));assert(Date.parse(updated.updatedAt)>=Date.parse(person.updatedAt));
 assert.equal((await request('patch','PATCH','/api/people/'+person.id,200,{color:'ABCDEF12'},a.accessToken)).body.color,'#ABCDEF12');
 for(const body of [{},{name:null},{name:4},{isHidden:null},{isFavorite:'false'},{color:'12345'},{birthDate:'2999-01-01'},{birthDate:'bad'},{featureFaceAssetId:null},{featureFaceAssetId:'bad'},{userId:a.id}])await request('update-invalid-'+records.length,'PATCH','/api/people/'+person.id,400,body,a.accessToken);
 for(const body of [null,{isHidden:null},{isFavorite:0},{name:[]},{color:4},{birthDate:'bad'}])await request('create-invalid-'+records.length,'POST','/api/people',400,body,a.accessToken);
 await request('override-personal-other','PUT','/api/people/'+other.id,400,{userId:b.id,color:null},a.accessToken);
 await request('override-unshared-name','PUT','/api/people/'+other.id,400,{userId:b.id,name:'no'},a.accessToken);
 await request('override-name-self','PATCH','/api/people/'+person.id,200,{userId:a.id,name:'self-only'},a.accessToken);
 await request('feature-inaccessible','PUT','/api/people/'+person.id,400,{featureFaceAssetId:randomUUID()},a.accessToken);
 const before=sql(`SELECT name FROM person WHERE "ownerId"=${uuid(a.id)} AND "personGroupId"=${uuid(blank.id)};`);
 await request('bulk-invalid-rejects-before-write','PUT','/api/people',400,{people:[{id:blank.id,name:'must-not-save'},{id:person.id,isHidden:null}]},a.accessToken);
 assert.equal(sql(`SELECT name FROM person WHERE "ownerId"=${uuid(a.id)} AND "personGroupId"=${uuid(blank.id)};`),before);
 const absent=randomUUID();
 assert.deepEqual((await request('bulk-partial','PUT','/api/people',200,{people:[{id:blank.id,name:'bulk'},{id:other.id,name:'no'},{id:absent,name:'missing'},{id:person.id,color:'fff'}]},a.accessToken)).body,[{id:blank.id,success:true},{id:other.id,success:false,error:'unknown'},{id:absent,success:false,error:'unknown'},{id:person.id,success:true}]);
 assert.equal((await request('bulk-color-remains','GET','/api/people/'+person.id,200,undefined,a.accessToken)).body.color,'#ABCDEF12');
 assert.deepEqual((await request('bulk-empty','PUT','/api/people',200,{people:[]},a.accessToken)).body,[]);
 assert.deepEqual((await request('bulk-id-only','PUT','/api/people',200,{people:[{id:blank.id}]},a.accessToken)).body,[{id:blank.id,success:true}]);
 // 没有通过 SQL 伪造面孔：命名记录不应因此自动进入 people 列表。
 for(const query of ['', '?withHidden=true','?isHidden=false','?isFavorite=true','?name=renamed','?page=1.0&size=1','?closestPersonId='+person.id,'?closestAssetId='+randomUUID(),'?sharedById='+b.id])assert.deepEqual((await request('list-empty-no-faces-'+records.length,'GET','/api/people'+query,200,undefined,a.accessToken)).body,{total:0,hidden:0,people:[],hasNextPage:false});
 for(const query of ['?size=0','?size=1001','?page=0','?page=1.2','?isHidden=TRUE','?withHidden=null','?closestPersonId=bad'])await request('list-invalid-'+records.length,'GET','/api/people'+query,400,undefined,a.accessToken);
 assert.deepEqual((await request('statistics','GET','/api/people/'+person.id+'/statistics',200,undefined,a.accessToken)).body,{assets:0});
 await request('thumbnail-missing','GET','/api/people/'+person.id+'/thumbnail',404,undefined,a.accessToken);
 // scope 独立于资源权限：statistics key 不要求额外 person.read scope，资源仍须本人可读。
 for(const permissions of [['person.read'],['person.statistics'],['person.create']]){
  const key=(await request('key-create-'+permissions[0],'POST','/api/api-keys',201,{name:runID,permissions},a.accessToken)).body;keys.push({id:key.id,token:a.accessToken});
  const headers={'x-api-key':key.secret};
  await request('key-get-'+permissions[0],'GET','/api/people/'+person.id,permissions[0]==='person.read'?200:403,undefined,undefined,headers);
  await request('key-stat-'+permissions[0],'GET','/api/people/'+person.id+'/statistics',permissions[0]==='person.statistics'?200:403,undefined,undefined,headers);
  await request('key-update-denied-'+permissions[0],'PATCH','/api/people/'+person.id,403,{name:'no'},undefined,headers);
 }
 await request('delete-mixed-denied','DELETE','/api/people',400,{ids:[person.id,other.id]},a.accessToken);
 assert.equal((await request('delete-mixed-preserved','GET','/api/people/'+person.id,200,undefined,a.accessToken)).body.name,'self-only');
 await request('delete-empty','DELETE','/api/people',204,{ids:[]},a.accessToken);
 await request('delete-one-default','DELETE','/api/people/'+blank.id,204,undefined,a.accessToken);
 await request('deleted-get-denied','GET','/api/people/'+blank.id,400,undefined,a.accessToken);
 await request('delete-bulk-duplicate','DELETE','/api/people',204,{ids:[person.id,person.id]},a.accessToken);
 assert.equal(sql(`SELECT count(*) FROM person WHERE "personGroupId" IN (${uuid(blank.id)},${uuid(person.id)});`),'0');
 assert.equal(sql(`SELECT count(*) FROM person_group WHERE id IN (${uuid(blank.id)},${uuid(person.id)});`),'0');
 await request('delete-foreign-owner-self','DELETE','/api/people/'+other.id,204,{userId:b.id},b.accessToken);
 await request('anonymous-list-denied','GET','/api/people',401);
 await request('anonymous-create-denied','POST','/api/people',401,{});
}catch(error){failure={message:error.message};}
finally{
 try{
  for(const key of keys)await request('cleanup-api-key','DELETE','/api/api-keys/'+key.id,204,undefined,key.token);
  for(const user of users)await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);
  const ids=users.map(u=>uuid(u.id)).join(',');
  if(ids){const deadline=Date.now()+30000;while(sql(`SELECT count(*) FROM "user" WHERE id IN (${ids});`)!=='0'){assert(Date.now()<deadline,'User cleanup timed out');await new Promise(resolve=>setTimeout(resolve,250));}assert.equal(sql(`SELECT count(*) FROM person WHERE "ownerId" IN (${ids});`),'0');assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');}
  if(keys.length)assert.equal(sql(`SELECT count(*) FROM api_key WHERE id IN (${keys.map(k=>uuid(k.id)).join(',')});`),'0');
  cleanup={remainingUsers:0,remainingPeople:0,remainingAssets:0,remainingKeys:0};
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'people_crud_http_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,scope:'HTTP-created person CRUD, empty face-based pagination, bulk/UUID/scope/ownership; positive faces, sharing, merge and worker thumbnails remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
