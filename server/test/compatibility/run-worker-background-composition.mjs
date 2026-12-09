/** 构建真实 app 组合测试，在随机 PG/Valkey/Node 容器验证后台 17 项与下游链路；GO 可指定工具链。
 * 不加载生产配置，不发布镜像，不挂载宿主媒体；本地冻结镜像按 ID 使用，finally 核验专属容器清理。
 */
import assert from 'node:assert/strict';
import {execFileSync,spawn} from 'node:child_process';
import {randomBytes} from 'node:crypto';
import {mkdirSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {setTimeout} from 'node:timers/promises';
const root=resolve(dirname(fileURLToPath(import.meta.url)),'../../..'),build=resolve(root,'build');
mkdirSync(resolve(build,'go-worker-tmp'),{recursive:true});
execFileSync(process.env.GO||'go',['-C',resolve(root,'server'),'test','-c','-o',resolve(build,'worker-background-composition.test'),'./internal/app'],{env:{...process.env,CGO_ENABLED:'0',GOTMPDIR:resolve(build,'go-worker-tmp')},stdio:'inherit'});
/** docker 以 argv 调用当前测试动作，失败保留原 stdout/stderr 后抛出简短错误。 */
function docker(args){try{return execFileSync('docker',args,{encoding:'utf8',maxBuffer:16*1024*1024,timeout:45000,stdio:['ignore','pipe','pipe']});}catch(error){if(error.stdout)process.stdout.write(error.stdout);if(error.stderr)process.stderr.write(error.stderr);throw new Error('Background composition command failed with status '+error.status);}}
/** image 解析本地镜像 ID，不拉取远端标签或执行默认产品入口。 */
function image(name){return JSON.parse(docker(['image','inspect',name]))[0].Id;}
const images={postgres:image('postgres:16-alpine'),node:image('unimich-worker:lean-20261207-r318'),valkey:image('valkey/valkey:9')},owner='unimich-background-composition-'+randomBytes(6).toString('hex'),database='unimich_worker_test_'+randomBytes(6).toString('hex'),owned=[];
const versionStartup=process.env.UNIMICH_WORKER_BACKGROUND_VERSION_STARTUP_TEST==='isolated';
let observer;
/** create 给 name 标记本轮所有权；args 指定私有网络/tmpfs，创建后记录清理对象。 */
function create(name,args){docker(['create','--name',name,'--label','com.unimich.background-composition-test='+owner,'--no-healthcheck',...args]);owned.push(name);}
try{
 const pg=owner+'-pg',node=owner+'-node',valkey=owner+'-valkey',url='postgres://postgres@127.0.0.1/'+database+'?sslmode=disable';
 create(pg,['--network','none','--memory','512m','--tmpfs','/var/lib/postgresql/data:size=256m','-e','POSTGRES_HOST_AUTH_METHOD=trust','-e','POSTGRES_DB='+database,images.postgres]);
 create(node,['--network','container:'+pg,'--memory','768m','--tmpfs','/tmp:size=256m,mode=1777','-e','UNIMICH_WORKER_BACKGROUND_COMPOSITION_TEST=isolated','-e','UNIMICH_WORKER_BACKGROUND_VERSION_STARTUP_TEST='+(versionStartup?'isolated':''),'-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,'--entrypoint','sh',images.node,'-c','sleep infinity']);
 create(valkey,['--network','container:'+pg,'--memory','128m','--tmpfs','/data:size=32m',images.valkey,'valkey-server','--save','','--appendonly','no']);
 docker(['start',pg]);docker(['start',node]);docker(['start',valkey]);
 let ready=false;for(let attempt=0;attempt<80;attempt++){try{docker(['exec',pg,'pg_isready','-h','127.0.0.1','-U','postgres','-d',database]);ready=true;break;}catch{await setTimeout(250);}}assert(ready,'Test PostgreSQL not ready');
 const details=JSON.parse(docker(['inspect',pg]))[0];assert.equal(details.HostConfig.NetworkMode,'none');assert.equal(Object.keys(details.HostConfig.PortBindings||{}).length,0);
 docker(['cp',resolve(root,'server/test/compatibility/worker-background-composition.cjs'),node+':/usr/local/bin/worker-background-composition.cjs']);
 docker(['cp',resolve(build,'worker-background-composition.test'),node+':/usr/local/bin/worker-background-composition.test']);
 // 独立观察者先订阅并准备任务；Go 测试等待真实 Redis ready 标志后才启动消费。
 observer=spawn('docker',['exec',node,'node','/usr/local/bin/worker-background-composition.cjs'],{stdio:['ignore','pipe','pipe']});
 let output='',errors='';observer.stdout.on('data',chunk=>{output+=chunk;});observer.stderr.on('data',chunk=>{errors+=chunk;});
 const finished=new Promise(resolve=>{observer.on('error',error=>resolve({code:-1,error}));observer.on('close',code=>resolve({code}));});
 let testFailure;try{console.log(docker(['exec',node,'/usr/local/bin/worker-background-composition.test','-test.run','^TestWorkerBackgroundRealComposition$','-test.v']).trim());}catch(error){testFailure=error;}
 if(testFailure){await setTimeout(50);if(output)process.stdout.write(output);if(errors)process.stderr.write(errors);throw testFailure;}
 const result=await finished;if(output)process.stdout.write(output);if(errors)process.stderr.write(errors);assert.equal(result.code,0,'Independent Node verification failed');
 const receipt=docker(['exec',node,'node','-e',"process.stdout.write(require('fs').readFileSync('/tmp/worker-background-composition-native.json','utf8'))"]);JSON.parse(receipt);writeFileSync(resolve(build,'worker-background-composition-native.json'),receipt+'\n');console.log(receipt);
}finally{
 if(observer&&observer.exitCode===null)observer.kill('SIGTERM');
 const errors=[];for(const name of owned.reverse()){try{const details=JSON.parse(docker(['inspect',name]))[0];assert.equal(details.Config.Labels['com.unimich.background-composition-test'],owner,'Refusing to remove foreign container');docker(['rm','--force','--volumes',name]);assert(!docker(['ps','-a','--filter','name=^/'+name+'$','--format','{{.Names}}']).trim());}catch(error){errors.push(error);}}
 if(errors.length)throw new AggregateError(errors,'Background composition cleanup failed');
}
console.log(JSON.stringify({kind:'worker_background_composition_isolated',images,initialTasks:17,totalTasks:versionStartup?25:24,versionStartup,businessStubs:false,cleanup:'verified',mediaTouched:'synthetic-only',fullQueueAcceptance:false}));
