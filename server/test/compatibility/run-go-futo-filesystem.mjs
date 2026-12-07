/** 验证真实 FUTO 文件浏览、符号链接和原片无写入；只接受归属明确的隔离栈。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve,posix} from 'node:path';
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
let base=`http://${network.IPAddress}:2283`;
const runID=`futofiles1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const output=resolve(state,'runs',runID);mkdirSync(output,{recursive:true});chmodSync(output,0o700);
const records=[];const users=[];let failure;let cleanup;let adminToken;

/** redact 递归隐藏 value 中的会话和密钥字符串，保留正文结构供独立评审；布尔密码状态保留。 */
function redact(value){if(Array.isArray(value))return value.map(redact);if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,typeof item==='string'&&/password|secret|token|key$/i.test(key)?'<redacted>':redact(item)]));return value;}

/** 对 method/path 发起实际请求并严格核对 status；body 为协议 DTO，token 为本次内存会话。
 * 返回解析正文和响应头；只保存状态、标签与正文摘要，不把登录或密钥凭据写入证据。
 */
async function request(label,method,path,status,body,token,headers={}){
 const h={...headers};if(token)h.Authorization=`Bearer ${token}`;if(body!==undefined)h['content-type']='application/json';
 const response=await fetch(base+path,{method,headers:h,body:body===undefined?undefined:JSON.stringify(body),redirect:'manual',signal:AbortSignal.timeout(30000)});
 const bytes=Buffer.from(await response.arrayBuffer());const value=bytes.length?(response.headers.get("content-type")?.includes("json")?JSON.parse(bytes.toString()):bytes.toString()):null;
 records.push({label,method,path:path.replace(/([?&](?:key|sessionKey|apiKey)=)[^&]*/g,'$1<redacted>'),status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',bytes:bytes.length,response:redact(value)});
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
const path='/api/futo-backups/fs',root='/data/'+runID,keys=[],observations=[];let owned=false;
/** files 在所属原 worker 中操作仅本轮目录，stdin 为固定脚本，不接收任意外部路径。 */
function files(script){return JSON.parse(execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e',script,root],{encoding:'utf8'}));}
/** waitFor 用独立 SQL 终态确认原 worker 已删除本轮用户。 */
async function waitFor(read,check,label){const end=Date.now()+30000;while(Date.now()<end){if(check(read()))return;await new Promise(r=>setTimeout(r,50));}throw Error(label+' timed out');}
/** listing 经实际 GET 核对目录投影；省略参数和 path[] 不参与根目录内容跨镜像比较。 */
async function listing(label,value,expected=200,token=adminToken,extraQuery=''){
 const uri=path+(value===undefined?'':'?path='+encodeURIComponent(value))+extraQuery,result=(await request(label,'GET',uri,expected,undefined,token)).body;
 if(expected===200){assert.equal(result.path,value??'/');assert.equal(result.parent,posix.dirname(value??'/'));assert(Array.isArray(result.items));for(const item of result.items){assert.equal(typeof item.path,'string');assert(item.path.startsWith('/'));assert.equal(typeof item.isDirectory,'boolean');assert.deepEqual(Object.keys(item).sort(),['isDirectory','path']);}}
 return result;
}
/** snapshotScript 只对本轮合成树做 lstat/哈希观察，递归函数不跟随符号链接。 */
const snapshotScript=`const fs=require('fs'),p=require('path'),c=require('crypto'),root=process.argv[1];let rows=[];/* walk 递归本轮目录 d，输出只读相对路径摘要。 */function walk(d){for(const name of fs.readdirSync(d,{encoding:'buffer'})){const full=Buffer.concat([Buffer.from(d+'/'),name]),st=fs.lstatSync(full),relative=full.subarray(Buffer.byteLength(root)+1).toString('hex');rows.push({relative,kind:st.isDirectory()?'dir':st.isSymbolicLink()?'link':'file',size:st.size,hash:st.isFile()?c.createHash('sha256').update(fs.readFileSync(full)).digest('hex'):undefined,target:st.isSymbolicLink()?fs.readlinkSync(full):undefined});if(st.isDirectory())walk(full.toString());}}walk(root);console.log(JSON.stringify(rows));`;
try{
 assert.equal(files("const fs=require('fs');console.log(JSON.stringify(fs.existsSync(process.argv[1])));"),false);owned=true;
 files(`const fs=require('fs'),r=process.argv[1];fs.mkdirSync(r);for(const name of ['empty','folder','a%ZZ','a;b','中文'])fs.mkdirSync(r+'/'+name);fs.mkdirSync(r+'/folder/sub');for(const name of ['.hidden','A1970.txt','space+ plus.txt','line\\nbreak.txt','照片1970.txt'])fs.writeFileSync(r+'/'+name,'Synthetic 1970 '+name);fs.writeFileSync(Buffer.concat([Buffer.from(r+'/invalid-'),Buffer.from([0xff])]),'Synthetic invalid UTF8 1970');fs.symlinkSync('folder',r+'/link-dir');fs.symlinkSync('A1970.txt',r+'/link-file');fs.symlinkSync('missing1970',r+'/broken');fs.symlinkSync('loop',r+'/loop');console.log('true');`);
 const before=files(snapshotScript);adminToken=(await request('administrator-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8')))).body.accessToken;
 await listing('anonymous',root,401,null);await listing('invalid-token',root,401,'invalid1970');
 const credentials={email:runID+'@example.invalid',password:'SyntheticFiles1970!',name:'Files 1970'},user=(await request('create-user','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);const member=(await request('login-user','POST','/api/auth/login',201,credentials)).body.accessToken;await listing('member-forbidden',root,403,member);
 const min=(await request('minimal-key','POST','/api/api-keys',201,{name:runID,permissions:['user.read']},adminToken)).body;keys.push(min.apiKey.id);await request('minimal-key-forbidden','GET',path+'?path='+encodeURIComponent(root),403,undefined,undefined,{'x-api-key':min.secret});const all=(await request('all-key','POST','/api/api-keys',201,{name:runID,permissions:['all']},adminToken)).body;keys.push(all.apiKey.id);
 const list=await listing('owned-root',root);assert(!list.items.some(x=>/\/(broken|loop|invalid-)/.test(x.path)));assert.deepEqual(list.items.filter(x=>x.path.endsWith('/link-dir')).map(x=>x.isDirectory),[true]);assert.deepEqual(list.items.filter(x=>x.path.endsWith('/link-file')).map(x=>x.isDirectory),[false]);assert.equal(list.items.length,12);
 assert.deepEqual((await request('all-key-listing','GET',path+'?path='+encodeURIComponent(root),200,undefined,undefined,{'x-api-key':all.secret})).body,list);
 assert.deepEqual((await listing('empty-directory',root+'/empty')).items,[]);assert.deepEqual((await listing('symlink-directory',root+'/link-dir')).items,[{path:root+'/link-dir/sub',isDirectory:true}]);
 await listing('duplicate-slashes','/data//'+runID+'///folder//');await listing('dot-path',root+'/folder/../empty');await listing('relative-path','../../../data/'+runID+'/folder');await listing('unicode-directory',root+'/中文');await listing('unknown-query-ignored',root,200,adminToken,'&unknown1970=true');
 await listing('missing-path',root+'/missing1970',500);await listing('file-is-not-directory',root+'/A1970.txt',500);await listing('empty-path','',500);await listing('null-byte',root+'\u0000',500);
 const invalid=(await request('duplicate-path-query','GET',path+'?path='+encodeURIComponent(root)+'&path='+encodeURIComponent(root),400,undefined,adminToken)).body;assert.equal(invalid.errors[0].path[0],'path');
 const raw=(await request('malformed-percent-preserved','GET',path+'?path='+encodeURIComponent(root)+'/a%ZZ',200,undefined,adminToken)).body;assert.deepEqual(raw,{path:root+'/a%ZZ',parent:root,items:[]});
 const semicolon=(await request('semicolon-preserved','GET',path+'?path='+encodeURIComponent(root)+'/a;b',200,undefined,adminToken)).body;assert.deepEqual(semicolon,{path:root+'/a;b',parent:root,items:[]});
 const defaultRoot=await listing('default-root',undefined);assert(defaultRoot.items.some(x=>x.path==='/data'&&x.isDirectory));const bracket=(await request('unrecognized-bracket-query','GET',path+'?path[]=ignored1970',200,undefined,adminToken)).body;assert.equal(bracket.path,'/');assert.equal(bracket.parent,'/');
 assert.deepEqual(files(snapshotScript),before);observations.push({actualFilesAndSymlinksUnchanged:true,brokenSymlinksSkipped:true,invalidUTF8NameSkipped:true,adminOnly:true,defaultRootContainsData:true});
}catch(error){failure={message:error.message,stack:error.stack};}
finally{
 try{if(owned){assert(root.startsWith('/data/futofiles1970-'));assert.equal(files("const fs=require('fs');fs.rmSync(process.argv[1],{recursive:true,force:true});console.log(JSON.stringify(fs.existsSync(process.argv[1])));"),false);}for(const id of keys)await request('cleanup-key','DELETE','/api/api-keys/'+id,204,undefined,adminToken);for(const user of users){await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);await waitFor(()=>sql(`SELECT count(*)FROM "user"WHERE id=${uuid(user.id)};`),v=>v==='0','user deletion');}cleanup={syntheticDirectoryRemoved:true,remainingUsers:0,remainingKeys:0};}catch(error){failure??={message:error.message,stack:error.stack};cleanup={error:error.message};}
 writeFileSync(resolve(output,'aliases.json'),JSON.stringify({runID},null,2));writeFileSync(resolve(output,'observations.json'),JSON.stringify(observations,null,2));const summary={kind:'futo_filesystem_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,evidence:output,scope:'Actual owned directories and symlinks; no original media or host filesystem modifications'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
