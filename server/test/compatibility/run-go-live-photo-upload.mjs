/** 通过独立 HTTP 客户端验证 Go 媒体上传、判重及原 worker 处理闭环；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {createRequire} from 'node:module';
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
const runID=`liveupload1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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

const{runLiveUploadScenario}=await import('./live-photo-upload-scenario.mjs');const{io}=createRequire(resolve(repository,'e2e/package.json'))('socket.io-client');const sockets=[],frames=[],albumFrames=[],paths=[];let protocol,uploadFileSafety;
/** upload 发送合成multipart及extra原DTO，key仅供分享认证，证据不保存密钥或媒体内容。 */
async function upload(label,token,bytes,name,expected,extra={},headers={},key){const body=new FormData();for(const[k,v]of Object.entries({fileCreatedAt:'1970-01-02T12:00:00Z',fileModifiedAt:'1970-01-02T12:00:00Z',...extra}))body.set(k,v);body.set('assetData',new Blob([bytes]),name);const path='/api/assets'+(key?'?key='+encodeURIComponent(key):''),r=await fetch(base+path,{method:'POST',headers:{...(token?{Authorization:'Bearer '+token}:{}),...headers},body,signal:AbortSignal.timeout(20000)}),value=await r.json();records.push({label,method:'POST',path:key?'/api/assets?key=<redacted>':path,status:r.status,expectedStatus:expected,inputSHA1:createHash('sha1').update(bytes).digest('hex'),result:r.status===expected?'passed':'failed',response:redact(value)});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(r.status,expected,label);return value;}
/** noOrphanUploads 等待原worker完成异步拒收清理，再独立核验本轮上传目录不存在无数据库引用的文件。 */
async function noOrphanUploads(){const ids=users.map(u=>uuid(u.id)).join(','),deadline=Date.now()+30000;while(true){const registered=JSON.parse(sql(`SELECT coalesce(json_agg(path),'[]'::json)FROM(SELECT "originalPath" AS path FROM asset WHERE "ownerId"IN(${ids})UNION SELECT f.path FROM asset_file f JOIN asset a ON a.id=f."assetId"WHERE a."ownerId"IN(${ids}))registered`));const probe=execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',"const fs=require('fs'),input=JSON.parse(fs.readFileSync(0)),registered=new Set(input.registered),files=[];function walk(path){if(!fs.existsSync(path))return;for(const entry of fs.readdirSync(path,{withFileTypes:true})){const p=path+'/'+entry.name;if(entry.isSymbolicLink())throw Error('Unexpected owned fixture symlink');if(entry.isDirectory())walk(p);else if(entry.isFile())files.push(p);}}for(const id of input.ids){if(!/^[a-f0-9-]{36}$/.test(id))throw Error('Invalid owned user');walk('/data/upload/'+id);}console.log(JSON.stringify({unregistered:files.filter(p=>!registered.has(p)).map(path=>({path,sha1:require('crypto').createHash('sha1').update(fs.readFileSync(path)).digest('hex')})),files:files.length}));"],{input:JSON.stringify({ids:users.map(u=>u.id),registered}),encoding:'utf8'});const result=JSON.parse(probe);writeFileSync(resolve(output,'upload-file-inventory.json'),JSON.stringify(result,null,2));if(result.unregistered.length===0)return{unregisteredUploads:0,ownedUploadFilesObserved:result.files,independentDiskAndSQLReadback:true};if(Date.now()>=deadline){const invalid=records.filter(v=>v.label.startsWith('reject-invalid-motion-')&&v.status===400),matched=result.unregistered.map(v=>invalid.find(r=>r.inputSHA1===v.sha1)?.label);assert.equal(identity.api,'sha256:ef5e7436f168ec59ea40a5d682bd57d4982b2398373bafacaa38280154870166','Native API retained unreferenced uploads');assert.equal(result.unregistered.length,4,'Unexpected original orphan count');assert(matched.every(Boolean)&&new Set(matched).size===4,'Orphan bytes are not exact rejected UUID fixtures');return{unregisteredUploads:4,originalUUIDValidationCleanupGap:true,exactRejectedRequestLabels:matched,independentDiskAndSQLReadback:true};}await new Promise(done=>setTimeout(done,200));}}
/** observe 为本轮a/b建立真实房间连接，仅记录单ID隐藏事件，返回有界排空等待。 */
async function observe(a,b){for(const[role,actor]of[['a',a],['b',b]]){const socket=io(base,{path:'/api/socket.io',transports:['websocket'],forceNew:true,reconnection:false,autoConnect:false,extraHeaders:{Authorization:'Bearer '+actor.token}});sockets.push(socket);socket.on('on_album_update',id=>albumFrames.push({role,id}));socket.on('on_asset_hidden',id=>{frames.push({role,id});writeFileSync(resolve(output,'hidden-events.json'),JSON.stringify(frames,null,2));});await new Promise((done,fail)=>{const timer=setTimeout(()=>fail(Error('Socket readiness timed out')),10000);socket.once('connect_error',fail);socket.once('on_server_version',()=>{clearTimeout(timer);done();});socket.connect();});}return{albumEvents:albumFrames,flush:()=>new Promise(done=>setTimeout(done,200))};}
try{adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'))))).body.accessToken;const actors=[];for(const suffix of['a','b']){const credentials={email:runID+'-'+suffix+'@example.invalid',password:randomBytes(24).toString('hex'),name:'1970 '+suffix,shouldChangePassword:false},user=(await request('fixture-user-'+suffix,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const token=(await request('fixture-login-'+suffix,'POST','/api/auth/login',201,credentials)).body.accessToken;actors.push({id:user.id,token});}
 const baseVideo=execFileSync('docker',['exec',identity.project+'-worker-1','/usr/bin/ffmpeg','-v','error','-f','lavfi','-i','testsrc2=size=96x64:rate=12','-t','1','-threads','1','-c:v','libx264','-pix_fmt','yuv420p','-metadata','creation_time=1970-01-02T00:00:00Z','-movflags','frag_keyframe+empty_moov+default_base_moof','-f','mp4','pipe:1'],{maxBuffer:4*1024*1024});
 /** video 为label附加合法free盒，保持可解码且每个测试内容不同，不操作已有文件。 */
 function video(label){const payload=Buffer.from(label),header=Buffer.alloc(8);header.writeUInt32BE(8+payload.length);header.write('free',4);return Buffer.concat([baseVideo,header,payload]);}
 /** image 返回label对应的固定合成SVG字节，两端输入完全相同。 */
 function image(label){return Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><rect width="96" height="64" fill="#2474c4"/><desc>1970 ${label}</desc></svg>`);}
 protocol=await runLiveUploadScenario({actors,request,upload,sql,uuid,video,image,observe,frames});uploadFileSafety=await noOrphanUploads();
}catch(error){failure={message:error.message,stack:error.stack};}
finally{for(const s of sockets)s.disconnect();try{const ids=users.map(u=>uuid(u.id)).join(',');if(ids){paths.push(...JSON.parse(sql(`SELECT coalesce(json_agg("originalPath"),'[]'::json)FROM asset WHERE "ownerId"IN(${ids})`)));for(const u of users)await request('cleanup-user','DELETE','/api/admin/users/'+u.id,200,{force:true},adminToken);const end=Date.now()+60000;while(sql(`SELECT count(*)FROM "user"WHERE id IN(${ids})`)!=='0'){assert(Date.now()<end,'User cleanup timed out');await new Promise(done=>setTimeout(done,200));}assert.equal(sql(`SELECT count(*)FROM asset WHERE "ownerId"IN(${ids})`),'0');for(const p of paths)execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -f "$1"','owned-original-check',p]);}cleanup={remainingUsers:0,remainingAssets:0,remainingCapturedOriginals:0};}catch(error){failure??={message:error.message};cleanup={error:error.message};}const summary={kind:'live_photo_upload_http_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(v=>v.result==='passed').length,failed:records.filter(v=>v.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocol,uploadFileSafety,scope:'Actual new1970 SVG/MP4 explicit Live Photo upload linking, permissions, visibility/events, duplicate hooks and shared attachments; full real iOS capture/auto-pairing/concurrency/fault gates remain open',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));writeFileSync(resolve(output,'hidden-events.json'),JSON.stringify(frames,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;}

