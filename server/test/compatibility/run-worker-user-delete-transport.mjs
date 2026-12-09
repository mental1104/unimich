/**
 * Go 用户删除用例、真实文件/Redis 广播与独立 Node 接收端核验；GO 可指定工具链。
 * 只用本地冻结镜像、随机专属库、私有 loopback 和 tmpfs，无生产队列/媒体/宿主端口。
 * 读取先前生成的 build/worker-user-delete-original.json；finally 核验本轮容器清理。
 */
import assert from 'node:assert/strict';
import {execFileSync,spawn}from'node:child_process';
import {randomBytes}from'node:crypto';
import {mkdirSync}from'node:fs';
import {dirname,resolve}from'node:path';
import {fileURLToPath}from'node:url';
import {setTimeout}from'node:timers/promises';
const root=resolve(dirname(fileURLToPath(import.meta.url)),'../../..'),build=resolve(root,'build');
mkdirSync(resolve(build,'go-worker-tmp'),{recursive:true});
execFileSync(process.env.GO||'go',['-C',resolve(root,'server'),'test','-c','-o',resolve(build,'worker-user-delete-transport.test'),'./internal/adapters/postgres'],{env:{...process.env,CGO_ENABLED:'0',GOTMPDIR:resolve(build,'go-worker-tmp')},stdio:'inherit'});
/** docker 以固定参数执行命令，返回文本；失败保留退出码，不经 shell 拼接。 */
function docker(args){return execFileSync('docker',args,{encoding:'utf8',maxBuffer:16*1024*1024,stdio:['ignore','pipe','pipe']});}
/** image 固定本地镜像 ID，不拉取变化的远端标签。 */
function image(name){return JSON.parse(docker(['image','inspect',name]))[0].Id;}
const images={postgres:image('postgres:16-alpine'),node:image('unimich-worker:lean-20261207-r318'),valkey:image('valkey/valkey:9-alpine')};
const owner='unimich-worker-user-delete-transport-'+randomBytes(6).toString('hex'),database='unimich_worker_test_'+randomBytes(6).toString('hex'),owned=[];
/** create 记录 name 的本轮所有权；args 明确网络和入口，禁止启动原 TS worker。 */
function create(name,args){docker(['create','--name',name,'--label','com.unimich.user-deletion-transport-test='+owner,'--no-healthcheck',...args]);owned.push(name);}
try{
 const pg=owner+'-pg',redis=owner+'-redis',node=owner+'-node',url='postgres://postgres@127.0.0.1/'+database+'?sslmode=disable';
 create(pg,['--network','none','--memory','512m','--tmpfs','/var/lib/postgresql/data:size=256m','-e','POSTGRES_HOST_AUTH_METHOD=trust','-e','POSTGRES_DB='+database,images.postgres]);
 create(redis,['--network','container:'+pg,'--memory','128m',images.valkey,'valkey-server','--save','','--appendonly','no']);
 create(node,['--network','container:'+pg,'-e','UNIMICH_WORKER_USER_DELETION_TRANSPORT=isolated','--entrypoint','sh',images.node,'-c','sleep infinity']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-user-delete-transport.cjs'),node+':/tmp/worker-user-delete-transport.cjs']);
 docker(['start',pg]);docker(['start',redis]);docker(['start',node]);
 let ready=false;for(let attempt=0;attempt<80;attempt++){try{docker(['exec',pg,'pg_isready','-h','127.0.0.1','-U','postgres','-d',database]);ready=true;break;}catch{await setTimeout(250);}}assert(ready,'Test PostgreSQL not ready');
 const details=JSON.parse(docker(['inspect',pg]))[0];assert.equal(details.HostConfig.NetworkMode,'none');assert.equal(Object.keys(details.HostConfig.PortBindings||{}).length,0);
 docker(['cp',resolve(build,'worker-user-delete-original.json'),node+':/tmp/worker-user-delete-original.json']);
 docker(['cp',resolve(build,'worker-user-delete-original.json'),pg+':/tmp/worker-user-delete-original.json']);
 docker(['cp',resolve(build,'worker-user-delete-transport.test'),pg+':/tmp/worker-user-delete-transport.test']);
 const results=await Promise.allSettled([
 dockerAsync(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-user-delete-transport.cjs']),
 dockerAsync(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,'-e','UNIMICH_WORKER_USER_DELETE_REFERENCE=/tmp/worker-user-delete-original.json','-e','UNIMICH_WORKER_USER_DELETION_TRANSPORT=isolated',pg,'/tmp/worker-user-delete-transport.test','-test.run','^TestWorkerUserDeletionRealTransport$','-test.v'])]);
 for(const result of results)if(result.status==='fulfilled')console.log(result.value.trim());
 const failures=results.filter(result=>result.status==='rejected');if(failures.length)throw new AggregateError(failures.map(result=>result.reason),'Real deletion transport failed');
}finally{
 const errors=[];for(const name of owned.reverse()){try{const details=JSON.parse(docker(['inspect',name]))[0];assert.equal(details.Config.Labels['com.unimich.user-deletion-transport-test'],owner,'Refusing to remove foreign container');docker(['rm','--force','--volumes',name]);assert(!docker(['ps','-a','--filter','name=^/'+name+'$','--format','{{.Names}}']).trim());}catch(error){errors.push(error);}}
 if(errors.length)throw new AggregateError(errors,'Worker deletion transport cleanup failed');
}
console.log(JSON.stringify({kind:'worker_user_delete_transport_isolated',images,cases:1,independentNodeChecks:1,cleanup:'verified',mediaTouched:'synthetic-files-only',fullQueueAcceptance:false}));

/** dockerAsync 捕获独立客户端退出码，等待进程实际结束；错误保留合成测试诊断。 */
function dockerAsync(args){return new Promise((resolve,reject)=>{const child=spawn('docker',args,{stdio:['ignore','pipe','pipe']});let stdout='',stderr='';child.stdout.on('data',data=>{stdout+=data});child.stderr.on('data',data=>{stderr+=data});child.once('error',reject);child.once('close',code=>{if(code===0)resolve(stdout);else reject(new Error('Docker client failed: '+code+'\n'+stdout+'\n'+stderr));});});}
