/** 通过独立 HTTP 客户端验证真实头像上传、原生转换、持久引用及输入/旧文件清理；只接受归属明确的隔离栈。 */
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
const runID=`profileupload1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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


const goldenRoot=resolve(process.argv[3]??'');assert(process.argv[3]?.startsWith('/'),'Absolute synthetic golden directory required');const reference=JSON.parse(readFileSync(resolve(goldenRoot,'reference-manifest.json')));assert.equal(reference.kind,'original_profile_converter_artifacts');const images=[];const keys=[];const proofs=[];

/** upload 将 inputName 的已登记合成文件发给 actor，fields 控制原顺序；expected 仅检查真实协议状态，凭据留在内存。 */
async function upload(label,actor,inputName,filename,status,fields=[],fieldName='file',extraFile=false){const bytes=readFileSync(resolve(goldenRoot,'inputs',inputName));assert.equal(createHash('sha256').update(bytes).digest('hex'),reference.inputs.find(x=>x.name===inputName).sha256);const form=new FormData();for(const[k,v]of fields)form.append(k,v);form.append(fieldName,new Blob([bytes]),filename);if(extraFile)form.append(fieldName,new Blob([bytes]),filename);const response=await fetch(base+'/api/users/profile-image',{method:'POST',headers:{...(actor.accessToken?{Authorization:'Bearer '+actor.accessToken}:{}),...(actor.apiKey?{'x-api-key':actor.apiKey}:{})},body:form,signal:AbortSignal.timeout(60000)}),value=await response.json();records.push({label,method:'POST',status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',response:redact(value)});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));if(response.status===201&&value.profileImagePath)images.push(value.profileImagePath);assert.equal(response.status,status,label);return value;}

/** settled 在 actor 自有目录等待 FileDelete 只留下 expectedPath，避免把接受上传或入队误判成已完成清理。 */
async function settled(actor,expectedPath){const directory='/data/profile/'+actor.id,deadline=Date.now()+60000;while(true){const paths=JSON.parse(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','const fs=require("fs"),path=require("path"),p=process.argv[1];process.stdout.write(JSON.stringify(fs.existsSync(p)?fs.readdirSync(p).map(n=>path.join(p,n)):[]));',directory],{encoding:'utf8'}));if(paths.length===(expectedPath?1:0)&&(!expectedPath||paths[0]===expectedPath))return;assert(Date.now()<deadline,'Owned profile input/old-file cleanup did not settle');await new Promise(resolve=>setTimeout(resolve,200));}}

/** verifyImage 从 HTTP 和独立 worker 磁盘双向核对实际结果，inputName 选择原 MediaRepository 的已冻结同配置工件。 */
async function verifyImage(label,actor,body,inputName){assert.equal(body.userId,actor.id);assert(body.profileImagePath.startsWith('/data/profile/'+actor.id+'/'));assert.match(body.profileImagePath.split('/').at(-1),/^[a-f0-9-]{36}\.webp$/);const changed=Date.parse(body.profileChangedAt);assert(Number.isFinite(changed)&&Math.abs(changed-Date.now())<60000);assert.equal(sql('SELECT "profileImagePath" FROM "user" WHERE id='+uuid(actor.id)+';'),body.profileImagePath);const expected=reference.cases.find(c=>c.input===inputName&&c.colorspace==='p3'&&c.format==='webp'&&c.quality===80&&c.size===250&&!c.progressive).reference;const response=await fetch(base+'/api/users/'+actor.id+'/profile-image',{headers:{Authorization:'Bearer '+actor.accessToken},signal:AbortSignal.timeout(10000)}),bytes=Buffer.from(await response.arrayBuffer());assert.equal(response.status,200);assert.equal(response.headers.get('content-type'),'image/webp');assert.equal(createHash('sha256').update(bytes).digest('hex'),expected.sha256);const disk=JSON.parse(execFileSync('docker',['exec','-w','/usr/src/app/server',identity.project+'-worker-1','node','-e','const fs=require("fs"),sharp=require("sharp"),crypto=require("crypto"),p=process.argv[1],b=fs.readFileSync(p);sharp(b).metadata().then(m=>process.stdout.write(JSON.stringify({sha256:crypto.createHash("sha256").update(b).digest("hex"),size:b.length,format:m.format,width:m.width,height:m.height,icc:m.icc?crypto.createHash("sha256").update(m.icc).digest("hex"):null})));',body.profileImagePath],{encoding:'utf8'}));assert.equal(disk.sha256,expected.sha256);assert.equal(disk.size,expected.bytes);assert.equal(disk.icc,expected.iccSHA256);assert.equal(disk.width,expected.width);assert.equal(disk.height,expected.height);proofs.push({label,userID:actor.id,path:body.profileImagePath,verified:true,...disk});writeFileSync(resolve(output,'files.json'),JSON.stringify(proofs,null,2));await settled(actor,body.profileImagePath);assert.equal(sql('SELECT count(*) FROM asset WHERE "ownerId"='+uuid(actor.id)+';'),'0');assert.equal(sql('SELECT "quotaUsageInBytes" FROM "user" WHERE id='+uuid(actor.id)+';'),'0');}

try{
 const credentials=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,credentials)).body.accessToken;const actors=[];for(const suffix of['a','b']){const credentials={email:runID+'-'+suffix+'@example.invalid',password:randomBytes(20).toString('hex'),name:suffix,avatarColor:'blue',quotaSizeInBytes:0,shouldChangePassword:false};const user=(await request('user-create-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);actors.push({...((await request('user-login-'+suffix,'POST','/api/auth/login',201,credentials)).body),id:user.id});}const[a,b]=actors;
 await request('upload-missing-json','POST','/api/users/profile-image',500,{},a.accessToken);await request('upload-missing-no-body','POST','/api/users/profile-image',500,undefined,a.accessToken);
 let current=await upload('upload-first',a,'wide.png','avatar.png',201);await verifyImage('upload-first',a,current,'wide.png');const old=current.profileImagePath;
 await upload('upload-unsupported',a,'wide.png','blocked.txt',400);assert.equal(sql('SELECT "profileImagePath" FROM "user" WHERE id='+uuid(a.id)+';'),old);
 await upload('upload-unsupported-override',a,'wide.png','avatar.png',400,[['filename','blocked.txt']]);await upload('upload-unexpected-field',a,'wide.png','avatar.png',400,[],'assetData');
 current=await upload('upload-filename-override',a,'wide.png','ignored.bin',201,[['filename','avatar.png']]);await verifyImage('upload-filename-override',a,current,'wide.png');
 current=await upload('upload-transparent',a,'alpha.png','avatar.png',201);await verifyImage('upload-transparent',a,current,'alpha.png');current=await upload('upload-orientation',a,'rotated.jpeg','avatar.jpeg',201);await verifyImage('upload-orientation',a,current,'rotated.jpeg');
 const beforeDuplicate=current.profileImagePath;await upload('upload-duplicate-file-field',a,'wide.png','avatar.png',400,[],'file',true);await settled(a,beforeDuplicate);assert.equal(sql('SELECT "profileImagePath" FROM "user" WHERE id='+uuid(a.id)+';'),beforeDuplicate);
 for(const permission of['asset.upload','userProfileImage.update']){const key=(await request('key-create-'+permission,'POST','/api/api-keys',201,{name:runID,permissions:[permission]},b.accessToken)).body;keys.push({id:key.id,token:b.accessToken});const result=await upload('upload-key-'+permission,{apiKey:key.secret},'small.png','avatar.png',permission==='userProfileImage.update'?201:403);if(permission==='userProfileImage.update')await verifyImage('upload-key-userProfileImage.update',b,result,'small.png');}
 await upload('upload-anonymous',{},'small.png','avatar.png',401);
 for(const actor of[a,b]){await request('cleanup-avatar','DELETE','/api/users/profile-image',204,undefined,actor.accessToken);await settled(actor,null);}
}catch(error){failure={message:error.message};}
finally{
 try{if(failure)throw Error('Validation failed; owned upload fixtures retained for reconciliation');for(const key of keys)await request('cleanup-key','DELETE','/api/api-keys/'+key.id,204,undefined,key.token);for(const user of users)await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);if(users.length){const ids=users.map(u=>uuid(u.id)).join(','),deadline=Date.now()+60000;while(sql('SELECT count(*) FROM "user" WHERE id IN('+ids+');')!=='0'){assert(Date.now()<deadline,'Upload fixture user cleanup timed out');await new Promise(resolve=>setTimeout(resolve,200));}assert.equal(sql('SELECT count(*) FROM asset WHERE "ownerId" IN('+ids+');'),'0');}for(const path of images)assert.equal(execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','process.stdout.write(require("fs").existsSync(process.argv[1])?"present":"absent")',path],{encoding:'utf8'}),'absent');cleanup={remainingUsers:0,remainingAssets:0,remainingCapturedProfileFiles:0};}catch(error){cleanup={error:error.message};}
 const summary={kind:'profile_image_http_upload_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result!=='passed').length,assertionsPassed:!failure&&!cleanup.error,failure,cleanup,evidence:output,imagesIndependentlyVerified:proofs.length,scope:'Actual HTTP upload -> original profile configuration -> encoded file -> persisted user reference -> HTTP bytes -> original FileDelete; complete format/config/error/concurrency/fault corpus remains open'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(!summary.assertionsPassed)process.exitCode=1;
}
