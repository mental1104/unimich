/** 通过独立 HTTP 客户端验证已有头像读取、条件请求和原 worker 清理；不宣称头像上传通过；只接受归属明确的隔离栈。 */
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
const runID=`userimages1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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


const images=[];const keys=[];const proofs=[];

/** persist 保存脱敏的协议收据，原始合成图片只留在本轮已登记的 worker 路径。 */
function persist(){writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));writeFileSync(resolve(output,'files.json'),JSON.stringify(proofs,null,2));}

/** seed 创建 actor 专属头像夹具并更新其引用；empty 为真时明确生成零字节文件，不作为成功转码证据。 */
function seed(actor,color,empty=false){const path='/data/profile/'+actor.id+'/'+randomUUID()+'.jpeg';images.push(path);const script=String.raw`const fs=require('fs'),path=require('path'),sharp=require('sharp'),crypto=require('crypto');const v=JSON.parse(fs.readFileSync(0,'utf8'));if(!/^\/data\/profile\/[a-f0-9-]{36}\/[a-f0-9-]{36}\.jpeg$/.test(v.path))throw Error('Invalid owned profile fixture');fs.mkdirSync(path.dirname(v.path),{recursive:true});(async()=>{if(v.empty)fs.writeFileSync(v.path,Buffer.alloc(0));else await sharp({create:{width:64,height:48,channels:3,background:v.color}}).jpeg({quality:80,progressive:true,chromaSubsampling:'4:4:4'}).toFile(v.path);fs.utimesSync(v.path,new Date('1970-01-02T12:00:00Z'),new Date('1970-01-02T12:00:00Z'));const bytes=fs.readFileSync(v.path),stat=fs.statSync(v.path);let metadata=null;if(!v.empty){const m=await sharp(bytes).metadata();metadata={format:m.format,width:m.width,height:m.height};}process.stdout.write(JSON.stringify({path:v.path,size:bytes.length,sha256:crypto.createHash('sha256').update(bytes).digest('hex'),etag:'W/"'+bytes.length.toString(16)+'-'+Math.floor(stat.mtimeMs).toString(16)+'"',modified:stat.mtime.toUTCString(),base64:bytes.toString('base64'),metadata}));})().catch(e=>{process.stderr.write(e.message);process.exitCode=1});`;
 const result=JSON.parse(execFileSync('docker',['exec','-i','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e',script],{input:JSON.stringify({path,color,empty}),encoding:'utf8'}));assert.equal(result.path,path);if(!empty)assert.deepEqual(result.metadata,{format:'jpeg',width:64,height:48});execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:`UPDATE "user" SET "profileImagePath"='${path}',"profileChangedAt"='1970-01-02T12:00:00Z' WHERE id=${uuid(actor.id)} AND "isAdmin"=false;`,stdio:['pipe','pipe','pipe']});assert.equal(sql('SELECT "profileImagePath" FROM "user" WHERE id='+uuid(actor.id)+';'),path);const{base64,...receipt}=result;proofs.push({...receipt,ownerID:actor.id,verified:true,origin:'Independent owned file fixture; not HTTP upload or native image conversion acceptance'});persist();return {...result,bytes:Buffer.from(base64,'base64')};}

/** fileRequest 读取 label 对应真实头像，method/headers 保留 Range 和缓存条件；fixture 验证文件标签，expected 验证实际字节。 */
async function fileRequest(label,actor,id,status,fixture,headers={},method='GET',expected){const h={'Cache-Control':'max-age=0',...headers};if(actor?.accessToken)h.Authorization='Bearer '+actor.accessToken;if(actor?.apiKey)h['x-api-key']=actor.apiKey;const response=await fetch(base+'/api/users/'+id+'/profile-image',{method,headers:h,signal:AbortSignal.timeout(10000)}),bytes=Buffer.from(await response.arrayBuffer());const selected=Object.fromEntries(['content-type','cache-control','content-length','etag','last-modified','accept-ranges','content-range','content-disposition','vary'].map(k=>[k,response.headers.get(k)]));let body=null;if(bytes.length&&response.headers.get('content-type')?.includes('application/json'))body=JSON.parse(bytes.toString());records.push({label,method,requestHeaders:Object.fromEntries(Object.entries(h).filter(([key])=>!['authorization','x-api-key'].includes(key.toLowerCase()))),status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',headers:selected,bytes:bytes.length,sha256:createHash('sha256').update(bytes).digest('hex'),response:body});persist();assert.equal(response.status,status,label);if(method==='HEAD'||status===304)assert.equal(bytes.length,0);if(expected!==undefined)assert.deepEqual(bytes,expected,label);if(fixture&&response.headers.get('etag')===fixture.etag){assert.equal(response.headers.get('last-modified'),fixture.modified);}if([200,206].includes(status)){assert.equal(selected['content-type'],'image/jpeg');assert.equal(selected['cache-control'],'public, max-age=0');assert.equal(selected.etag,fixture.etag);assert.equal(selected['last-modified'],fixture.modified);assert.equal(selected['accept-ranges'],'bytes');}return {headers:response.headers,bytes,body};}

/** removed 等待原 FileDelete worker 删除 actor 的 fixture；数据库引用必须先清空，不代替其执行文件清理。 */
async function removed(actor,fixture){assert.equal(sql('SELECT "profileImagePath" FROM "user" WHERE id='+uuid(actor.id)+';'),'');const deadline=Date.now()+60000;while(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','process.stdout.write(require("fs").existsSync(process.argv[1])?"present":"absent")',fixture.path],{encoding:'utf8'})!=='absent'){assert(Date.now()<deadline,'Original profile FileDelete did not finish');await new Promise(resolve=>setTimeout(resolve,200));}proofs.push({path:fixture.path,ownerID:actor.id,removedByOriginalWorker:true});persist();}

try{
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;const actors=[];
 for(const suffix of['a','b']){const credentials={email:runID+'-'+suffix+'@example.invalid',password:randomBytes(20).toString('hex'),name:suffix,avatarColor:'blue',shouldChangePassword:false};const user=(await request('user-create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);actors.push({...((await request('user-login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id});}const[a,b]=actors;
 await fileRequest('image-empty',a,a.id,404);await fileRequest('image-missing-user',b,randomUUID(),404);await fileRequest('image-invalid-id',a,'wrong',400);await request('image-empty-delete','DELETE','/api/users/profile-image',400,undefined,a.accessToken);
 const first=seed(a,'#c42724');await fileRequest('image-owner',a,a.id,200,first,{},'GET',first.bytes);await fileRequest('image-other-user',b,a.id,200,first,{},'GET',first.bytes);await fileRequest('image-uppercase-id',b,a.id.toUpperCase(),200,first,{},'GET',first.bytes);await fileRequest('image-head',a,a.id,200,first,{},'HEAD');await fileRequest('image-range',a,a.id,206,first,{Range:'bytes=0-9'},'GET',first.bytes.subarray(0,10));await fileRequest('image-range-suffix',a,a.id,206,first,{Range:'bytes=-10'},'GET',first.bytes.subarray(-10));await fileRequest('image-invalid-range-ignored',a,a.id,200,first,{Range:'wrong'},'GET',first.bytes);await fileRequest('image-unsatisfiable',a,a.id,404,first,{Range:'bytes=999999-'});await fileRequest('image-if-none-match',a,a.id,304,first,{'If-None-Match':first.etag});await fileRequest('image-if-modified-since',a,a.id,304,first,{'If-Modified-Since':first.modified});await fileRequest('image-no-cache',a,a.id,200,first,{'If-None-Match':first.etag,'Cache-Control':'no-cache'},'GET',first.bytes);await fileRequest('image-if-range-weak',a,a.id,206,first,{'If-Range':first.etag,Range:'bytes=0-9'},'GET',first.bytes.subarray(0,10));await fileRequest('image-if-range-strong-stale',a,a.id,200,first,{'If-Range':first.etag.slice(2),Range:'bytes=0-9'},'GET',first.bytes);await fileRequest('image-if-match-failed',a,a.id,404,first,{'If-Match':'"stale"'});
 for(const permission of['user.read','userProfileImage.read']){const key=(await request('key-create-'+permission,'POST','/api/api-keys',201,{name:runID,permissions:[permission]},a.accessToken)).body;keys.push({id:key.id,token:a.accessToken});await fileRequest('image-key-'+permission,{apiKey:key.secret},a.id,permission==='userProfileImage.read'?200:403,first);await request('image-key-delete-denied-'+permission,'DELETE','/api/users/profile-image',403,undefined,undefined,{'x-api-key':key.secret});}
 await fileRequest('image-anonymous',null,a.id,401);await request('image-anonymous-delete','DELETE','/api/users/profile-image',401);
 await request('image-body-cannot-select-other','DELETE','/api/users/profile-image',400,{userId:a.id},b.accessToken);assert.equal(sql('SELECT "profileImagePath" FROM "user" WHERE id='+uuid(a.id)+';'),first.path);
 const other=seed(b,'#2474c4'),deleteKey=(await request('key-create-delete','POST','/api/api-keys',201,{name:runID,permissions:['userProfileImage.delete']},b.accessToken)).body;keys.push({id:deleteKey.id,token:b.accessToken});await request('image-key-delete-own','DELETE','/api/users/profile-image',204,{userId:a.id},undefined,{'x-api-key':deleteKey.secret});await removed(b,other);assert.equal(sql('SELECT "profileImagePath" FROM "user" WHERE id='+uuid(a.id)+';'),first.path);
 // 软删除只修改本轮账号的查询夹具，不投递用户清理；恢复后必须仍可读取同一文件。
 execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:'UPDATE "user" SET "deletedAt"=now() WHERE id='+uuid(a.id)+' AND "isAdmin"=false;',stdio:['pipe','pipe','pipe']});await fileRequest('image-soft-deleted-user',b,a.id,404);execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:'UPDATE "user" SET "deletedAt"=NULL WHERE id='+uuid(a.id)+' AND "isAdmin"=false;',stdio:['pipe','pipe','pipe']});await fileRequest('image-restored-user',b,a.id,200,first,{},'GET',first.bytes);
 await request('image-delete','DELETE','/api/users/profile-image',204,undefined,a.accessToken);await removed(a,first);assert.equal(sql(`SELECT count(*) FROM "user" WHERE id=${uuid(a.id)} AND "profileChangedAt">'1971-01-01T00:00:00Z';`),'1');await fileRequest('image-after-delete',b,a.id,404);await fileRequest('image-head-after-delete',b,a.id,404,undefined,{},'HEAD');await request('image-delete-again','DELETE','/api/users/profile-image',400,undefined,a.accessToken);
 const missing=seed(a,'#31b638');execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','require("fs").unlinkSync(process.argv[1])',missing.path]);await fileRequest('image-missing-disk',b,a.id,404);await request('image-delete-missing-disk','DELETE','/api/users/profile-image',204,undefined,a.accessToken);
 const empty=seed(a,'#000000',true);await fileRequest('image-empty-file',a,a.id,200,empty,{},'GET',Buffer.alloc(0));await fileRequest('image-empty-file-range',a,a.id,404,empty,{Range:'bytes=0-0'});await request('image-delete-empty-file','DELETE','/api/users/profile-image',204,undefined,a.accessToken);await removed(a,empty);
}catch(error){failure={message:error.message};}
finally{
 try{if(failure)throw Error('Validation failed; owned profile fixtures retained for reconciliation');for(const key of keys)await request('cleanup-key','DELETE','/api/api-keys/'+key.id,204,undefined,key.token);for(const user of users)await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);if(users.length){const ids=users.map(u=>uuid(u.id)).join(','),deadline=Date.now()+60000;while(sql('SELECT count(*) FROM "user" WHERE id IN('+ids+');')!=='0'){assert(Date.now()<deadline,'Profile user cleanup timed out');await new Promise(resolve=>setTimeout(resolve,200));}assert.equal(sql('SELECT count(*) FROM asset WHERE "ownerId" IN('+ids+');'),'0');}for(const path of images)assert.equal(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','process.stdout.write(require("fs").existsSync(process.argv[1])?"present":"absent")',path],{encoding:'utf8'}),'absent');cleanup={remainingUsers:0,remainingAssets:0,remainingCapturedImageFiles:0};}catch(error){cleanup={error:error.message};}
 const summary={kind:'user_profile_image_existing_file_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result!=='passed').length,assertionsPassed:!failure&&!cleanup.error,failure,cleanup,evidence:output,scope:'Existing independently generated profile files, read/HEAD/range/conditional/API key and real FileDelete; HTTP upload/native conversion/color management and full client/concurrency/fault contracts remain open'};persist();writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(!summary.assertionsPassed)process.exitCode=1;
}
