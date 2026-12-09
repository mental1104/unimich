/**
 * 原用户删除检查与 Go 生成器的真实 SQL/BullMQ 一次批量任务对照；GO 可指定工具链。
 * 只用本地冻结镜像、随机专属库、私有 loopback 和 tmpfs，无生产队列/媒体/宿主端口。
 * 生成 build/worker-user-check-original.json 供独立 Go 客户端回读，finally 核验本轮容器清理。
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
execFileSync(process.env.GO||'go',['-C',resolve(root,'server'),'test','-c','-o',resolve(build,'worker-user-check.test'),'./internal/adapters/postgres'],{env:{...process.env,CGO_ENABLED:'0',GOTMPDIR:resolve(build,'go-worker-tmp')},stdio:'inherit'});
/** docker 以固定参数执行命令，返回文本；失败保留退出码，不经 shell 拼接。 */
function docker(args){return execFileSync('docker',args,{encoding:'utf8',maxBuffer:16*1024*1024,stdio:['ignore','pipe','pipe']});}
/** image 固定本地镜像 ID，不拉取变化的远端标签。 */
function image(name){return JSON.parse(docker(['image','inspect',name]))[0].Id;}
const images={postgres:image('postgres:16-alpine'),node:image('unimich-worker:lean-20261207-r318'),valkey:image('valkey/valkey:9-alpine')};
const owner='unimich-worker-user-check-'+randomBytes(6).toString('hex'),database='unimich_worker_test_'+randomBytes(6).toString('hex'),owned=[];
/** create 记录 name 的本轮所有权；args 明确网络和入口，禁止启动原 TS worker。 */
function create(name,args){docker(['create','--name',name,'--label','com.unimich.user-check-test='+owner,'--no-healthcheck',...args]);owned.push(name);}
try{
 const pg=owner+'-pg',redis=owner+'-redis',node=owner+'-node',url='postgres://postgres@127.0.0.1/'+database+'?sslmode=disable';
 create(pg,['--network','none','--memory','512m','--tmpfs','/var/lib/postgresql/data:size=256m','-e','POSTGRES_HOST_AUTH_METHOD=trust','-e','POSTGRES_DB='+database,images.postgres]);
 create(redis,['--network','container:'+pg,'--memory','128m',images.valkey,'valkey-server','--save','','--appendonly','no']);
 create(node,['--network','container:'+pg,'-e','UNIMICH_WORKER_USER_CHECK_TEST=isolated','--entrypoint','sh',images.node,'-c','sleep infinity']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-user-check-fixture.cjs'),node+':/tmp/worker-user-check-fixture.cjs']);
 docker(['start',pg]);docker(['start',redis]);docker(['start',node]);
 let ready=false;for(let attempt=0;attempt<80;attempt++){try{docker(['exec',pg,'pg_isready','-h','127.0.0.1','-U','postgres','-d',database]);ready=true;break;}catch{await setTimeout(250);}}assert(ready,'Test PostgreSQL not ready');
 const details=JSON.parse(docker(['inspect',pg]))[0];assert.equal(details.HostConfig.NetworkMode,'none');assert.equal(Object.keys(details.HostConfig.PortBindings||{}).length,0);
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-user-check-fixture.cjs']).trim());
 docker(['cp',node+':/tmp/worker-user-check-original.json',resolve(build,'worker-user-check-original.json')]);
 docker(['cp',resolve(build,'worker-user-check-original.json'),pg+':/tmp/worker-user-check-original.json']);
 docker(['cp',resolve(build,'worker-user-check.test'),pg+':/tmp/worker-user-check.test']);
 for(let index=0;index<12;index++){
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-user-check-fixture.cjs','prepare',String(index)]).trim());
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,'-e','UNIMICH_WORKER_USER_CHECK_REFERENCE=/tmp/worker-user-check-original.json','-e','UNIMICH_WORKER_USER_CHECK_TEST=isolated','-e','UNIMICH_WORKER_USER_CHECK_CASE='+index,pg,'/tmp/worker-user-check.test','-test.run','^TestWorkerUserCheckProtocolCase$','-test.v']).trim());
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-user-check-fixture.cjs','check',String(index)]).trim());
 }
}finally{
 const errors=[];for(const name of owned.reverse()){try{const details=JSON.parse(docker(['inspect',name]))[0];assert.equal(details.Config.Labels['com.unimich.user-check-test'],owner,'Refusing to remove foreign container');docker(['rm','--force','--volumes',name]);assert(!docker(['ps','-a','--filter','name=^/'+name+'$','--format','{{.Names}}']).trim());}catch(error){errors.push(error);}}
 if(errors.length)throw new AggregateError(errors,'Worker user check cleanup failed');
}
console.log(JSON.stringify({kind:'worker_user_check_sql_bulk_protocol',images,cases:12,steps:24,independentNodeChecks:12,cleanup:'verified',mediaTouched:false,fullQueueAcceptance:false}));
