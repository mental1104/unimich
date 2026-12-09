/** 在离线PG/原工具容器上比较人物缩略图真实业务/文件；原片、人物和目录全部合成，核验资源清理。 */
import assert from'node:assert/strict';
import{execFileSync}from'node:child_process';
import{randomBytes}from'node:crypto';
import{mkdirSync}from'node:fs';
import{dirname,resolve}from'node:path';
import{fileURLToPath}from'node:url';
import{setTimeout}from'node:timers/promises';
import{prepareWorkerThumbnailsNative}from'./worker-thumbnails-native-build.mjs';
const root=resolve(dirname(fileURLToPath(import.meta.url)),'../../..'),build=resolve(root,'build');mkdirSync(resolve(build,'go-worker-tmp'),{recursive:true});const native=prepareWorkerThumbnailsNative(root,build);
execFileSync(process.env.GO||'go',['-C',resolve(root,'server'),'test','-c','-o',resolve(build,'worker-thumbnails-person.test'),'./internal/adapters/postgres'],{env:{...process.env,CGO_ENABLED:'0',GOTMPDIR:resolve(build,'go-worker-tmp')},stdio:'inherit'});
/** docker 按参数数组执行固定命令，失败保留stderr，不通过shell拼接。 */
function docker(args){return execFileSync('docker',args,{encoding:'utf8',maxBuffer:8*1024*1024});}
/** image 固定本机镜像ID，不拉取变化远端标签。 */
function image(name){return JSON.parse(docker(['image','inspect',name]))[0].Id;}
const images={postgres:image('postgres:16-alpine'),node:image('unimich-worker:lean-20261207-r318')},owner='unimich-worker-thumbnails-person-'+randomBytes(6).toString('hex'),database='unimich_worker_test_'+randomBytes(6).toString('hex'),owned=[];
/** create 记录随机name的本轮所有权；仅启动专属测试库/空闲工具容器。 */
function create(name,args){docker(['create','--name',name,'--label','com.unimich.thumbnails-person-test='+owner,'--no-healthcheck',...args]);owned.push(name);}
try{const pg=owner+'-pg',node=owner+'-node',url='postgres://postgres@127.0.0.1/'+database+'?sslmode=disable';create(pg,['--network','none','--tmpfs','/var/lib/postgresql/data:size=256m','-e','POSTGRES_HOST_AUTH_METHOD=trust','-e','POSTGRES_DB='+database,images.postgres]);create(node,['--network','container:'+pg,'-e','UNIMICH_WORKER_THUMBNAILS_PERSON_TEST=isolated','--entrypoint','sh',images.node,'-c','sleep infinity']);docker(['cp',native.binary,node+':/tmp/unimich-profile-image']);docker(['cp',resolve(build,'worker-thumbnails-person.test'),node+':/tmp/worker-thumbnails-person.test']);docker(['cp',resolve(root,'server/test/compatibility/worker-thumbnails-person-fixture.cjs'),node+':/tmp/worker-thumbnails-person-fixture.cjs']);docker(['start',pg]);docker(['start',node]);let ready=false;for(let i=0;i<80;i++){try{docker(['exec',pg,'pg_isready','-h','127.0.0.1','-U','postgres','-d',database]);ready=true;break;}catch{await setTimeout(250);}}assert(ready,'Dedicated PostgreSQL not ready');const details=JSON.parse(docker(['inspect',pg]))[0];assert.equal(details.HostConfig.NetworkMode,'none');assert.equal(Object.keys(details.HostConfig.PortBindings||{}).length,0);console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-thumbnails-person-fixture.cjs']).trim());docker(['cp',node+':/tmp/worker-thumbnails-person-original.json',resolve(build,'worker-thumbnails-person-original.json')]);console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-thumbnails-person-fixture.cjs','validate-go']).trim());}
finally{const errors=[];for(const name of owned.reverse()){try{const details=JSON.parse(docker(['inspect',name]))[0];assert.equal(details.Config.Labels['com.unimich.thumbnails-person-test'],owner);docker(['rm','--force','--volumes',name]);assert(!docker(['ps','-a','--filter','name=^/'+name+'$','--format','{{.Names}}']).trim());}catch(error){errors.push(error);}}if(errors.length)throw new AggregateError(errors,'Person thumbnail cleanup failed');}
console.log(JSON.stringify({kind:'worker_person_thumbnail_differential',images,native,cases:16,typescriptBusinessCalls:16,goBusinessCalls:16,totalBusinessCalls:32,independentNodeChecks:16,realPostgreSQL:true,realFiles:true,realLibvips:true,realSharpReference:true,realExifTool:true,cleanup:'verified',productionMediaTouched:false,fullQueueAcceptance:false}));
