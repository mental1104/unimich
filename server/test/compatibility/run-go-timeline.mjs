/** 通过独立 HTTP 客户端验证时间轴月桶、平行数组、伙伴和分享范围；只接受归属明确的隔离栈。 */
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
const runID=`timeline1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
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
 records.push({label,method,path:path.replace(/([?&](?:key|sessionKey|apiKey)=)[^&]*/g,'$1<redacted>'),status:response.status,expectedStatus:status,result:response.status===status?'passed':'failed',bytes:bytes.length,response:redact(value)});
 writeFileSync(resolve(output,'http.json'),JSON.stringify(records,null,2));
 assert.equal(response.status,status,`${label}: unexpected status`);
 if(status===204)assert.equal(bytes.length,0);
 return {body:value,headers:response.headers};
}

/** 对专属 database 容器执行 sql，返回纯文本；调用者只拼接已验证的测试 UUID 或摘要十六进制。
 * 此入口只读核验本轮持久化及清理终态，不作为业务写 API 的替代。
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
async function metadata(id,ownerID){const deadline=Date.now()+60000;while(true){const rows=JSON.parse(sql(`BEGIN READ ONLY; SELECT COALESCE(json_agg(json_build_object('id',a.id,'width',a.width,'height',a.height,'state',t.status,'attempts',t.attempts,'thumbnail',f.path,'size',e."fileSizeInByte")),'[]'::json) FROM asset a JOIN fork_asset_task_status t ON t."assetId"=a.id AND t."taskName"='metadata-extraction' LEFT JOIN asset_exif e ON e."assetId"=a.id LEFT JOIN asset_file f ON f."assetId"=a.id AND f.type='thumbnail' AND NOT f."isEdited" WHERE a.id=${uuid(id)} AND a."ownerId"=${uuid(ownerID)}; COMMIT;`));const row=rows[0];assert(row?.state!=='failed',JSON.stringify(row));if(row?.state==='completed'){assert.equal(sql("SELECT count(*) FROM asset WHERE id="+uuid(id)+" AND \"fileCreatedAt\">='1970-01-01T00:00:00Z' AND \"fileCreatedAt\"<'1971-01-01T00:00:00Z';"),'1','Worker media timestamp must remain in 1970');return row};assert(Date.now()<deadline,'Original worker did not complete actual metadata');await new Promise(resolve=>setTimeout(resolve,300));}}


try{
 const creds=JSON.parse(readFileSync(resolve(state,'admin.json'),'utf8'));adminToken=(await request('admin-login','POST','/api/auth/login',201,creds)).body.accessToken;
 const actors=[];for(const name of ['a','b']){const credentials={email:runID+'-'+name+'@example.invalid',password:randomBytes(20).toString('hex'),name,shouldChangePassword:false};const u=(await request('create-'+name,'POST','/api/admin/users',201,credentials,adminToken)).body;users.push({id:u.id});actors.push({...((await request('login-'+name,'POST','/api/auth/login',201,credentials)).body),id:u.id});}const [a,b]=actors;const buckets='/api/timeline/buckets',bucket='/api/timeline/bucket?timeBucket=1970-01-01';
 assert.deepEqual((await request('empty-counts','GET',buckets,200,undefined,a.accessToken)).body,[]);const empty=(await request('empty-bucket','GET',bucket,200,undefined,a.accessToken)).body;for(const value of Object.values(empty))assert.deepEqual(value,[]);
 const media=[];for(const [name,actor,visibility,date]of [['first',a,'timeline','1970-01-02'],['second',a,'timeline','1970-02-03'],['archive',a,'archive','1970-01-02'],['hidden',a,'hidden','1970-01-02'],['locked',a,'locked','1970-01-02'],['other',b,'timeline','1970-01-02']]){const bytes=Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:DateTimeOriginal="'+date+'T12:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="96" height="64" fill="blue"/><desc>timeline-'+name+'</desc></svg>');const v=await upload('upload-'+name,actor.accessToken,bytes,name+'.svg',201,{visibility});assets.push(v.id);await metadata(v.id,actor.id);media.push({id:v.id,bytes,actor,name});}const [first,second,archive,hidden,locked,other]=media;
 assert.deepEqual((await request('default-counts','GET',buckets,200,undefined,a.accessToken)).body,[{timeBucket:'1970-02-01',count:1},{timeBucket:'1970-01-01',count:2}]);assert.deepEqual((await request('ascending-counts','GET',buckets+'?order=asc',200,undefined,a.accessToken)).body.map(x=>x.timeBucket),['1970-01-01','1970-02-01']);
 const jan=(await request('january','GET',bucket,200,undefined,a.accessToken)).body;assert.deepEqual(jan.id,[first.id,archive.id]);assert(jan.ratio.every(x=>x===1.5));for(const array of Object.values(jan))assert.equal(array.length,2);assert.equal('stack'in jan,false);assert.equal('latitude'in jan,false);assert.equal('city'in jan,true);assert(jan.localOffsetHours.every(x=>x===0));
 assert.deepEqual((await request('leading-plus','GET','/api/timeline/bucket?timeBucket=%2B1970-01-01',200,undefined,a.accessToken)).body,jan);
 assert.deepEqual((await request('timeline-only','GET',bucket+'&visibility=timeline',200,undefined,a.accessToken)).body.id,[first.id]);assert.deepEqual((await request('hidden-only','GET',bucket+'&visibility=hidden',200,undefined,a.accessToken)).body.id,[hidden.id]);await request('locked-requires-pin','GET',bucket+'&visibility=locked',401,undefined,a.accessToken);
 await request('pin-set','POST','/api/auth/pin-code',204,{pinCode:'246810'},a.accessToken);await request('pin-unlock','POST','/api/auth/session/unlock',204,{pinCode:'246810'},a.accessToken);assert.deepEqual((await request('locked-unlocked','GET',bucket+'&visibility=locked',200,undefined,a.accessToken)).body.id,[locked.id]);
 await request('location-first','PUT','/api/assets/'+first.id,200,{latitude:10,longitude:179},a.accessToken);await request('location-archive','PUT','/api/assets/'+archive.id,200,{latitude:10,longitude:-179},a.accessToken);
 const geo=(await request('coordinates','GET',bucket+'&withCoordinates=true',200,undefined,a.accessToken)).body;assert.deepEqual(geo.latitude,[10,10]);assert.deepEqual(geo.longitude,[179,-179]);assert.deepEqual((await request('bbox-standard','GET',bucket+'&bbox=170,0,180,20',200,undefined,a.accessToken)).body.id,[first.id]);assert.deepEqual((await request('bbox-antimeridian','GET',bucket+'&bbox=170,0,-170,20',200,undefined,a.accessToken)).body.id,[first.id,archive.id]);
 assert.deepEqual((await request('bbox-counts','GET',buckets+'?bbox=170,0,-170,20',200,undefined,a.accessToken)).body,[{timeBucket:'1970-01-01',count:2}]);
 await request('explicit-stranger-user','GET',buckets+'?userId='+a.id,400,undefined,b.accessToken);await request('partner-create','POST','/api/partners',201,{sharedWithId:b.id},a.accessToken);assert.equal((await request('direct-partner-user','GET',buckets+'?userId='+a.id,200,undefined,b.accessToken)).body.reduce((n,x)=>n+x.count,0),2);
 assert.deepEqual((await request('partners-off','GET',buckets+'?withPartners=true',200,undefined,b.accessToken)).body,[{timeBucket:'1970-01-01',count:1}]);await request('partner-timeline-on','PUT','/api/partners/'+a.id,200,{inTimeline:true},b.accessToken);assert.equal((await request('partners-on','GET',buckets+'?withPartners=true',200,undefined,b.accessToken)).body.reduce((n,x)=>n+x.count,0),3);await request('partner-private-false-favorite','GET',buckets+'?withPartners=true&isFavorite=false',400,undefined,b.accessToken);await request('partner-archive-denied','GET',buckets+'?userId='+a.id+'&visibility=archive',400,undefined,b.accessToken);
 const album=(await request('album-create','POST','/api/albums',201,{albumName:runID,assetIds:[first.id,second.id,archive.id,hidden.id],albumUsers:[{userId:b.id,role:'viewer'}]},a.accessToken)).body;assert.equal((await request('album-buckets','GET',buckets+'?albumId='+album.id,200,undefined,b.accessToken)).body.reduce((n,x)=>n+x.count,0),3);
 await request('album-like','POST','/api/activities',201,{albumId:album.id,assetId:first.id,type:'like'},a.accessToken);assert.deepEqual((await request('album-like-any','GET',bucket+'&albumId='+album.id+'&albumLike=any',200,undefined,b.accessToken)).body.id,[first.id]);assert.deepEqual((await request('album-like-mine','GET',bucket+'&albumId='+album.id+'&albumLike=mine',200,undefined,b.accessToken)).body.id,[]);await request('like-without-album','GET',buckets+'?albumLike=any',400,undefined,a.accessToken);
 const link=(await request('share-create','POST','/api/shared-links',201,{type:'ALBUM',albumId:album.id,allowDownload:false,showMetadata:false},a.accessToken)).body;const share=(await request('share-bucket-hidden-metadata','GET',bucket+'&albumId='+album.id+'&key='+encodeURIComponent(link.key)+'&withCoordinates=true',200)).body;assert.deepEqual(share.id,[first.id,archive.id]);for(const name of ['latitude','longitude','city','country'])assert.equal(name in share,false);await request('share-no-album','GET',buckets+'?key='+encodeURIComponent(link.key),400);await request('share-like-denied','GET',bucket+'&albumId='+album.id+'&key='+encodeURIComponent(link.key)+'&albumLike=any',400);
 const tag=(await request('tag-create','POST','/api/tags',201,{name:runID},a.accessToken)).body;await request('tag-associate','PUT','/api/tags/'+tag.id+'/assets',200,{ids:[first.id]},a.accessToken);assert.deepEqual((await request('tag-filter','GET',bucket+'&tagId='+tag.id,200,undefined,a.accessToken)).body.id,[first.id]);await request('tag-deny-other','GET',buckets+'?tagId='+tag.id,400,undefined,b.accessToken);
 const stack=(await request('stack-create','POST','/api/stacks',201,{assetIds:[first.id,second.id]},a.accessToken)).body;assert.deepEqual((await request('stack-counts','GET',buckets+'?withStacked=true',200,undefined,a.accessToken)).body,[{timeBucket:'1970-01-01',count:2}]);const stacked=(await request('stack-detail','GET',bucket+'&withStacked=true',200,undefined,a.accessToken)).body;assert.deepEqual(stacked.stack,[[stack.id,'2'],null]);
 const secondary=(await request('secondary-album','POST','/api/albums',201,{albumName:runID+'-secondary',assetIds:[second.id]},a.accessToken)).body;assert.deepEqual((await request('secondary-counts-difference','GET',buckets+'?albumId='+secondary.id+'&withStacked=true',200,undefined,a.accessToken)).body,[]);const secondaryBucket=(await request('secondary-detail-difference','GET','/api/timeline/bucket?timeBucket=1970-02-01&albumId='+secondary.id+'&withStacked=true',200,undefined,a.accessToken)).body;assert.deepEqual(secondaryBucket.id,[second.id]);assert.deepEqual(secondaryBucket.stack,[[stack.id,'1']]);
 const created=(await request('created-at-counts','GET',buckets+'?orderBy=createdAt',200,undefined,a.accessToken)).body;assert.equal(created.length,1);assert.equal(created[0].count,3);assert.equal((await request('created-at-bucket','GET','/api/timeline/bucket?orderBy=createdAt&timeBucket='+created[0].timeBucket,200,undefined,a.accessToken)).body.id.length,3);
 await request('anonymous-counts','GET',buckets,401);await request('anonymous-bucket','GET',bucket,401);for(const suffix of ['withStacked=TRUE','order=bad','bbox=181,0,0,1','bbox=0,10,1,0','bbox=a,b,c,d'])await request('invalid-'+suffix,'GET',buckets+'?'+suffix,400,undefined,a.accessToken);await request('missing-bucket','GET','/api/timeline/bucket',400,undefined,a.accessToken);await request('invalid-sql-date','GET','/api/timeline/bucket?timeBucket=invalid',500,undefined,a.accessToken);
 protocolEvidence.push({kind:'HTTP timeline monthly counts and parallel arrays; owner/PIN, partners, album likes, tags, antimeridian bbox, metadata-hidden sharing and original stack count/detail difference',realHTTPMedia:6,fixtures:'HTTP-created XMP 1970 media; read-only post-worker year assertion',pending:'Face/group filters, missing EXIF, trash/deletion races, full DTO errors and complete contracts remain unverified'});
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
   cleanup={method:'HTTP deletion -> BullMQ -> original TypeScript worker; read-only database terminal check',remainingUsers:remaining};
   assert.equal(cleanup.remainingUsers,0);assert.equal(sql(`SELECT count(*) FROM asset WHERE "ownerId" IN (${ids});`),'0');for(const user of users){const result=execFileSync('docker',['exec',`${identity.project}-worker-1`,'sh','-c','test ! -d "$1" || find "$1" -type f','fixture-check','/data/upload/'+user.id],{encoding:'utf8'}).trim();assert.equal(result,'');}cleanup.remainingAssets=0;cleanup.remainingOriginalFiles=[];
  }
 }catch(error){failure??={message:error.message};cleanup={error:error.message};}
 const summary={kind:'partial_timeline_http_evidence',apiImage:identity.api,runID,requests:records.length,passed:records.filter(r=>r.result==='passed').length,failed:records.filter(r=>r.result==='failed').length,assertionsPassed:!failure,failure,cleanup,protocolEvidence,scope:'Timeline subset; face/group filters, trash terminal races, missing EXIF and complete DTO errors remain unverified',evidence:output};
 writeFileSync(resolve(output,'summary.json'),JSON.stringify(summary,null,2));
 console.log(JSON.stringify(summary,null,2));if(failure)process.exitCode=1;
}
