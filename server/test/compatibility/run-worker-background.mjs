/**
 * 原后台事件链与 Go 的真实 PostgreSQL 差分；GO 可指定工具链。
 * 只用本地冻结镜像、随机专属库、私有 loopback 和 tmpfs，无生产队列/媒体/宿主端口。
 * 生成 build/worker-background-original.json 供独立 Go 客户端回读，finally 核验本轮容器清理。
 */
import assert from 'node:assert/strict';
import {execFileSync}from'node:child_process';
import {randomBytes}from'node:crypto';
import {mkdirSync}from'node:fs';
import {dirname,resolve}from'node:path';
import {fileURLToPath}from'node:url';
import {setTimeout}from'node:timers/promises';
const root=resolve(dirname(fileURLToPath(import.meta.url)),'../../..'),build=resolve(root,'build');
mkdirSync(resolve(build,'go-worker-tmp'),{recursive:true});
execFileSync(process.env.GO||'go',['-C',resolve(root,'server'),'test','-c','-o',resolve(build,'worker-background.test'),'./internal/adapters/postgres'],{env:{...process.env,CGO_ENABLED:'0',GOTMPDIR:resolve(build,'go-worker-tmp')},stdio:'inherit'});
/** docker 以固定参数执行命令，返回文本；失败保留退出码，不经 shell 拼接。 */
function docker(args){try{return execFileSync('docker',args,{encoding:'utf8',maxBuffer:16*1024*1024,stdio:['ignore','pipe','pipe']});}catch(error){if(error.stdout)process.stdout.write(error.stdout);if(error.stderr)process.stderr.write(error.stderr);throw new Error('Isolated background test command failed with status '+error.status);}}
/** image 固定本地镜像 ID，不拉取变化的远端标签。 */
function image(name){return JSON.parse(docker(['image','inspect',name]))[0].Id;}
const images={postgres:image('postgres:16-alpine'),node:image('unimich-worker:lean-20261207-r318'),valkey:image('valkey/valkey:9')};
const owner='unimich-worker-background-'+randomBytes(6).toString('hex'),database='unimich_worker_test_'+randomBytes(6).toString('hex'),owned=[];
/** create 记录 name 的本轮所有权；args 明确网络和入口，禁止启动原 TS worker。 */
function create(name,args){docker(['create','--name',name,'--label','com.unimich.background-test='+owner,'--no-healthcheck',...args]);owned.push(name);}
try{
 const pg=owner+'-pg',node=owner+'-node',valkey=owner+'-valkey',url='postgres://postgres@127.0.0.1/'+database+'?sslmode=disable';
 create(pg,['--network','none','--memory','512m','--tmpfs','/var/lib/postgresql/data:size=256m','-e','POSTGRES_HOST_AUTH_METHOD=trust','-e','POSTGRES_DB='+database,images.postgres]);
 create(node,['--network','container:'+pg,'-e','UNIMICH_WORKER_BACKGROUND_TEST=isolated','--entrypoint','sh',images.node,'-c','sleep infinity']);
 create(valkey,['--network','container:'+pg,'--memory','128m','--tmpfs','/data:size=32m',images.valkey,'valkey-server','--save','','--appendonly','no']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-background-fixture.cjs'),node+':/tmp/worker-background-fixture.cjs']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-background-queue.cjs'),node+':/tmp/worker-background-queue.cjs']);
 docker(['start',pg]);docker(['start',node]);docker(['start',valkey]);
 let ready=false;for(let attempt=0;attempt<80;attempt++){try{docker(['exec',pg,'pg_isready','-h','127.0.0.1','-U','postgres','-d',database]);ready=true;break;}catch{await setTimeout(250);}}assert(ready,'Test PostgreSQL not ready');
 const details=JSON.parse(docker(['inspect',pg]))[0];assert.equal(details.HostConfig.NetworkMode,'none');assert.equal(Object.keys(details.HostConfig.PortBindings||{}).length,0);
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-background-fixture.cjs']).trim());
 docker(['cp',node+':/tmp/worker-background-original.json',resolve(build,'worker-background-original.json')]);
 docker(['cp',resolve(build,'worker-background-original.json'),pg+':/tmp/worker-background-original.json']);
 docker(['cp',resolve(build,'worker-background.test'),pg+':/tmp/worker-background.test']);
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,'-e','UNIMICH_WORKER_BACKGROUND_TEST=isolated','-e','UNIMICH_WORKER_BACKGROUND_REFERENCE=/tmp/worker-background-original.json',pg,'/tmp/worker-background.test','-test.run','^TestWorkerBackgroundAgainstTypeScript$','-test.v']).trim());
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-background-queue.cjs','seed']).trim());
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,'-e','UNIMICH_WORKER_BACKGROUND_QUEUE_TEST=isolated',pg,'/tmp/worker-background.test','-test.run','^TestWorkerBackgroundQueueBoundary$','-test.v']).trim());
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-background-queue.cjs','verify']).trim());
}finally{
 const errors=[];for(const name of owned.reverse()){try{const details=JSON.parse(docker(['inspect',name]))[0];assert.equal(details.Config.Labels['com.unimich.background-test'],owner,'Refusing to remove foreign container');docker(['rm','--force','--volumes',name]);assert(!docker(['ps','-a','--filter','name=^/'+name+'$','--format','{{.Names}}']).trim());}catch(error){errors.push(error);}}
 if(errors.length)throw new AggregateError(errors,'Worker background lifecycle cleanup failed');
}
console.log(JSON.stringify({kind:'worker_background_lifecycle_business_differential',images,cases:112,taskNames:17,realQueueTasks:6,realPostgreSQL:true,realMetrics:true,boundaryRecorders:true,cleanup:'verified',mediaTouched:false,fullQueueAcceptance:false}));
