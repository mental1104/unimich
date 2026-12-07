/** 通过独立 HTTP 客户端验证原始文件夹浏览、路径转义、裸资产投影及账号隔离；只接受归属明确的隔离栈。 */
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
const runID=`folder1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 * 此入口只读核验，并为本轮 HTTP 创建的媒体临时映射原路径/移除一个 EXIF 夹具；恢复后才下载和清理，不计作外部库导入验收。
 */
function sql(statement){return execFileSync('docker',['exec','-i',`${identity.project}-database-1`,'psql','-XAtq','-v','ON_ERROR_STOP=1','-U','postgres','-d','immich'],{input:statement,encoding:'utf8'}).trim();}

/** 验证 value 是本轮可安全用于精确 SQL 清理的 UUID，返回单引号包裹的 SQL UUID 常量。 */
function uuid(value){assert.match(value,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i);return `'${value}'`;}


const assets=[];const protocolEvidence=[];const media=[];let pathFixtures=false;let exifFixture;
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
async function metadata(id,ownerID){const deadline=Date.now()+60000;while(true){const rows=JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('id',a.id,'width',a.width,'height',a.height,'state',t.status,'attempts',t.attempts,'thumbnail',f.path,'size',e."fileSizeInByte")),'[]'::json) FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='thumbnail' AND NOT f."isEdited" WHERE a.id=${uuid(id)} AND a."ownerId"=${uuid(ownerID)}; COMMIT;`));const row=rows[0];assert(row?.state!=='failed',JSON.stringify(row));if(row?.state==='completed'){assert.equal(sql("SELECT count(*) FROM asset WHERE id="+uuid(id)+" AND \"fileCreatedAt\">='1970-01-01T00:00:00Z' AND \"fileCreatedAt\"<'1971-01-01T00:00:00Z';"),'1','Worker media timestamp must remain in 1970');return row};assert(Date.now()<deadline,'Original worker did not complete actual metadata');await new Promise(resolve=>setTimeout(resolve,300));}}



/** literal 只为隔离夹具中的已知字符串 value 生成 SQL 文本，不接受聊天或外部任意 SQL。 */
function literal(value){assert.equal(typeof value,'string');return "'"+value.replaceAll("'","''")+"'";}
/** restoreFixtures 只恢复本轮媒体原路径与临时移除的 EXIF 行，必须在任何原片读取/用户清理之前执行。 */
function restoreFixtures(){if(exifFixture){sql('INSERT INTO asset_exif SELECT * FROM json_populate_record(NULL::asset_exif,'+literal(exifFixture)+'::json);');exifFixture=undefined;}if(pathFixtures){sql('BEGIN;'+media.map(m=>'UPDATE asset SET "originalPath"='+literal(m.originalPath)+' WHERE id='+uuid(m.id)+' AND "ownerId"='+uuid(m.actor.id)+';').join('')+'COMMIT;');pathFixtures=false;}}
/** browse 向 path 发起实际 owner 请求；expected 为本轮直接子资产顺序，返回完整裸 DTO。 */
async function browse(label,path,actor,expected){const rows=(await request(label,'GET',path,200,undefined,actor.accessToken)).body;assert.deepEqual(rows.map(x=>x.id),expected);for(const row of rows){assert(!('owner'in row)&&!('stack'in row)&&!('tags'in row)&&!('taskStatuses'in row));assert.deepEqual(row.people,[]);}return rows;}
try{
 const creds=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,creds)).body.accessToken;
 const actors=[];for(const name of ['a','b']){const credentials={email:runID+'-'+name+'@example.invalid',password:randomBytes(20).toString('hex'),name,avatarColor:'blue',shouldChangePassword:false};const u=(await request('create-'+name,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:u.id});actors.push({...((await request('login-'+name,'POST','/api/auth/login',201,credentials)).body),id:u.id,password:credentials.password});}const [a,b]=actors;
 const paths='/api/view/folder/unique-paths',folder='/api/view/folder';assert.deepEqual((await request('paths-empty','GET',paths,200,undefined,a.accessToken)).body,[]);await browse('folder-empty',folder,a,[]);
 const special="/photos/%_\\中文 ' 空格";
 const specs=[['root',a,'timeline','/root.svg'],['last',a,'timeline','/photos/event/z.svg'],['first',a,'timeline','/photos/event/a.svg'],['child',a,'timeline','/photos/event/sub/c.svg'],['literal',a,'timeline',special+'/x.svg'],['hidden',a,'hidden','/only-hidden/h.svg'],['archive',a,'archive','/only-archive/a.svg'],['locked',a,'locked','/only-locked/l.svg'],['trashed',a,'timeline','/only-trashed/t.svg'],['other',b,'timeline','/photos/event/b.svg']];
 for(const [i,[name,actor,visibility,fixturePath]]of specs.entries()){const date='1970-01-'+String(i+2).padStart(2,'0');const bytes=Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="'+date+'T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="blue"/><desc>folder-'+name+'</desc></svg>');const v=await upload('upload-'+name,actor.accessToken,bytes,name+'.svg',201,{visibility});assets.push(v.id);await metadata(v.id,actor.id);const end=Date.now()+30000;while(sql('SELECT count(*) FROM fork_asset_task_status WHERE "assetId"='+uuid(v.id)+' AND status IN (\'queued\',\'running\');')!=='0'){assert(Date.now()<end,'Worker did not reach fixture terminal');await new Promise(ok=>setTimeout(ok,100));}const originalPath=sql('SELECT "originalPath" FROM asset WHERE id='+uuid(v.id)+' AND "ownerId"='+uuid(actor.id)+';');assert(originalPath.startsWith('/data/upload/'+actor.id+'/'));media.push({id:v.id,actor,bytes,name,fixturePath,originalPath,visibility});}
 const [root,last,first,child,literalAsset,hidden,archive,locked,trashed,other]=media;
 await request('trash-fixture','DELETE','/api/assets',204,{ids:[trashed.id]},a.accessToken);
 const nativePaths=[...new Set(media.filter(m=>m.actor.id===a.id&&m.visibility==='timeline'&&m!==trashed).map(m=>dirname(m.originalPath)))].sort();assert.deepEqual((await request('paths-real-upload-directories','GET',paths,200,undefined,a.accessToken)).body,nativePaths);await browse('folder-real-upload-leaf',folder+'?path='+encodeURIComponent(dirname(root.originalPath)),a,[root.id]);
 await request('shared-album-create','POST','/api/albums',201,{albumName:'Folder scope',assetIds:[root.id],albumUsers:[{userId:b.id,role:'viewer'}]},a.accessToken);
 // 目录层级和 LIKE 元字符只作精确数据库夹具，不移动文件；上传、原 worker 元数据和最后原片核验仍是真实协议流程。
 pathFixtures=true;sql('BEGIN;'+media.map(m=>'UPDATE asset SET "originalPath"='+literal(m.fixturePath)+' WHERE id='+uuid(m.id)+' AND "ownerId"='+uuid(m.actor.id)+';').join('')+'COMMIT;');
 const expectedPaths=['','/photos/event','/photos/event/sub',special];assert.deepEqual((await request('paths-mapped-visible-only','GET',paths,200,undefined,a.accessToken)).body,expectedPaths);
 await browse('folder-root-missing',folder,a,[root.id]);await browse('folder-root-empty',folder+'?path=',a,[root.id]);await browse('folder-root-slashes',folder+'?path=////',a,[root.id]);
 for(const [label,path]of [['absolute','/photos/event'],['relative','photos/event/'],['edge-slashes','///photos/event///']]){const rows=await browse('folder-'+label,folder+'?path='+encodeURIComponent(path),a,[first.id,last.id]);assert(rows.every(x=>x.exifInfo&&x.visibility==='timeline'&&!x.isTrashed));}
 await browse('folder-parent-not-recursive',folder+'?path=/photos',a,[]);await browse('folder-direct-child',folder+'?path=/photos/event/sub',a,[child.id]);await browse('folder-literal-special',folder+'?path='+encodeURIComponent(special),a,[literalAsset.id]);
 for(const [label,path]of [['percent','/photos/%'],['underscore','/photos/_'],['dotdot','/photos/event/../event'],['inner-slash','/photos//event'],['prefix','/photos/even'],['case','/Photos/event'],['spaces',' /photos/event ']])await browse('folder-no-rewrite-'+label,folder+'?path='+encodeURIComponent(path),a,[]);
 await browse('folder-repeated-query',folder+'?path=/photos/event&path=/',a,[]);
 await browse('folder-other-owner',folder+'?path=/photos/event',b,[other.id]);await browse('folder-other-root-no-album-inheritance',folder,b,[]);assert.deepEqual((await request('paths-other-owner','GET',paths,200,undefined,b.accessToken)).body,['/photos/event']);assert.deepEqual((await request('paths-admin-no-global-bypass','GET',paths,200,undefined,adminToken)).body,[]);await request('folder-admin-no-global-bypass','GET',folder+'?path=/photos/event',200,undefined,adminToken).then(x=>assert.deepEqual(x.body,[]));
 for(const [m,name]of [[hidden,'hidden'],[archive,'archive'],[locked,'locked'],[trashed,'trashed']])await browse('folder-invisible-'+name,folder+'?path='+encodeURIComponent(dirname(m.fixturePath)),a,[]);
 await request('pin-create','POST','/api/auth/pin-code',204,{pinCode:'123456',password:a.password},a.accessToken);await request('pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'123456'},a.accessToken);await browse('folder-locked-still-excluded',folder+'?path=/only-locked',a,[]);assert.deepEqual((await request('paths-after-pin','GET',paths,200,undefined,a.accessToken)).body,expectedPaths);
 const key=(await request('key-folder-create','POST','/api/api-keys',201,{name:'Folder read only',permissions:['folder.read']},a.accessToken)).body;assert.deepEqual((await request('paths-key-folder-only','GET',paths,200,undefined,undefined,{'x-api-key':key.secret})).body,expectedPaths);assert.deepEqual((await request('folder-key-folder-only','GET',folder+'?path=/photos/event',200,undefined,undefined,{'x-api-key':key.secret})).body.map(x=>x.id),[first.id,last.id]);
 const denied=(await request('key-asset-create','POST','/api/api-keys',201,{name:'Asset read only',permissions:['asset.read']},a.accessToken)).body;await request('paths-key-scope-denied','GET',paths,403,undefined,undefined,{'x-api-key':denied.secret});await request('folder-key-scope-denied','GET',folder,403,undefined,undefined,{'x-api-key':denied.secret});await request('paths-anonymous','GET',paths,401);await request('folder-anonymous','GET',folder,401);
 const exif=sql('SELECT row_to_json(e) FROM asset_exif e WHERE "assetId"='+uuid(first.id)+';');assert(exif);exifFixture=exif;sql('DELETE FROM asset_exif WHERE "assetId"='+uuid(first.id)+';');const missing=await browse('folder-missing-exif-left-join',folder+'?path=/photos/event',a,[first.id,last.id]);assert(!('exifInfo'in missing[0]));assert.deepEqual((await request('paths-missing-exif-retained','GET',paths,200,undefined,a.accessToken)).body,expectedPaths);
 // 恢复路径及 EXIF 后再使用公共原片与恢复接口，保证夹具从未充当真实文件移动或外部库扫描结果。
 restoreFixtures();await request('restore-trash','POST','/api/trash/restore/assets',200,{ids:[trashed.id]},a.accessToken);
 for(const m of media){const response=await fetch(base+'/api/assets/'+m.id+'/original',{headers:{Authorization:'Bearer '+m.actor.accessToken},signal:AbortSignal.timeout(10000)});const bytes=Buffer.from(await response.arrayBuffer());records.push({label:'original-unchanged-'+m.name,method:'GET',path:'/api/assets/'+m.id+'/original',status:response.status,expectedStatus:200,result:response.status===200&&bytes.equals(m.bytes)?'passed':'failed'});assert.equal(response.status,200);assert(bytes.equals(m.bytes));}writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));protocolEvidence.push({kind:'Original folder native upload paths plus exact isolated hierarchy/left-join fixtures',realHTTPMedia:10,actualWorker1970Checked:true,originalBytesPreserved:true,scope:'Two folder reads only. SQL path/exif fixtures explicitly restored; no filesystem import/scan acceptance.',pending:'Malformed stored paths, all query parser shapes, concurrent mutations, database faults and client acceptance remain open'});
}catch(error){failure={message:error.message};}
finally{
 try{restoreFixtures();if(users.length){const ids=users.map(u=>uuid(u.id)).join(',');for(const user of users){const result=(await request('cleanup-user-worker','DELETE','/api/admin/users/'+user.id,200,{force:true},adminToken)).body;assert.equal(result.status,'removing');const deadline=Date.now()+30000;while(sql('SELECT count(*) FROM "user" WHERE id='+uuid(user.id)+';')!=='0'){assert(Date.now()<deadline,'Original worker did not finish user deletion');await new Promise(ok=>setTimeout(ok,250));}}assert.equal(sql('SELECT count(*) FROM asset WHERE "ownerId" IN ('+ids+');'),'0');for(const user of users){const result=execFileSync('docker',['exec',identity.project+'-worker-1','sh','-c','test ! -d "$1" || find "$1" -type f','fixture-check','/data/upload/'+user.id],{encoding:'utf8'}).trim();assert.equal(result,'');}cleanup={method:'Restore exact path/EXIF fixtures -> sequential HTTP user deletion -> original worker; read-only terminal check',remainingUsers:0,remainingAssets:0,remainingOriginalFiles:[]};}}
 catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'partial_folder_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Original folder list/direct children subset; exact hierarchy/EXIF SQL fixtures restored, actual 1970 HTTP media and original bytes checked. Full contracts remain open.',evidence:output};writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
