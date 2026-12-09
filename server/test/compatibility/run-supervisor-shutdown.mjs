/** 启动专属无外部网络的PG与依赖客户端，不连接生产配置；只清理带本轮标签的容器。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {randomBytes} from 'node:crypto';
import {mkdirSync,writeFileSync,readFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {setTimeout} from 'node:timers/promises';
const root=resolve(import.meta.dirname,'../../..'),build=resolve(root,'build');mkdirSync(build,{recursive:true});
/** docker 直接执行args参数，返回输出；不将可能敏感的环境传给临时容器。 */
function docker(args){return execFileSync('docker',args,{encoding:'utf8',maxBuffer:4*1024*1024,stdio:['ignore','pipe','pipe']});}
const owner='unimich-shutdown-'+randomBytes(6).toString('hex'),pg=owner+'-pg',node=owner+'-node',owned=[];
const image=JSON.parse(docker(['image','inspect',process.env.SHUTDOWN_WORKER_IMAGE||'unimich-worker:runtime-fixes-20261209-347327b3']))[0].Id;
/** create 创建本轮拥有的name容器；args必须固定网络/镜像，不挂载宿主业务目录。 */
function create(name,args){docker(['create','--name',name,'--label','com.unimich.shutdown-test='+owner,'--no-healthcheck',...args]);owned.push(name);}
try {
 create(pg,['--network','none','--memory','384m','--tmpfs','/var/lib/postgresql/data:size=128m','-e','POSTGRES_HOST_AUTH_METHOD=trust','-e','POSTGRES_DB=unimich_shutdown_test_fixture','postgres:16-alpine']);
 const env={DB_HOSTNAME:'127.0.0.1',DB_PORT:'5432',DB_USERNAME:'postgres',DB_PASSWORD:'fixture-only',DB_DATABASE_NAME:'unimich_shutdown_test_fixture',DB_URL:'',DB_APPLICATION_NAME:'unimich-shutdown-fixture',IMMICH_WORKERS_INCLUDE:'microservices',IMMICH_WORKERS_EXCLUDE:''};
 create(node,['--network','container:'+pg,'--memory','512m',...Object.entries(env).flatMap(([k,v])=>['-e',k+'='+v]),'--entrypoint','node',image,'/tmp/supervisor-shutdown-fixture.cjs']);
 // 测试仅使用合成配置，展开原顶层catch的错误，帮助识别夹具装配失败；退出逻辑保持原样。
 let source=readFileSync(process.env.SHUTDOWN_SUPERVISOR_SOURCE||resolve(root,'server/test/compatibility/reference/typescript-worker-supervisor.mjs'),'utf8').replace('main().catch(() => {','main().catch((error) => { console.error(error);');
 // 故障注入仅借用同一池的一条空闲连接后故意不归还；所有正式退出/释放代码保留原样。
 source=source.replace('const runtime = await loadRuntime();',"const runtime = await loadRuntime(); if(process.env.FIXTURE_STALE==='true')await (runtime.postgres||globalThis.fixturePostgres).reserve();");
 writeFileSync(resolve(build,'supervisor-fixture-source.mjs'),source);
 docker(['cp',resolve(build,'supervisor-fixture-source.mjs'),node+':/tmp/supervisor.mjs']);docker(['cp',resolve(root,'server/test/compatibility/supervisor-shutdown-fixture.cjs'),node+':/tmp/supervisor-shutdown-fixture.cjs']);
 docker(['start',pg]);let ready=false;for(let n=0;n<60;n++){try{docker(['exec',pg,'pg_isready','-h','127.0.0.1','-U','postgres']);ready=true;break;}catch{await setTimeout(250);}}assert(ready,'Isolated PostgreSQL not ready');
 const result=docker(['start','--attach',node]);writeFileSync(resolve(build,'supervisor-shutdown-result.json'),result);console.log(result.trim());assert.equal(JSON.parse(docker(['inspect',node]))[0].State.ExitCode,0,'Supervisor shutdown fixture failed');
} finally {
 try{docker(['cp',node+':/tmp/supervisor-shutdown.log',resolve(build,'supervisor-shutdown-process.log')]);}catch{}
 for(const name of owned.reverse()){const c=JSON.parse(docker(['inspect',name]))[0];assert.equal(c.Config.Labels['com.unimich.shutdown-test'],owner);docker(['rm','--force','--volumes',name]);}
}
