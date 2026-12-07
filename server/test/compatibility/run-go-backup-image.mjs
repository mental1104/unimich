/** 通过独立 HTTP 客户端验证 Go 媒体上传、判重及原 worker 处理闭环；只接受归属明确的隔离栈。 */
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
const runID=`backupimage1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

const fixtureFile=resolve(repository,'server/go-api/internal/domain/testdata/backup-image.json'),fixture=JSON.parse(readFileSync(fixtureFile)),assets=[],paths=[],checks=[],ownedSnapshots=[];assert.equal(fixture.workerImage,identity.worker);
/** upload 将本轮无隐私bytes以1970年时间上传，返回真实资产ID，不直接插入媒体资产。 */
async function upload(label,token,bytes,name){const body=new FormData();body.set('assetData',new Blob([bytes]),name);body.set('fileCreatedAt','1970-01-02T12:00:00Z');body.set('fileModifiedAt','1970-01-02T12:00:00Z');const r=await fetch(base+'/api/assets',{method:'POST',headers:{Authorization:'Bearer '+token},body,signal:AbortSignal.timeout(20000)}),value=await r.json();records.push({label,method:'POST',path:'/api/assets',status:r.status,expectedStatus:201,result:r.status===201?'passed':'failed',response:value});assert.equal(r.status,201);assert(value.id);assets.push(value.id);return value.id;}
/** ready 等待本轮上传真实worker完成元数据，返回实际路径；失败不伪造任务成功。 */
async function ready(id){const end=Date.now()+60000;while(true){const value=JSON.parse(sql(`SELECT json_build_object('path',a."originalPath",'state',t.status)FROM asset a LEFT JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction'WHERE a.id=${uuid(id)}`));assert.notEqual(value.state,'failed');if(value.state==='completed'){paths.push(value.path);return value.path;}assert(Date.now()<end,'Owned image metadata timed out');await new Promise(r=>setTimeout(r,200));}}
/** rewrite 仅改写本轮HTTP上传路径之一的合成源字节，恢复测试不使用该入口。 */
function rewrite(path,bytes,create=false){assert(paths.includes(path));assert(path.startsWith('/data/upload/'+users[0].id+'/'));assert(!path.includes("'"));execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',`const fs=require('fs');const p=process.argv[1];if(!p.startsWith('/data/upload/'))throw Error('Owned upload path required');fs.writeFileSync(p,fs.readFileSync(0),{flag:process.argv[2]==='create'?'wx':'w'});`,path,create?'create':'replace'],{input:bytes});}
/** assertSource 从独立worker只读回读本轮路径摘要，确认下载/恢复没有改写共用源文件。 */
function assertSource(path,bytes){assert(paths.includes(path));const actual=execFileSync('docker',['exec',identity.project+'-worker-1','node','-e',"const fs=require('fs'),crypto=require('crypto');console.log(crypto.createHash('sha1').update(fs.readFileSync(process.argv[1])).digest('hex'))",path],{encoding:'utf8'}).trim();assert.equal(actual,createHash('sha1').update(bytes).digest('hex'),'Shared original was modified');}
/** download 读取原片/Range/HEAD并核对实际字节，额外headers仅用于协议测试。 */
async function download(label,id,token,expectedBytes,status=200,headers={},method='GET',query=''){const path='/api/assets/'+id+'/original'+query,r=await fetch(base+path,{method,headers:{...(token?{Authorization:'Bearer '+token}:{}),...headers},signal:AbortSignal.timeout(20000)}),bytes=Buffer.from(await r.arrayBuffer());records.push({label,method,path:path.replace(/([?&]key=)[^&]+/g,'$1<redacted>'),status:r.status,expectedStatus:status,result:r.status===status?'passed':'failed',bytes:bytes.length,sha256:createHash('sha256').update(bytes).digest('hex'),headers:Object.fromEntries(['content-type','content-length','content-range','content-disposition','cache-control'].map(k=>[k,r.headers.get(k)])),response:r.headers.get('content-type')?.includes('application/json')?JSON.parse(bytes):undefined});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(r.status,status,label);if(expectedBytes)assert.deepEqual(bytes,expectedBytes,label);return r.headers;}
/** archive 核对真实ZIP条目名及字节；不比较随机临时文件时间或ZIP封装摘要。 */
async function archive(label,ids,token,expected,status=200,options={},key){const path='/api/download/archive'+(key?'?key='+encodeURIComponent(key):''),r=await fetch(base+path,{method:'POST',headers:{...(token?{Authorization:'Bearer '+token}:{}),'content-type':'application/json'},body:JSON.stringify({assetIds:ids,...options}),signal:AbortSignal.timeout(20000)}),bytes=Buffer.from(await r.arrayBuffer());records.push({label,method:'POST',path:path.replace(/([?&]key=)[^&]+/g,'$1<redacted>'),status:r.status,expectedStatus:status,result:r.status===status?'passed':'failed',response:status!==200?JSON.parse(bytes):undefined});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(r.status,status,label);if(status!==200)return;const tail=bytes.lastIndexOf(Buffer.from([0x50,0x4b,5,6]));assert(tail>=0);const count=bytes.readUInt16LE(tail+10);assert.equal(count,expected.length);let pos=bytes.readUInt32LE(tail+16);for(let i=0;i<count;i++){assert.equal(bytes.readUInt32LE(pos),0x02014b50);assert.equal(bytes.readUInt16LE(pos+10),0);const nameSize=bytes.readUInt16LE(pos+28),name=bytes.subarray(pos+46,pos+46+nameSize).toString(),local=bytes.readUInt32LE(pos+42),start=local+30+bytes.readUInt16LE(local+26)+bytes.readUInt16LE(local+28),size=bytes.readUInt32LE(pos+24);assert.equal(name,expected[i].name);assert.deepEqual(bytes.subarray(start,start+size),expected[i].bytes);pos+=46+nameSize+bytes.readUInt16LE(pos+30)+bytes.readUInt16LE(pos+32);}checks.push({label,entries:count,exactOriginalBytes:true});}
try{
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json')));adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;
 const userInput={email:runID+'@example.invalid',password:randomBytes(24).toString('hex'),name:'1970 backup recovery',shouldChangePassword:false};const user=(await request('fixture-user-create','POST','/api/admin/users',201,userInput,adminToken)).body;users.push(user);const token=(await request('fixture-user-login','POST','/api/auth/login',201,userInput)).body.accessToken;
 const strangerInput={email:runID+'-stranger@example.invalid',password:randomBytes(24).toString('hex'),name:'1970 stranger',shouldChangePassword:false};const stranger=(await request('fixture-stranger-create','POST','/api/admin/users',201,strangerInput,adminToken)).body;users.push(stranger);const strangerToken=(await request('fixture-stranger-login','POST','/api/auth/login',201,strangerInput)).body.accessToken;
 const versions=[];
 for(const f of fixture.http){const source=Buffer.from(f.source,'base64'),phone=Buffer.from(f.phone,'base64'),recipe=Buffer.from(f.recipe,'base64');const sourceID=await upload('upload-source-'+f.format,token,source,'1970-source.'+f.format),versionID=await upload('upload-phone-'+f.format,token,phone,'1970-phone.'+f.format);const sourcePath=await ready(sourceID),phonePath=await ready(versionID);const sourceSHA=createHash('sha1').update(source).digest('hex'),phoneSHA=createHash('sha1').update(phone).digest('hex');
  // 仅新资产建立原版引用状态，保留原校验触发器，不通过业务API创建尚无公开入口的历史引用。
  sql(`UPDATE asset SET "contentChecksum"=decode('${sourceSHA}','hex')WHERE id=${uuid(sourceID)}AND "ownerId"=${uuid(user.id)};UPDATE asset SET "backupSourceId"=${uuid(sourceID)},"backupMetadata"=decode('${recipe.toString('hex')}','hex'),"backupChecksum"=decode('${phoneSHA}','hex'),"contentChecksum"=decode('${sourceSHA}','hex'),"backupOriginalPath"="originalPath","originalPath"=(SELECT "originalPath" FROM asset WHERE id=${uuid(sourceID)})WHERE id=${uuid(versionID)}AND "ownerId"=${uuid(user.id)};`);
  assert.equal(sql(`SELECT "isOffline"FROM asset WHERE id=${uuid(versionID)}`),'f');
  const h=await download(f.format+'-original',versionID,token,phone);assert.equal(h.get('content-type'),f.format==='jpg'?'image/jpeg':'image/'+f.format);assert.equal(Number(h.get('content-length')),phone.length);assert(h.get('content-disposition').includes('1970-phone.'+f.format));
  await download(f.format+'-range',versionID,token,phone.subarray(5,24),206,{Range:'bytes=5-23'});await download(f.format+'-head',versionID,token,Buffer.alloc(0),200,{},'HEAD');await download(f.format+'-stranger',versionID,strangerToken,undefined,404);
  assertSource(sourcePath,source);rewrite(sourcePath,Buffer.from(f.rewritten,'base64'));await download(f.format+'-rewritten-metadata',versionID,token,phone);assertSource(sourcePath,Buffer.from(f.rewritten,'base64'));rewrite(sourcePath,source);
  await archive(f.format+'-zip',[versionID,versionID],token,[{name:'1970-phone.'+f.format,bytes:phone},{name:'1970-phone+1.'+f.format,bytes:phone}]);
  const changed=Buffer.from(fixture.cases.find(c=>c.label===f.format+'-changed').source,'base64');rewrite(sourcePath,changed);await download(f.format+'-changed-source',versionID,token,undefined,404);await archive(f.format+'-zip-changed-source',[versionID],token,[],500);rewrite(sourcePath,source);
  assertSource(sourcePath,source);const snapshotPath=sourcePath+'.'+runID+'.snapshot';paths.push(snapshotPath);rewrite(snapshotPath,source,true);ownedSnapshots.push({sourceID,sourceSHA,path:snapshotPath});sql(`INSERT INTO fork_iphone_source_snapshot("sourceId",checksum,path,signature)VALUES(${uuid(sourceID)},decode('${sourceSHA}','hex'),'${snapshotPath}','synthetic-1970')`);rewrite(sourcePath,changed);await download(f.format+'-pinned-snapshot',versionID,token,phone);await archive(f.format+'-snapshot-zip',[versionID],token,[{name:'1970-phone.'+f.format,bytes:phone}]);assertSource(sourcePath,changed);assertSource(snapshotPath,source);rewrite(sourcePath,source);sql(`DELETE FROM fork_iphone_source_snapshot WHERE "sourceId"=${uuid(sourceID)}AND checksum=decode('${sourceSHA}','hex')`);execFileSync('docker',['exec',identity.project+'-worker-1','node','-e',"require('fs').unlinkSync(process.argv[1])",snapshotPath]);
  const link=(await request(f.format+'-share-create','POST','/api/shared-links',201,{type:'INDIVIDUAL',assetIds:[versionID],allowDownload:true},token)).body;await download(f.format+'-share-original',versionID,undefined,phone,200,{},'GET','?key='+encodeURIComponent(link.key)+'&edited=false');await archive(f.format+'-share-zip',[versionID],undefined,[{name:'1970-phone.'+f.format,bytes:phone}],200,{edited:false},link.key);
  const editID=randomUUID();sql(`INSERT INTO asset_file(id,"assetId",type,path,"isEdited")VALUES(${uuid(editID)},${uuid(versionID)},'fullsize','${sourcePath}',true)`);await download(f.format+'-edited-original',versionID,token,source,200,{},'GET','?edited=true');await archive(f.format+'-edited-zip',[versionID],token,[{name:'1970-phone.'+f.format,bytes:source}],200,{edited:true});await download(f.format+'-share-prefers-edited',versionID,undefined,source,200,{},'GET','?key='+encodeURIComponent(link.key)+'&edited=false');await archive(f.format+'-share-prefers-edited-zip',[versionID],undefined,[{name:'1970-phone.'+f.format,bytes:source}],200,{edited:false},link.key);sql(`DELETE FROM asset_file WHERE id=${uuid(editID)}AND "assetId"=${uuid(versionID)}`);await request(f.format+'-share-delete','DELETE','/api/shared-links/'+link.id,204,undefined,token);
  const broken=fixture.cases.find(c=>c.label===f.format+'-checksum');sql(`UPDATE asset SET "backupMetadata"=decode('${Buffer.from(broken.recipe,'base64').toString('hex')}','hex')WHERE id=${uuid(versionID)}AND "ownerId"=${uuid(user.id)}`);await download(f.format+'-bad-checksum',versionID,token,undefined,404);await archive(f.format+'-zip-bad-checksum',[versionID],token,[],500);sql(`UPDATE asset SET "backupMetadata"=decode('${recipe.toString('hex')}','hex')WHERE id=${uuid(versionID)}AND "ownerId"=${uuid(user.id)}`);
  assertSource(sourcePath,source);versions.push({id:versionID,phone,name:'1970-phone.'+f.format});checks.push({format:f.format,phoneSHA1:phoneSHA,sourcePath,sourceSHA1:sourceSHA,phonePath,independentSourceDigestPreserved:true});
 }
 await archive('all-formats-zip',versions.map(v=>v.id),token,versions.map(v=>({name:v.name,bytes:v.phone})));
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{for(const snapshot of ownedSnapshots){assert(paths.includes(snapshot.path));sql(`DELETE FROM fork_iphone_source_snapshot WHERE \"sourceId\"=${uuid(snapshot.sourceID)}AND checksum=decode('${snapshot.sourceSHA}','hex')AND path='${snapshot.path}'`);execFileSync('docker',['exec',identity.project+'-worker-1','node','-e',"const fs=require('fs');if(fs.existsSync(process.argv[1]))fs.unlinkSync(process.argv[1])",snapshot.path]);}for(const u of users)await request('cleanup-user','DELETE','/api/admin/users/'+u.id,200,{force:true},adminToken);const end=Date.now()+60000;const ids=users.map(u=>uuid(u.id)).join(',');if(ids){while(sql(`SELECT count(*)FROM "user"WHERE id IN(${ids})`)!=='0'){assert(Date.now()<end,'Owned user cleanup timed out');await new Promise(r=>setTimeout(r,200));}assert.equal(sql(`SELECT count(*)FROM asset WHERE "ownerId"IN(${ids})`),'0');for(const path of paths)execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -f "$1"','owned-file-check',path]);}cleanup={remainingUsers:0,remainingAssets:0,remainingCapturedOriginals:0};}catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'backup_image_original_and_zip_http_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(v=>v.result==='passed').length,failed:records.filter(v=>v.result==='failed').length,assertionsPassed:!failure,failure,cleanup,checks,scope:'Synthetic new1970 JPEG/PNG/HEIC backup references: full original/Range/HEAD, metadata rewrite, ZIP duplicate names, checksum rejection, stranger denial; edited priority, pinned snapshots, shared originals/ZIP covered; broader corruption/format/permission/cancellation variants remain open',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}


