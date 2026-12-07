/** 通过实际 HTTP 验证完整性报告分页、CSV、文件协议和三类删除；只使用已归属隔离栈的合成 1970 夹具。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {createRequire} from 'node:module';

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
const runID=`integrity1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
function uuid(value){assert.match(value,/^[a-f0-9]{8}-[a-f0-9]{4}-[47][a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);return `'${value}'`;}


const root='/data/'+runID,assets=[],groups=[],reports=[],keys=[],frames=[],sockets=[];const files=new Map();let fixtures;
/** literal 将合成文本 value 转成 SQL 字符串；拒绝 NUL，不插入运行凭据。 */
function literal(value){assert(!value.includes('\0'));return "'"+value.replaceAll("'","''")+"'";}
/** v7 为本轮独立数据库生成稳定分页 id，插入前逐个验证不存在。 */
function v7(n){return '00000000-0000-7000-8000-'+n.toString(16).padStart(12,'0');}
/** snapshot 保存本轮精确归属；失败时保留，禁止用目录前缀或全表删除猜测清理范围。 */
function snapshot(){fixtures={runID,root,users:users.map(x=>x.id),assets,groups,reports,files:[...files.keys()],keys:keys.map(x=>x.id)};writeFileSync(resolve(output,'fixtures.json'),JSON.stringify(fixtures,null,2));}
/** writeFile 只在本轮全新 root 下创建 name 的合成 bytes，并固定 mtime；返回完整登记路径。 */
function writeFile(name,bytes=Buffer.from('Synthetic integrity fixture 1970\n0123456789')){assert(!name.includes('/'));const path=root+'/'+name;assert(!files.has(path));const result=execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e','const fs=require("fs"),p=process.argv[1];fs.mkdirSync(require("path").dirname(p),{recursive:true});fs.writeFileSync(p,fs.readFileSync(0),{flag:"wx"});fs.utimesSync(p,new Date("1970-01-02T00:00:00Z"),new Date("1970-01-02T00:00:00Z"));',path],{input:bytes,encoding:'utf8'});files.set(path,bytes);snapshot();return path;}
/** diskExists 仅检查本轮登记 path，不读取其他路径。 */
function diskExists(path){assert(files.has(path));return execFileSync('docker',['exec',identity.project+'-worker-1','node','-e','process.stdout.write(require("fs").existsSync(process.argv[1])?"yes":"no")',path],{encoding:'utf8'})==='yes';}
/** report 创建 n/type/path 的独立报告，可选 asset/file 引用必须属于当前夹具。 */
function report(n,type,path,asset=null,file=null){const id=v7(n);assert.equal(sql('SELECT count(*) FROM integrity_report WHERE id='+uuid(id)),'0');sql('INSERT INTO integrity_report(id,type,path,"createdAt","assetId","fileAssetId")VALUES('+[uuid(id),literal(type),literal(path),literal(new Date(Date.UTC(1970,0,2,0,0,n)).toISOString()),asset?uuid(asset):'NULL',file?uuid(file):'NULL'].join(',')+');');reports.push(id);snapshot();return id;}
/** exactPage 对 body 的每条实际响应与独立 SQL 逐字段核对，并验证 DESC/包含式游标及额外行。 */
function exactPage(body,type,limit,cursor){const expected=JSON.parse(sql('SELECT coalesce(json_agg(t),\'[]\'::json)FROM(SELECT id,type,path,"assetId","fileAssetId","createdAt" FROM integrity_report WHERE type='+literal(type)+(cursor?' AND id<='+uuid(cursor):'')+' ORDER BY id DESC LIMIT '+(limit+1)+')t;'));const items=expected.slice(0,limit).map(x=>({...x,createdAt:new Date(x.createdAt).toISOString()}));assert.deepEqual(body.items,items);assert.equal(body.nextCursor,expected[limit]?.id);}
/** download 发起真实 method/path 请求，逐项记录文件头和完整字节哈希；token 不写证据。 */
async function download(label,method,path,status,token,headers={}){const r=await fetch(base+path,{method,headers:{...(token?{Authorization:'Bearer '+token}:{}),...headers},signal:AbortSignal.timeout(10000)}),bytes=Buffer.from(await r.arrayBuffer());let body=null;if(bytes.length&&r.headers.get('content-type')?.includes('json'))body=JSON.parse(bytes);const selected=Object.fromEntries(['content-type','content-disposition','cache-control','accept-ranges','content-range','content-length','etag','last-modified'].map(k=>[k,r.headers.get(k)]));records.push({label,method,path,status:r.status,expectedStatus:status,result:r.status===status?'passed':'failed',response:body,headers:selected,bytes:bytes.length,sha256:createHash('sha256').update(bytes).digest('hex')});writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));assert.equal(r.status,status,label);return {bytes,body,headers:selected};}
/** connect 建立 token 对应独立 Socket.IO 客户端，事件仅用于本轮精确资产的外部观察。 */
async function connect(label,token){const {io}=createRequire(resolve(repository,'e2e/package.json'))('socket.io-client'),socket=io(base,{path:'/api/socket.io',transports:['websocket'],extraHeaders:{Authorization:'Bearer '+token},autoConnect:false,reconnection:false});sockets.push(socket);socket.on('on_asset_trash',ids=>frames.push({actor:label,ids}));await new Promise((resolve,reject)=>{const timer=setTimeout(()=>reject(Error('Socket fixture connection timed out')),10000);socket.once('on_server_version',()=>{clearTimeout(timer);resolve()});socket.once('connect_error',e=>{clearTimeout(timer);reject(e)});socket.once('error',e=>{clearTimeout(timer);reject(Error(String(e)))});socket.connect();});}
try{
 assert.equal(sql('SELECT count(*)FROM integrity_report;'),'0','Owned stack must start without reports');adminToken=(await request('admin-login','POST','/api/auth/login',201,JSON.parse(readFileSync(resolve(state,'admin.json'))))).body.accessToken;const admin=(await request('admin-me','GET','/api/users/me',200,undefined,adminToken)).body;
 const credentials={email:runID+'@example.invalid',password:randomBytes(20).toString('hex'),name:'Integrity synthetic 1970'};const user=(await request('create-owner','POST','/api/admin/users',201,credentials,adminToken)).body;users.push(user);snapshot();const owner=(await request('owner-login','POST','/api/auth/login',201,credentials)).body;await connect('admin',adminToken);await connect('owner',owner.accessToken);
 const empty=(await request('integrity-empty-summary','GET','/api/admin/integrity/summary',200,undefined,adminToken)).body;assert.deepEqual(empty,{untracked_file:0,missing_file:0,checksum_mismatch:0});
 for(const query of['','?type=no&limit=0','?type=missing_file&limit=1.5','?type=missing_file&limit=NaN','?type=missing_file&limit=Infinity','?type=missing_file&limit=-2','?type=missing_file&limit=','?type=missing_file&type=untracked_file','?type=missing_file&cursor=a&cursor=b'])await request('integrity-validation-'+query,'GET','/api/admin/integrity/report'+query,400,undefined,adminToken);
 await request('integrity-bad-cursor','GET','/api/admin/integrity/report?type=missing_file&cursor=no',500,undefined,adminToken);await request('integrity-missing-delete','DELETE','/api/admin/integrity/report/'+v7(999999),500,undefined,adminToken);await download('integrity-missing-file','GET','/api/admin/integrity/report/'+v7(999999)+'/file',404,adminToken);await download('integrity-v4-id','GET','/api/admin/integrity/report/'+randomUUID()+'/file',400,adminToken);
 const orphan=writeFile('orphan "quoted" 1970.bin'),tracked=writeFile('tracked-original.bin'),derived=writeFile('tracked-sidecar.bin'),person=writeFile('tracked-person.bin'),associated=writeFile('associated.bin'),assetID=randomUUID(),fileID=randomUUID(),groupID=randomUUID();assets.push(assetID);groups.push(groupID);snapshot();sql('INSERT INTO asset(id,"ownerId",type,"originalPath","fileCreatedAt","fileModifiedAt",checksum,"checksumAlgorithm","originalFileName","localDateTime")VALUES('+[uuid(assetID),uuid(user.id),"'IMAGE'",literal(tracked),"'1970-01-02'","'1970-01-02'","decode('"+randomBytes(20).toString('hex')+"','hex')","'sha1'","'synthetic-1970.bin'","'1970-01-02'"].join(',')+');INSERT INTO asset_file(id,"assetId",type,path)VALUES('+[uuid(fileID),uuid(assetID),"'sidecar'",literal(derived)].join(',')+');INSERT INTO person_group(id,"clusterGroupId")SELECT '+uuid(groupID)+',"clusterGroupId" FROM "user" WHERE id='+uuid(user.id)+';INSERT INTO person("ownerId","personGroupId","thumbnailPath")VALUES('+[uuid(user.id),uuid(groupID),literal(person)].join(',')+');');
 const orphanID=report(1001,'untracked_file',orphan),trackedID=report(1002,'untracked_file',tracked),derivedID=report(1003,'untracked_file',derived),personID=report(1004,'untracked_file',person),associatedID=report(1005,'missing_file',associated,null,fileID),assetReportID=report(1006,'checksum_mismatch',tracked,assetID),absentID=report(1007,'untracked_file',root+'/already-absent.bin');
 // 批量写入 503 条夹具，避免同步 docker exec 长时间阻塞 HTTP/Socket.IO 客户端心跳。
 const pageIDs=Array.from({length:503},(_,i)=>v7(2000+i));assert.equal(sql('SELECT count(*)FROM integrity_report WHERE id IN('+pageIDs.map(uuid).join(',')+');'),'0');reports.push(...pageIDs);snapshot();sql('INSERT INTO integrity_report(id,type,path,"createdAt")VALUES '+pageIDs.map((id,i)=>'('+uuid(id)+",'missing_file',"+literal(root+'/missing-'+(2000+i)+'.bin')+','+literal(new Date(Date.UTC(1970,0,2,0,0,2000+i)).toISOString())+')').join(',')+';');
 await new Promise(resolve=>setTimeout(resolve,0));
 const summary=(await request('integrity-populated-summary','GET','/api/admin/integrity/summary',200,undefined,adminToken)).body;assert.deepEqual(summary,{untracked_file:5,missing_file:504,checksum_mismatch:1});
 for(const[type,limit,cursor,label]of[['missing_file',500,null,'default'],['untracked_file',2,null,'first'],['untracked_file',2,v7(1003),'next'],['untracked_file',2,v7(1),'empty'],['checksum_mismatch',1,null,'associated']]){const q='?type='+type+(label==='default'?'':'&limit='+limit)+(cursor?'&cursor='+cursor:'');const result=(await request('integrity-page-'+label,'GET','/api/admin/integrity/report'+q,200,undefined,adminToken)).body;exactPage(result,type,limit,cursor);}
 const csv=await download('integrity-csv','GET','/api/admin/integrity/report/untracked_file/csv',200,adminToken);const csvItems=JSON.parse(sql('SELECT json_agg(t)FROM(SELECT id,type,"assetId","fileAssetId",path FROM integrity_report WHERE type=\'untracked_file\' ORDER BY "createdAt" DESC)t;'));const expectedCSV='id,type,assetId,fileAssetId,path\n'+csvItems.map(x=>`${x.id},${x.type},${x.assetId},${x.fileAssetId},"${x.path.replaceAll('"','""')}"\n`).join('');assert.equal(csv.bytes.toString(),expectedCSV);assert.match(csv.headers['content-disposition'],/^attachment; filename="\d+-untracked_file.csv"$/);await download('integrity-csv-head','HEAD','/api/admin/integrity/report/untracked_file/csv',200,adminToken);
 const fileURL='/api/admin/integrity/report/'+orphanID+'/file',file=await download('integrity-file','GET',fileURL,200,adminToken);assert.deepEqual(file.bytes,files.get(orphan));assert.equal(file.headers['cache-control'],'private, no-cache, no-transform');assert.equal(file.headers['content-disposition'],"inline; filename*=UTF-8''"+encodeURIComponent(orphan.split('/').at(-1)));await download('integrity-file-head','HEAD',fileURL,200,adminToken);const ranged=await download('integrity-file-range','GET',fileURL,206,adminToken,{Range:'bytes=2-7'});assert.deepEqual(ranged.bytes,files.get(orphan).subarray(2,8));await download('integrity-file-unsatisfiable','GET',fileURL,404,adminToken,{Range:'bytes=9999-'});await download('integrity-file-cached','GET',fileURL,304,adminToken,{'If-None-Match':file.headers.etag,'Cache-Control':'max-age=0'});await download('integrity-file-precondition','GET',fileURL,404,adminToken,{'If-Match':'"bad"'});
 for(const[path,id]of[[tracked,trackedID],[derived,derivedID],[person,personID]]){await request('integrity-delete-tracked-'+id,'DELETE','/api/admin/integrity/report/'+id,200,undefined,adminToken);assert(diskExists(path));assert.equal(sql('SELECT count(*)FROM integrity_report WHERE id='+uuid(id)),'0');}
 await request('integrity-delete-associated','DELETE','/api/admin/integrity/report/'+associatedID,200,undefined,adminToken);assert.equal(sql('SELECT count(*)FROM asset_file WHERE id='+uuid(fileID)),'0');assert.equal(sql('SELECT count(*)FROM integrity_report WHERE id='+uuid(associatedID)),'0');assert(diskExists(associated));assert(diskExists(derived),'Associated file deletion must leave disk file intact');
 await request('integrity-delete-asset','DELETE','/api/admin/integrity/report/'+assetReportID,200,undefined,adminToken);const status=sql('SELECT status||\'|\'||("deletedAt" IS NOT NULL)::text FROM asset WHERE id='+uuid(assetID));assert.equal(status,'trashed|true');assert(diskExists(tracked));const until=Date.now()+5000;while(!frames.some(x=>x.actor==='admin'&&x.ids.includes(assetID))){assert(Date.now()<until,'Missing original asset trash event');await new Promise(resolve=>setTimeout(resolve,50));}assert(!frames.some(x=>x.actor==='owner'&&x.ids.includes(assetID)),'Source emits actor admin room, not asset owner room');writeFileSync(resolve(output,'socket-events.json'),JSON.stringify(frames,null,2));
 for(const[id,path]of[[orphanID,orphan],[absentID,null]]){await request('integrity-delete-untracked-'+id,'DELETE','/api/admin/integrity/report/'+id,200,undefined,adminToken);if(path)assert(!diskExists(path));}
 for(const method of['GET','DELETE'])await request('integrity-nonadmin-'+method,method,'/api/admin/integrity/'+(method==='GET'?'summary':'report/'+v7(2000)),403,undefined,owner.accessToken);await request('integrity-anonymous','GET','/api/admin/integrity/summary',401);
 for(const permission of['user.read','maintenance']){const key=(await request('key-create-'+permission,'POST','/api/api-keys',201,{name:runID,permissions:[permission]},adminToken)).body;keys.push({id:key.id});snapshot();await request('integrity-key-'+permission,'GET','/api/admin/integrity/summary',permission==='maintenance'?200:403,undefined,undefined,{'x-api-key':key.secret});}
}catch(e){failure={message:e.message,...(e.cause?.code?{cause:e.cause.code}:{})};}
finally{
 for(const socket of sockets)socket.disconnect();
 try{if(failure)throw Error('Validation failed; owned fixtures retained');for(const key of keys)await request('cleanup-key','DELETE','/api/api-keys/'+key.id,204,undefined,adminToken);if(reports.length)sql('DELETE FROM integrity_report WHERE id IN('+reports.map(uuid).join(',')+');');if(assets.length)sql('DELETE FROM asset WHERE id IN('+assets.map(uuid).join(',')+');');if(groups.length)sql('DELETE FROM person_group WHERE id IN('+groups.map(uuid).join(',')+');');for(const user of users)await request('cleanup-user','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken);const deadline=Date.now()+60000;while(users.some(user=>sql('SELECT count(*) FROM "user" WHERE id='+uuid(user.id))!=='0')){assert(Date.now()<deadline,'Owned user cleanup timeout');await new Promise(resolve=>setTimeout(resolve,200));}execFileSync('docker',['exec','-i',identity.project+'-worker-1','node','-e','const fs=require("fs"),v=JSON.parse(fs.readFileSync(0));for(const p of v.paths){if(!p.startsWith(v.root+"/"))throw Error("Invalid fixture path");try{fs.unlinkSync(p)}catch(e){if(e.code!=="ENOENT")throw e}}fs.rmdirSync(v.root);'],{input:JSON.stringify({root,paths:[...files.keys()]})});assert.equal(sql('SELECT count(*)FROM integrity_report'),'0');cleanup={remainingReports:0,remainingUsers:0,remainingAssets:0,remainingFiles:0};}catch(e){cleanup={error:e.message};}
 const summary={kind:'integrity_report_http_subset',apiImage:identity.api,runID,requests:records.length,passed:records.filter(x=>x.result==='passed').length,failed:records.filter(x=>x.result!=='passed').length,assertionsPassed:!failure&&!cleanup.error,failure,cleanup,fixtureReportCount:reports.length,evidence:output,scope:'Actual report summary/pagination/CSV/file protocol; original asset/file/untracked deletion branches and tracked-path protection; complete concurrency/fault and extreme query corpus remain open'};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(!summary.assertionsPassed)process.exitCode=1;
}
