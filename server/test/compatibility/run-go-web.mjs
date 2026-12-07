/** 独立HTTP客户端比较原版/Go的静态文件、HTML、分享和维护页；只挂载本轮公开合成卷，所有数据限定1970隔离夹具。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import http from 'node:http';
import zlib from 'node:zlib';
import {execFileSync,spawnSync} from 'node:child_process';
import {createHash,randomBytes,randomUUID} from 'node:crypto';
const states=process.argv.slice(2);assert(states.length>=1&&states.length<=2&&states.every(v=>v.startsWith('/')));
const runID='web1970-'+Date.now()+'-'+randomBytes(3).toString('hex'),assetID=randomUUID(),keyBytes=Array.from({length:5},()=>randomBytes(50)),results=[];
const selected=['content-type','content-length','content-encoding','cache-control','vary','etag','last-modified','accept-ranges','content-range','location','content-security-policy','x-content-type-options'];
/** quote 仅编码本轮合成UUID/路径，不把认证凭据拼入SQL。 */
function quote(value){return "'"+String(value).replaceAll("'","''")+"'";}
for(const state of states){
 const identity=JSON.parse(fs.readFileSync(state+'/identity.json')),original=JSON.parse(fs.readFileSync(state+'/compose.json'));assert.equal(identity.project,'immich-contract-'+createHash('sha256').update(state).digest('hex').slice(0,10));
 for(const [role,image]of[['api',identity.api],['worker',identity.worker],['database',identity.postgres]]){const c=JSON.parse(execFileSync('docker',['inspect',identity.project+'-'+role+'-1']))[0];assert.equal(c.Image,image);assert.equal(c.Config.Labels['com.docker.compose.project'],identity.project);assert(c.Mounts.every(v=>v.Type==='volume'&&v.Name.startsWith(identity.project+'_')));}
 assert(JSON.parse(execFileSync('docker',['network','inspect',identity.project+'_default']))[0].Internal);
 const output=state+'/runs/'+runID;fs.mkdirSync(output,{recursive:true,mode:0o700});
 fs.chmodSync(output,0o700);fs.writeFileSync(output+'/original-compose.json',JSON.stringify(original,null,2),{mode:0o600});
 const volume=identity.project+'_'+runID,records=[],proxyCookies=[],links=[],albums=[],secrets=keyBytes.map(v=>v.toString('base64url'));
 let base,admin,user,token,cookie,proxySetting,configured=false,volumeCreated=false,entered=false,workerStopped=false,configChanged=false,oldConfig,generation=0,failure,cleanup;
 /** sql 只访问已验证隔离库，清理限制本轮owner和asset ID，不执行迁移或清空表。 */
 function sql(query){return execFileSync('docker',['exec','-i',identity.project+'-database-1','psql','-XAtq','-U','postgres','-d','immich','-v','ON_ERROR_STOP=1'],{input:query,encoding:'utf8'}).trim();}
 /** redact 仅为证据隐藏内存凭据/公开夹具分享key，不改变实际协议比较的SHA-256。 */
 function redact(text){for(const value of secrets)if(value)text=text.replaceAll(value,'<redacted>');for(const [name,value]of Object.entries(original.services.api.environment))if(/password|secret|token/i.test(name)&&typeof value==='string'&&value)text=text.replaceAll(value,'<redacted>');return text;}
 /** address 重建后读取当前拥有的容器IP，不发布端口或使用生产域名。 */
 function address(){const c=JSON.parse(execFileSync('docker',['inspect',identity.project+'-api-1']))[0];assert.equal(c.Image,identity.api);base='http://'+c.NetworkSettings.Networks[identity.project+'_default'].IPAddress+':2283';}
 /** archive 在替换API前保存stdout/stderr，认证值脱敏，不能用空日志覆盖旧代。 */
 function archive(){const r=spawnSync('docker',['logs',identity.project+'-api-1'],{encoding:'utf8',maxBuffer:64*1024*1024});assert.equal(r.status,0);fs.writeFileSync(output+'/api-'+generation+++'.sanitized.log',redact(r.stdout+'\n'+r.stderr),{mode:0o600});}
 /** api 调用正常管理协议，凭据和返回的登录token仅保留在内存。 */
 async function api(method,path,status,body,auth=token,extra={}){const headers={Connection:'close',...extra};if(auth)headers.Authorization='Bearer '+auth;if(body!==undefined)headers['Content-Type']='application/json';const r=await fetch(base+path,{method,headers,body:body===undefined?undefined:JSON.stringify(body),signal:AbortSignal.timeout(30000)}),bytes=Buffer.from(await r.arrayBuffer());let value;try{value=bytes.length?JSON.parse(bytes):undefined;}catch{}assert.equal(r.status,status,path+' '+redact(bytes.toString()));return{value,headers:r.headers};}
 /** ready 只轮询就绪，不重放创建请求；维护模式由实际server/config返回确认。 */
 async function ready(maintenance=false){const end=Date.now()+60000;while(Date.now()<end){try{address();const r=await fetch(base+'/api/server/config',{signal:AbortSignal.timeout(1500)});if(r.ok&&Boolean((await r.json()).maintenanceMode)===maintenance)return;}catch{}await new Promise(resolve=>setTimeout(resolve,100));}throw Error('Owned mode readiness timeout');}
 /** configure 只给当前API挂载公开合成卷；其他服务/镜像/卷均保留，恢复时使用原Compose。 */
 async function configure(restore=false){archive();const c=structuredClone(original);if(!restore){c.volumes.webfixture={external:true,name:volume};c.services.api.volumes.push('webfixture:/build/www:ro');if(proxySetting!==undefined)c.services.api.environment.IMMICH_TRUSTED_PROXIES=proxySetting;}fs.writeFileSync(state+'/compose.json',JSON.stringify(c,null,2),{mode:0o600});execFileSync('docker',['compose','-p',identity.project,'-f',state+'/compose.json','up','-d','--no-deps','--force-recreate','api'],{stdio:'pipe'});await ready();}
 /** raw 通过独立HTTP客户端保留压缩原字节、条件头和HEAD；body为可选公开合成正文，Host固定供完整字节比较。 */
 async function raw(label,method,path,status,headers={},body){const url=new URL(base);const response=await new Promise((resolve,reject)=>{const request=http.request({hostname:url.hostname,port:url.port,method,path,headers:{Host:'web.example.invalid:2283',Connection:'close',...(body===undefined?{}:{'Content-Length':body.length}),...headers}},res=>{const chunks=[];res.on('data',v=>chunks.push(v));res.on('end',()=>resolve({status:res.statusCode,headers:res.headers,body:Buffer.concat(chunks)}));res.on('error',reject);});request.setTimeout(15000,()=>request.destroy(Error('Web response timeout')));request.on('error',reject);request.end(body);});
  records.push({label,method,path:redact(path),status:response.status,headers:Object.fromEntries(selected.map(k=>[k,response.headers[k]??null])),bytes:response.body.length,sha256:createHash('sha256').update(response.body).digest('hex')});fs.writeFileSync(output+'/http.json',JSON.stringify(records,null,2));assert.equal(response.status,status,label+' '+redact(response.body.toString()));return response;}
 /** createVolume 只为本轮创建具名公开卷并写固定1970文件，引用源镜像只作夹具，不运行TypeScript API。 */
 function createVolume(){execFileSync('docker',['volume','create','--label','com.docker.compose.project='+identity.project,'--label','unimich.test.run='+runID,volume],{stdio:'pipe'});volumeCreated=true;
 const program=String.raw`const f=require('fs'),z=require('zlib');const files={'index.html':'<!doctype html><html><head><!-- metadata:tags --><title>Synthetic 1970</title></head><body>Fixture</body></html>','asset.js':'/* Synthetic 1970 */\n'+('const safe = 1970;\n'.repeat(100)),'_app/immutable/fixture.js':'immutable synthetic 1970','plain.txt':'0123456789-1970','directory/index':'synthetic extensionless 1970','.hidden':'must not be served','.well-known/test.json':'{"synthetic":1970}','feature-panel.png':'synthetic public placeholder'};for(const [name,value]of Object.entries(files)){const p='/out/'+name;f.mkdirSync(require('path').dirname(p),{recursive:true});f.writeFileSync(p,value);f.utimesSync(p,86400,86400);if(name.endsWith('.js'))for(const [suffix,data]of[['gz',z.gzipSync(value)],['br',z.brotliCompressSync(value)]]){f.writeFileSync(p+'.'+suffix,data);f.utimesSync(p+'.'+suffix,86400,86400);}}`;
 execFileSync('docker',['run','--rm','--network','none','--read-only','--entrypoint','node','-v',volume+':/out',identity.worker,'-e',program],{stdio:'pipe'});}
 try{
  await ready();assert.equal(sql('SELECT count(*)FROM asset;'),'0');const credentials=JSON.parse(fs.readFileSync(state+'/admin.json'));secrets.push(credentials.password);admin=(await api('POST','/api/auth/login',201,credentials,null)).value.accessToken;secrets.push(admin);
  const password=randomBytes(24).toString('hex');secrets.push(password);const login={email:runID+'@example.invalid',name:'Web 1970',password};user=(await api('POST','/api/admin/users',201,login,admin)).value;token=(await api('POST','/api/auth/login',201,login,null)).value.accessToken;secrets.push(token);
  fs.writeFileSync(output+'/owned-fixtures.json',JSON.stringify({runID,volume,userID:user.id,assetID},null,2));
  sql(`INSERT INTO asset(id,"ownerId",type,"originalPath","originalFileName","fileCreatedAt","fileModifiedAt","localDateTime",checksum,"checksumAlgorithm",visibility)VALUES(${quote(assetID)},${quote(user.id)},'IMAGE',${quote('/data/'+runID+'/never-written.jpg')},'source1970.jpg','1970-01-02','1970-01-02','1970-01-02',decode('${createHash('sha1').update(assetID).digest('hex')}','hex'),'sha1','timeline');INSERT INTO asset_exif("assetId")VALUES(${quote(assetID)});`);
  for(const [name,ids]of[[`Album <1970> & "safe"`,[assetID]],['Empty 1970',[]]]){const album=(await api('POST','/api/albums',201,{albumName:name,assetIds:ids})).value;albums.push(album.id);}
  for(let n=0;n<5;n++){const body=n>=3?{type:'ALBUM',albumId:albums[n-3]}:{type:'INDIVIDUAL',assetIds:[assetID]};Object.assign(body,{description:`Synthetic <share> & "safe" ' 1970`,slug:runID+'-'+n});if(n===1)body.password='synthetic-password';if(n===2)body.expiresAt='1970-01-03T00:00:00.000Z';const link=(await api('POST','/api/shared-links',201,body)).value;links.push(link.id);sql(`UPDATE shared_link SET key=decode('${keyBytes[n].toString('hex')}','hex')WHERE id=${quote(link.id)}AND"userId"=${quote(user.id)};`);}
  createVolume();configured=true;await configure();
  for(const path of['/','/auth/login','/photos','/albums/'+assetID,'/unknown-route','/.hidden','/missing.js','/%2e%2e/private.txt','/directory/'])await raw('html-'+path,'GET',path,200,{Accept:'text/html'});
  for(const [label,method,path,status,headers]of[
   ['html-head','HEAD','/auth/login',200,{Accept:'text/html'}],['html-json-rejected','GET','/auth/login',406,{Accept:'application/json'}],['html-zero-rejected','GET','/auth/login',406,{Accept:'text/html;q=0,*/*;q=1'}],
   ['api-prefix-unchanged','GET','/api/not-implemented',404,{Accept:'text/html'}],['favicon-not-html','GET','/favicon.ico',404,{Accept:'text/html'}],
   ['static-text','GET','/plain.txt',200,{}],['static-head','HEAD','/plain.txt',200,{}],['static-post','POST','/plain.txt',200,{}],['static-extensionless','GET','/directory/',200,{}],['static-wellknown','GET','/.well-known/test.json',200,{}],
   ['range-basic','GET','/plain.txt',206,{Range:'bytes=2-4'}],['range-zero','GET','/plain.txt',206,{Range:'bytes=0-0'}],['range-suffix','GET','/plain.txt',206,{Range:'bytes=-3'}],['range-past-end','GET','/_app/immutable/fixture.js',416,{Range:'bytes=9999-'}],
   ['immutable','GET','/_app/immutable/fixture.js',200,{}],['static-date-ignored','GET','/plain.txt',200,{'If-Modified-Since':'Fri, 01 Jan 2100 00:00:00 GMT'}],
  ])await raw(label,method,path,status,headers);
  for(const encoding of['identity','gzip','br','gzip, br','br;q=0,gzip;q=1','GZIP','brotli'])await raw('encoding-'+encoding,'GET','/asset.js',200,{'Accept-Encoding':encoding});
  const staticFile=await raw('etag-source','GET','/plain.txt',200);await raw('static-304','GET','/plain.txt',304,{'If-None-Match':staticFile.headers.etag});await raw('static-strong-mismatch','GET','/plain.txt',200,{'If-None-Match':staticFile.headers.etag.replace('W/','')});
  const html=await raw('html-etag-source','GET','/auth/login',200,{Accept:'text/html'});await raw('html-304','GET','/auth/login',304,{Accept:'text/html','If-None-Match':html.headers.etag});
  await raw('html-etag-priority','GET','/auth/login',304,{Accept:'text/html','If-None-Match':html.headers.etag,'If-Modified-Since':'synthetic-invalid'});
  for(let n=0;n<5;n++){await raw('share-key-'+n,'GET','/share/'+keyBytes[n].toString('base64url'),n===2?404:200,{Accept:'text/html'});await raw('share-slug-'+n,'GET','/s/'+runID+'-'+n,n===2?404:200,{Accept:'text/html'});}
  await raw('share-invalid','GET','/share/synthetic-invalid',404,{Accept:'text/html'});await raw('share-query','GET','/share/'+keyBytes[0].toString('base64url')+'?x=1',404,{Accept:'text/html'});
  oldConfig=(await api('GET','/api/system-config',200,undefined,admin)).value;configChanged=true;await api('PUT','/api/system-config',200,{...oldConfig,server:{...oldConfig.server,externalDomain:'https://configured.example.invalid/path'}},admin);await raw('share-configured-origin','GET','/share/'+keyBytes[0].toString('base64url'),200,{Accept:'text/html'});await api('PUT','/api/system-config',200,oldConfig,admin);configChanged=false;
  // 直接对端来自当前内部网络网关；显式精确IP/CIDR配置只信任本轮隔离网络，未信任配置使用文档保留地址。
  const network=JSON.parse(execFileSync('docker',['network','inspect',identity.project+'_default']))[0].IPAM.Config[0];
  for(const [profile,setting,trusted]of[['default','',true],['untrusted','203.0.113.10',false],['exact',network.Gateway,true],['subnet',network.Subnet,true]]){
   proxySetting=setting;await configure();
   for(const [label,headers]of[
    ['https',{'X-Forwarded-Proto':'https','X-Forwarded-Host':'public.example.invalid:8443'}],
    ['first-values',{'X-Forwarded-Proto':'https, http','X-Forwarded-Host':'public.example.invalid:8443, ignored.example.invalid'}],
    ['first-http',{'X-Forwarded-Proto':'http, https','X-Forwarded-Host':'public.example.invalid'}],
    ['uppercase',{'X-Forwarded-Proto':'HTTPS','X-Forwarded-Host':'public.example.invalid'}],
    ['host-only',{'X-Forwarded-Host':'public.example.invalid'}],
    ['proto-only',{'X-Forwarded-Proto':'https'}],
    ['forged-client',{'X-Forwarded-For':'127.0.0.1','X-Forwarded-Proto':'https','X-Forwarded-Host':'public.example.invalid'}],
   ])await raw('proxy-'+profile+'-'+label,'GET','/share/'+keyBytes[0].toString('base64url'),200,{Accept:'text/html',...headers});
   for(const protocol of['https','https, http','http, https','HTTPS']){
    for(const [kind,path,body,count]of[['password','/api/auth/login',login,3],['share','/api/shared-links/login?key='+keyBytes[1].toString('base64url'),{password:'synthetic-password'},1]]){
    const response=await api('POST',path,201,body,null,{'X-Forwarded-Proto':protocol,'X-Forwarded-For':'127.0.0.1'});
    const cookies=response.headers.getSetCookie().map(value=>{const parts=value.split(';').map(v=>v.trim());return{name:parts[0].split('=')[0],secure:parts.includes('Secure'),httpOnly:parts.includes('HttpOnly'),sameSite:parts.find(v=>v.startsWith('SameSite=')),path:parts.find(v=>v.startsWith('Path='))};});
    proxyCookies.push({profile,kind,protocol,cookies});fs.writeFileSync(output+'/proxy-cookies.json',JSON.stringify(proxyCookies,null,2));
    assert.equal(cookies.length,count);assert(cookies.every(value=>value.secure===(trusted&&protocol.split(',')[0]==='https')),'Proxy cookie Secure mismatch: '+profile+' '+kind+' '+protocol);
    }
   }
  }
  proxySetting=undefined;await configure();
  // 与既有维护专项一致，先暂停独立worker，避免本轮页面测试让原参照worker自行进入另一套维护生命周期。
  execFileSync('docker',['stop','-t','15',identity.project+'-worker-1'],{stdio:'pipe'});workerStopped=true;
  const maintenance=await api('POST','/api/admin/maintenance',201,{action:'start'},admin);cookie=maintenance.headers.get('set-cookie').split(';')[0];secrets.push(cookie);entered=true;await ready(true);
  for(const [label,method,path,status,headers]of[['maintenance-login-redirect','GET','/auth/login?x=1',302,{Accept:'text/html'}],['maintenance-text-redirect','GET','/photos',302,{Accept:'text/plain'}],['maintenance-page','GET','/maintenance',200,{Accept:'application/json'}],['maintenance-page-head','HEAD','/maintenance',404,{}],['maintenance-static','GET','/plain.txt',200,{}]])await raw(label,method,path,status,headers);
  // 维护路由和前缀通配层都先校验URI；合法未知路径才进入Express最终HTML，不把URI错误误当404。
  for(const method of['GET','HEAD']){
   await raw('maintenance-uri-param-'+method,method,'/api/admin/database-backups/%FF',400,{Accept:'application/json'});
   await raw('maintenance-uri-unknown-'+method,method,'/api/unknown/%FF',400,{Accept:'application/json'});
   await raw('maintenance-uri-valid-unknown-'+method,method,'/api/unknown/valid',404,{Accept:'application/json'});
  }
  for(const [label,method,path,body,status,extra]of[
   ['maintenance-api-malformed','GET','/api/server/ping',Buffer.from('{'),400,{}],
   ['maintenance-web-malformed','GET','/maintenance',Buffer.from('{'),400,{}],
   ['maintenance-redirect-malformed','GET','/photos',Buffer.from('{'),400,{}],
   ['maintenance-api-head-implicit','HEAD','/api/server/ping',Buffer.from('{}'),200,{}],
   ['maintenance-api-head-malformed','HEAD','/api/server/ping',Buffer.from('{'),400,{}],
   ['maintenance-gzip-malformed','GET','/maintenance',zlib.gzipSync('{'),400,{'Content-Encoding':'gzip'}],
   ['maintenance-form-limit','GET','/maintenance',Buffer.from(Array(1001).fill('a=1').join('&')),500,{'Content-Type':'application/x-www-form-urlencoded'}],
   ['maintenance-form-valid','GET','/api/server/ping',Buffer.from('a=1&a=2'),200,{'Content-Type':'application/x-www-form-urlencoded'}],
  ])await raw(label,method,path,status,{'Content-Type':'application/json',...extra},body);
  await api('POST','/api/admin/maintenance',201,{action:'end'},null,{Cookie:cookie});entered=false;await ready();execFileSync('docker',['start',identity.project+'-worker-1'],{stdio:'pipe'});workerStopped=false;await raw('normal-after-maintenance','GET','/auth/login',200,{Accept:'text/html'});
 }catch(e){failure=redact(e.stack??e.message);}
 finally{try{
  if(entered){await ready(true);await api('POST','/api/admin/maintenance',201,{action:'end'},null,{Cookie:cookie});await ready();}
  if(workerStopped){execFileSync('docker',['start',identity.project+'-worker-1'],{stdio:'pipe'});workerStopped=false;}
  if(configChanged)await api('PUT','/api/system-config',200,oldConfig,admin);
  for(const id of links)await api('DELETE','/api/shared-links/'+id,204);for(const id of albums)await api('DELETE','/api/albums/'+id,204);
  if(user){sql(`DELETE FROM asset WHERE id=${quote(assetID)}AND"ownerId"=${quote(user.id)}AND"originalPath"=${quote('/data/'+runID+'/never-written.jpg')};`);await api('DELETE','/api/admin/users/'+user.id,200,{force:true},admin);const end=Date.now()+30000;while(sql(`SELECT count(*)FROM "user"WHERE id=${quote(user.id)};`)!=='0'){assert(Date.now()<end,'User cleanup timeout');await new Promise(resolve=>setTimeout(resolve,100));}}
  if(configured)await configure(true);if(volumeCreated){const v=JSON.parse(execFileSync('docker',['volume','inspect',volume]))[0];assert.equal(v.Labels['unimich.test.run'],runID);execFileSync('docker',['volume','rm',volume],{stdio:'pipe'});}
  if(admin)await api('POST','/api/auth/logout',200,undefined,admin);assert.equal(sql('SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM shared_link),(SELECT count(*)FROM album),(SELECT count(*)FROM "user"WHERE"isAdmin"=false);'),'0|0|0|0');archive();cleanup={ownedRowsUsersAlbumsSharesRemoved:true,publicFixtureVolumeRemoved:true,composeAndModeRestored:true};
 }catch(e){failure??=redact(e.stack??e.message);cleanup={retainedForReconciliation:true};}
 const summary={runID,apiImage:identity.api,passed:!failure,requests:records.length,failure,cleanup,generationsArchived:generation,evidence:output};fs.writeFileSync(output+'/summary.json',JSON.stringify(summary,null,2));results.push(summary);}
 if(failure)break;
}
console.log(JSON.stringify({runID,results},null,2));if(results.length!==states.length||results.some(v=>!v.passed))process.exitCode=1;
