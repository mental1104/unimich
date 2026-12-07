/** 通过独立 HTTP 客户端验证 Go 媒体上传、判重及原 worker 处理闭环；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes} from 'node:crypto';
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
const runID=`upload1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
async function metadata(id,ownerID){const deadline=Date.now()+60000;while(true){const rows=JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('id',a.id,'width',a.width,'height',a.height,'state',t.status,'attempts',t.attempts,'thumbnail',f.path,'size',e."fileSizeInByte")),'[]'::json) FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='thumbnail' AND NOT f."isEdited" WHERE a.id=${uuid(id)} AND a."ownerId"=${uuid(ownerID)}; COMMIT;`));const row=rows[0];assert(row?.state!=='failed',JSON.stringify(row));if(row?.state==='completed'&&row?.thumbnail){return row};assert(Date.now()<deadline,'Original worker did not complete actual metadata and thumbnail');await new Promise(resolve=>setTimeout(resolve,300));}}
try{
 const adminCredentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));
 adminToken=(await request('admin-login','POST','/api/auth/login',201,adminCredentials)).body.accessToken;
 const actors=[];
 for(const suffix of ['a','b']){const credentials={email:`${runID}-${suffix}@example.invalid`,password:randomBytes(20).toString('hex'),name:suffix,shouldChangePassword:false,quotaSizeInBytes:33554432};const user=(await request('create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:user.id});const login=(await request('login-'+suffix,'POST','/api/auth/login',201,credentials)).body;actors.push({...login,id:user.id});}
 const [a,b]=actors;
 const bytes=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="1970-01-02T12:00:00Z" xmlns:xmp="http://ns.adobe.com/xap/1.0/" xmp:CreateDate="1970-01-02T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="#2171b5"/><text x="1" y="18">${runID}</text></svg>`);
 const checksum=createHash('sha1').update(bytes).digest('hex');
 await upload('upload-unsupported',a.accessToken,bytes,'fixture.exe',400);
 await upload('upload-empty',a.accessToken,Buffer.alloc(0),'empty.svg',400);
 await upload('upload-invalid-date',a.accessToken,bytes,'fixture.svg',400,{fileCreatedAt:'invalid'});
 const created=await upload('upload-created',a.accessToken,bytes,'fixture.svg',201,{isFavorite:'true',metadata:JSON.stringify([{key:'compat.fixture',value:{synthetic:true,year:1970}}])});assert.equal(created.status,'created');assets.push(created.id);
 const row=JSON.parse(sql(`BEGIN READ ONLY; SELECT row_to_json(x) FROM (SELECT "originalPath" AS path,encode(checksum,'hex') AS hash,"isFavorite" AS favorite,"fileCreatedAt" AS created FROM asset WHERE id=${uuid(created.id)} AND "ownerId"=${uuid(a.id)}) x; COMMIT;`));
 assert.equal(row.hash,checksum);assert.equal(row.favorite,true);assert.equal(Date.parse(row.created),Date.parse('1970-01-02T12:00:00.000Z'));assert(row.path.startsWith('/data/upload/'+a.id+'/'));
 const contentHash=execFileSync('docker',['exec',`${identity.project}-worker-1`,'sha1sum',row.path],{encoding:'utf8'}).split(/\s/)[0];assert.equal(contentHash,checksum);
 const terminal=await metadata(created.id,a.id);assert.equal(terminal.width,96);assert.equal(terminal.height,64);assert.equal(terminal.size,bytes.length);assert.equal(terminal.attempts,1);assert.equal(sql(`SELECT count(*) FROM asset WHERE id=${uuid(created.id)} AND "fileCreatedAt"='1970-01-02T12:00:00Z'::timestamptz;`),'1');assert.equal(execFileSync('docker',['exec',`${identity.project}-worker-1`,'sha1sum',row.path],{encoding:'utf8'}).split(/\s/)[0],checksum);assert(terminal.thumbnail.startsWith('/data/thumbs/'+a.id+'/'));const thumbnailProbe=JSON.parse(execFileSync('docker',['exec',`${identity.project}-worker-1`,'/usr/bin/ffprobe','-v','error','-show_entries','stream=codec_name,width,height','-of','json',terminal.thumbnail],{encoding:'utf8'}));assert.equal(thumbnailProbe.streams.length,1);assert(thumbnailProbe.streams[0].width>0);assert(thumbnailProbe.streams[0].height>0);protocolEvidence.push({assetID:created.id,metadata:terminal,thumbnailProbe,fileHashMatches:true});
 assert.equal(sql(`BEGIN READ ONLY; SELECT count(*) FROM asset_metadata WHERE "assetId"=${uuid(created.id)} AND key='compat.fixture' AND value='{"synthetic":true,"year":1970}'::jsonb; COMMIT;`),'1');
 assert.equal((await request('quota-real-bytes','GET','/api/users/me',200,undefined,a.accessToken)).body.quotaUsageInBytes,bytes.length);
 assert.deepEqual(await upload('upload-content-duplicate',a.accessToken,bytes,'different-name.svg',200),{id:created.id,status:'duplicate'});
 assert.deepEqual(await upload('upload-header-duplicate',a.accessToken,Buffer.alloc(0),'invalid.exe',200,{}, {'x-immich-checksum':Buffer.from(checksum,'hex').toString('base64')}),{id:created.id,status:'duplicate'});
 assert.equal((await request('duplicate-no-extra-quota','GET','/api/users/me',200,undefined,a.accessToken)).body.quotaUsageInBytes,bytes.length);
 const separate=await upload('upload-cross-account-content',b.accessToken,bytes,'fixture.svg',201);assets.push(separate.id);assert.notEqual(separate.id,created.id);const other=await metadata(separate.id,b.id);assert.equal(other.state,'completed');
 // 真实并发上传相同内容：数据库唯一键为最终判据，恰好一个 created 和一个 duplicate。
 const concurrent=Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="48" height="32"><rect width="48" height="32" fill="#f00"/><desc>${runID}-race</desc></svg>`);
 const forms=[0,1].map(()=>{const f=new FormData();f.set('fileCreatedAt','1970-01-03T00:00:00.000Z');f.set('fileModifiedAt','1970-01-03T00:00:00.000Z');f.set('assetData',new Blob([concurrent]),'race.svg');return f;});
 const responses=await Promise.all(forms.map(body=>fetch(base+'/api/assets',{method:'POST',headers:{Authorization:`Bearer ${a.accessToken}`},body,signal:AbortSignal.timeout(20000)})));
 const race=[];for(const response of responses){const value=await response.json();records.push({label:'upload-concurrent-unique-key',method:'POST',path:'/api/assets',status:response.status,result:[200,201].includes(response.status)?'passed':'failed',response:redact(value)});race.push({httpStatus:response.status,...value});if(value.id)assets.push(value.id);}
 assert.deepEqual(race.map(r=>r.httpStatus).sort(),[200,201]);assert.equal(race[0].id,race[1].id);assert.equal(race.filter(r=>r.httpStatus===201&&r.status==='created').length,1);assert.equal(race.filter(r=>r.httpStatus===200&&r.status==='duplicate').length,1);
 assert.equal((await metadata(race[0].id,a.id)).state,'completed');
 const tiny=(await request('quota-restrict','PUT','/api/admin/users/'+b.id,200,{quotaSizeInBytes:1},adminToken)).body;assert.equal(tiny.quotaSizeInBytes,1);
 await upload('upload-quota-exceeded',b.accessToken,concurrent,'over-quota.svg',400);
 // 所有原片最终都应被账本引用；原实现通过异步 FileDelete 回收，按终态而非响应瞬间判断。
 for(const actor of actors){const deadline=Date.now()+30000;while(true){const list=execFileSync('docker',['exec',`${identity.project}-worker-1`,'find','/data/upload/'+actor.id,'-type','f'],{encoding:'utf8'}).trim().split('\n').filter(Boolean).sort();const stored=JSON.parse(sql(`SELECT COALESCE(json_agg("originalPath"),'[]'::json) FROM asset WHERE "ownerId"=${uuid(actor.id)};`)).sort();if(JSON.stringify(list)===JSON.stringify(stored))break;if(Date.now()>=deadline)assert.deepEqual(list,stored,'Unreferenced upload files did not reach cleanup terminal state');await new Promise(resolve=>setTimeout(resolve,250));}}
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
   cleanup={method:'Go HTTP deletion -> BullMQ -> original TypeScript worker; read-only database terminal check',remainingUsers:remaining};
   assert.equal(cleanup.remainingUsers,0);assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');for(const user of users){const result=execFileSync('docker',['exec',`${identity.project}-worker-1`,'sh','-c','test ! -d "$1" || find "$1" -type f','fixture-check','/data/upload/'+user.id],{encoding:'utf8'}).trim();assert.equal(result,'');}cleanup.remainingAssets=0;cleanup.remainingOriginalFiles=[];
  }
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'partial_upload_worker_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'normal image upload subset; full HTTP/media and failure recovery remain required',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
