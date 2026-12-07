/** 通过独立 HTTP 客户端验证原备份文件上传、覆盖、下载、目录与删除；只接受归属明确的隔离栈。 */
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
const runID=`backups1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let cleanup;let adminToken;

/** redact 隐藏 value 内的认证字符串；保留错误、目录和字节摘要供对照。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

/** request 从隔离容器外发送 method/path；body 为 DTO 或 FormData，token/headers 仅在内存使用。
 * 严格核对 expected；返回实际 bytes/headers/解析正文，证据不保存 SQL 文件正文或凭据。
 */
async function request(label,method,path,expected,body,token,headers={}){
 const h={...headers};if(token)h.Authorization='Bearer '+token;
 if(body!==undefined&&!(body instanceof FormData))h['content-type']='application/json';
 const response=await fetch(base+path,{method,headers:h,body:body===undefined?undefined:body instanceof FormData?body:JSON.stringify(body),redirect:'manual',signal:AbortSignal.timeout(15000)});
 const bytes=Buffer.from(await response.arrayBuffer());const json=response.headers.get('content-type')?.includes('application/json');const value=json&&bytes.length?JSON.parse(bytes.toString()):null;
 records.push({label,method,path,status:response.status,expectedStatus:expected,result:response.status===expected?'passed':'failed',response:redact(value),bytes:bytes.length,sha256:json?undefined:createHash('sha256').update(bytes).digest('hex'),headers:Object.fromEntries(['content-type','content-disposition','cache-control','content-range','accept-ranges'].map(k=>[k,response.headers.get(k)]))});
 writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(response.status,expected,label);return {body:value,bytes,headers:response.headers};
}

/** sql 在本栈数据库强制只读，返回 statement 的纯文本结果，不写业务夹具。 */
function sql(statement){return execFileSync('docker',['exec','-i','-e','PGOPTIONS=-c default_transaction_read_only=on',identity.project+'-database-1','psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}

/** uuid 将本次 HTTP 返回的 UUID 验证后转为只读 SQL 常量。 */
function uuid(value){assert.match(value,/^[a-f0-9-]{36}$/i);return "'"+value+"'";}

/** waitFor 等待 predicate 真正成立，最多一分钟；label 标识失败，不伪造清理终态。 */
async function waitFor(label,predicate){const deadline=Date.now()+60000;while(!predicate()){assert(Date.now()<deadline,label);await new Promise(resolve=>setTimeout(resolve,150));}}

/** upload 以真实 multipart 保存 data/name；extraFiles 可验证错误字段/多文件，expected 为协议状态。 */
async function upload(label,name,data,expected=201,token=adminToken,extraFiles=[]){const form=new FormData();if(name!==null)form.set('file',new Blob([data]),name);for(const [field,filename] of extraFiles)form.append(field,new Blob(['extra']),filename);return request(label,'POST','/api/admin/database-backups/upload',expected,form,token);}

const root='/api/admin/database-backups';const created=new Set();const keys=[];let before;const protocolEvidence=[];
/** captureBackups 用 worker 的只读文件句柄给初始目录逐个计算摘要，结果只供后置不变量核验。 */
function captureBackups(){return JSON.parse(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e',"const fs=require('fs'),c=require('crypto');console.log(JSON.stringify(fs.readdirSync('/data/backups').filter(n=>fs.statSync('/data/backups/'+n).isFile()).sort().map(n=>({name:n,filesize:fs.statSync('/data/backups/'+n).size,sha256:c.createHash('sha256').update(fs.readFileSync('/data/backups/'+n)).digest('hex')}))))"],{encoding:'utf8'}));}

try{
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 before=captureBackups();assert(!before.some(f=>f.name.includes(runID)));
 writeFileSync(resolve(output,'preexisting-backups.json'),JSON.stringify(before,null,2));
 const credentialsUser={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:'1970 backup reader',shouldChangePassword:false};
 const user=(await request('user-create','POST','/api/admin/users',201,credentialsUser,adminToken)).body;users.push(user);
 const userToken=(await request('user-login','POST','/api/auth/login',201,credentialsUser)).body.accessToken;
 const empty=(await request('list-before','GET',root,200,undefined,adminToken)).body;assert(Array.isArray(empty.backups));
 for(const file of empty.backups){const actual=before.find(f=>f.name===file.filename);assert(actual,'Listed file not found in independent snapshot');assert.equal(file.filesize,actual.filesize);}
 const original=Buffer.from('-- Synthetic 1970 contract backup. Never execute.\nSELECT 1970;\n');
 const names=[runID+'-A.sql',runID+'-a.sql',runID+'-2.sql',runID+'-10.sql',runID+'-zero.sql',runID+'-compressed.sql.gz'];
 const {gzipSync}=await import('node:zlib');const compressed=gzipSync(original);
 for(const [index,name]of names.entries()){created.add('uploaded-'+name);await upload('upload-'+index,name,index===4?Buffer.alloc(0):index===5?compressed:original);}
 const list=(await request('list-after-upload','GET',root,200,undefined,adminToken)).body;
 const own=list.backups.filter(x=>created.has(x.filename));assert.equal(own.length,names.length);for(const file of own){assert.deepEqual(Object.keys(file).sort(),['filename','filesize','timezone']);assert.equal(typeof file.timezone,'string');assert.equal(file.filesize,file.filename.includes('-zero.')?0:file.filename.endsWith('.gz')?compressed.length:original.length);}
 writeFileSync(resolve(output,'own-list.json'),JSON.stringify(own.map(x=>({...x,filename:x.filename.replace(runID,'<run>')})),null,2));
 for(const [index,name]of names.entries()){const expected=index===4?Buffer.alloc(0):index===5?compressed:original;const download=await request('download-'+index,'GET',root+'/uploaded-'+name,200,undefined,adminToken);assert.deepEqual(download.bytes,expected);assert.equal(download.headers.get('content-type'),name.endsWith('.gz')?'application/gzip':'application/sql');assert.equal(download.headers.get('cache-control'),'private, no-cache, no-transform');assert.equal(download.headers.get('content-disposition'),"inline; filename*=UTF-8''uploaded-"+name);}
 const filename='uploaded-'+names[0];const full=await request('download-validators','GET',root+'/'+filename,200,undefined,adminToken);assert(full.headers.get('etag'));assert(full.headers.get('last-modified'));
 const head=await request('download-head','HEAD',root+'/'+filename,200,undefined,adminToken);assert.equal(head.bytes.length,0);assert.equal(head.headers.get('content-length'),String(original.length));assert.equal(head.headers.get('content-type'),'application/sql');
 const range=await request('download-range','GET',root+'/'+filename,206,undefined,adminToken,{Range:'bytes=0-9'});assert.deepEqual(range.bytes,original.subarray(0,10));assert.equal(range.headers.get('content-range'),'bytes 0-9/'+original.length);
 await request('download-not-modified','GET',root+'/'+filename,304,undefined,adminToken,{'If-None-Match':full.headers.get('etag'),'Cache-Control':'max-age=0'});
 const ifRange=await request('download-if-range','GET',root+'/'+filename,206,undefined,adminToken,{Range:'bytes=0-9','If-Range':full.headers.get('etag')});assert.deepEqual(ifRange.bytes,original.subarray(0,10));
 await request('download-range-invalid','GET',root+'/'+filename,404,undefined,adminToken,{Range:'bytes=999999-'});
 const replacement=Buffer.from('-- Replacement 1970 only.\n');await upload('upload-overwrite',names[0],replacement);assert.deepEqual((await request('download-overwritten','GET',root+'/'+filename,200,undefined,adminToken)).bytes,replacement);
 await upload('upload-empty-form',null,null,500);
 await request('upload-json-without-file','POST',root+'/upload',500,{},adminToken);
 await upload('upload-wrong-field',null,null,400,adminToken,[['other',names[0]]]);
 await upload('upload-duplicate-file',names[0],original,400,adminToken,[['file',names[1]]]);
 assert.deepEqual((await request('download-duplicate-did-not-overwrite','GET',root+'/'+filename,200,undefined,adminToken)).bytes,replacement);
 for(const name of ['invalid.txt','invalid.SQL','bad name.sql','bad$.sql'])await upload('upload-invalid-'+records.length,name,original,400);
 for(const name of ['not-a-backup.txt',runID+'-missing.sql'])await request('download-missing-'+records.length,'GET',root+'/'+name,404,undefined,adminToken);
 await request('download-param-invalid','GET',root+'/bad%20name.sql',400,undefined,adminToken);
 await request('delete-invalid-all-or-nothing','DELETE',root,400,{backups:[filename,'../escape.sql']},adminToken);
 assert.deepEqual((await request('download-invalid-delete-preserved','GET',root+'/'+filename,200,undefined,adminToken)).bytes,replacement);
 await request('delete-empty','DELETE',root,200,{backups:[]},adminToken);
 for(const dto of [{},{backups:null},{backups:'x'},{backups:[1970]}])await request('delete-invalid-dto-'+records.length,'DELETE',root,400,dto,adminToken);
 await request('delete-missing','DELETE',root,200,{backups:[runID+'-missing.sql']},adminToken);
 for(const [method,path,body]of [['GET',root],['GET',root+'/'+filename],['DELETE',root,{backups:[]}]]){await request('anonymous-'+records.length,method,path,401,body);await request('ordinary-user-'+records.length,method,path,403,body,userToken);}
 await upload('upload-ordinary-user',names[0],original,403,userToken);
 for(const permission of ['maintenance','backup.download','backup.upload','backup.delete','user.read']){
 const key=(await request('key-create-'+permission,'POST','/api/api-keys',201,{name:runID,permissions:[permission]},adminToken)).body;keys.push(key);
 const h={'x-api-key':key.secret};await request('key-list-'+permission,'GET',root,permission==='maintenance'?200:403,undefined,undefined,h);
 await request('key-download-'+permission,'GET',root+'/'+filename,permission==='backup.download'?200:403,undefined,undefined,h);
 await request('key-delete-'+permission,'DELETE',root,permission==='backup.delete'?200:403,{backups:[]},undefined,h);
 const form=new FormData();form.set('file',new Blob([replacement]),names[0]);await request('key-upload-'+permission,'POST',root+'/upload',permission==='backup.upload'?201:403,form,undefined,h);
 }
 // 文件操作没有执行备份内 SQL，已有账号和服务元数据应保持可读；实际目录字节独立核对。
 const captured=captureBackups();for(const name of created)assert(captured.some(x=>x.name===name));
 protocolEvidence.push({routes:4,httpOnlyFileWrites:true,syntheticSQLNeverExecuted:true,gzipAndEmptyBytes:true,overwrite:true,rangeAnd304:true,atomicNameValidationBeforeDelete:true,adminAndExactScopes:true,originalBackupsPreserved:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{
 if(adminToken){const live=(await request('cleanup-list','GET',root,200,undefined,adminToken)).body;const exact=live.backups.filter(x=>created.has(x.filename)).map(x=>x.filename);if(exact.length)await request('cleanup-backups','DELETE',root,200,{backups:exact},adminToken);
 for(const key of keys)await request('cleanup-key','DELETE','/api/api-keys/'+key.id,204,undefined,adminToken);
 for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor('User cleanup timed out',()=>sql('SELECT count(*) FROM "user" WHERE id='+uuid(user.id)+';')==='0');}
 }
 if(before)assert.deepEqual(captureBackups(),before);if(users.length){const ids=users.map(u=>uuid(u.id)).join(',');assert.equal(sql('SELECT count(*) FROM asset WHERE "ownerId" IN ('+ids+');'),'0');assert.equal(sql('SELECT count(*) FROM api_key WHERE "userId" IN ('+ids+');'),'0');}
 if(keys.length)assert.equal(sql('SELECT count(*) FROM api_key WHERE id IN ('+keys.map(k=>uuid(k.id)).join(',')+');'),'0');
 cleanup={remainingCreatedBackups:0,remainingUsers:0,remainingAssets:0,remainingKeys:0,preexistingBackupBytesUnchanged:true};
 }catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 const summary={kind:'database_backup_files_http_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(x=>x.result==='passed').length,failed:records.filter(x=>x.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Four original backup file APIs only. Maintenance/start-restore, execution of database restores, mixed routine/upload sorting, fault/concurrency and clients remain open.',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}

