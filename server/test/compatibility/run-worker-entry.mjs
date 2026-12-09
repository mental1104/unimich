/**
 * 启动真实 cmd/worker 二进制及独立 Node 客户端，验证范围拒绝、job 指标、维护/621/租约恢复与退出。
 * 仅用本地冻结镜像、专属 loopback 库、临时数据和本轮容器；不接入真实图库或生产队列。
 * GO 可指定工具链。CLI 产物在 build/；finally 只删除本轮所有权标签容器并核验清理。
 */
import assert from 'node:assert/strict';
import {execFileSync}from'node:child_process';
import {randomBytes}from'node:crypto';
import {mkdirSync,writeFileSync}from'node:fs';
import {dirname,resolve}from'node:path';
import {fileURLToPath}from'node:url';
import {setTimeout}from'node:timers/promises';
const root=resolve(dirname(fileURLToPath(import.meta.url)),'../../..'),build=resolve(root,'build');mkdirSync(build,{recursive:true});
execFileSync('sh',['./unimich','worker','build'],{cwd:root,env:process.env,stdio:'inherit'});
/** docker 使用参数列表执行固定命令，不通过 shell 处理凭据或任意夹具文本。 */
function docker(args){return execFileSync('docker',args,{encoding:'utf8',maxBuffer:16*1024*1024,stdio:['ignore','pipe','pipe']});}
/** image 固定本地不可变镜像，避免同轮标签漂移。 */
function image(name){return JSON.parse(docker(['image','inspect',name]))[0].Id;}
const images={postgres:image('postgres:16-alpine'),valkey:image('valkey/valkey:9-alpine'),node:image('unimich-worker:lean-20261207-r318'),unicode:image('unimich-search-unicode:worker-raw-pair-20261208')};
const owner='unimich-worker-entry-'+randomBytes(6).toString('hex'),database='unimich_worker_test_'+randomBytes(6).toString('hex'),owned=[];
/** create 显式指定每个容器网络与入口，不运行原 worker supervisor。 */
function create(name,args){docker(['create','--name',name,'--label','com.unimich.entry-test='+owner,'--no-healthcheck',...args]);owned.push(name);}
let node;
try{
 const pg=owner+'-pg',redis=owner+'-redis',tool=owner+'-tool';node=owner+'-node';
 create(pg,['--network','none','--memory','512m','--tmpfs','/var/lib/postgresql/data:size=256m','-e','POSTGRES_HOST_AUTH_METHOD=trust','-e','POSTGRES_DB='+database,images.postgres]);
 create(redis,['--network','container:'+pg,'--memory','128m',images.valkey,'valkey-server','--save','','--appendonly','no']);
 const environment={DB_HOSTNAME:'127.0.0.1',DB_PORT:'5432',DB_USERNAME:'postgres',DB_PASSWORD:'fixture-only',DB_DATABASE_NAME:database,DB_URL:'',REDIS_HOSTNAME:'127.0.0.1',REDIS_PORT:'6379',REDIS_PASSWORD:'',REDIS_USERNAME:'',REDIS_DBINDEX:'0',UNIMICH_WORKER_QUEUES:'nikonPairing',IMMICH_WORKERS_INCLUDE:'microservices',IMMICH_WORKERS_EXCLUDE:'',IMMICH_HOST:'127.0.0.1',IMMICH_TELEMETRY_INCLUDE:'job',IMMICH_TELEMETRY_EXCLUDE:'',IMMICH_MICROSERVICES_METRICS_PORT:'8082',UNIMICH_WORKER_HEALTH_PORT:'2284',UNIMICH_SEARCH_UNICODE_BINARY:'/tmp/unimich-search-unicode',IMMICH_LOG_LEVEL:'log',UNIMICH_LOG_FORMAT:'text',UNIMICH_RAW_PAIR_DATABASE_URL:'postgres://postgres@127.0.0.1/'+database+'?sslmode=disable'};
 create(node,['--network','container:'+pg,...Object.entries(environment).flatMap(([key,value])=>['-e',key+'='+value]),'--entrypoint','node',images.node,'/tmp/worker-entry-fixture.cjs']);
 create(tool,['--network','none',images.unicode]);docker(['cp',tool+':/usr/local/bin/unimich-search-unicode',resolve(build,'unimich-search-unicode')]);
 for(const [source,target]of [['build/unimich-worker','/tmp/unimich-worker'],['build/unimich-search-unicode','/tmp/unimich-search-unicode'],['server/test/compatibility/raw-pairing-cases.json','/tmp/raw-pairing-cases.json'],['server/test/compatibility/raw-pairing-schema.sql','/tmp/raw-pairing-schema.sql'],['server/test/compatibility/raw-pairing-fixture.cjs','/tmp/raw-pairing-fixture.cjs'],['server/test/compatibility/worker-metrics-original.cjs','/tmp/worker-metrics-original.cjs'],['server/test/compatibility/worker-entry-fixture.cjs','/tmp/worker-entry-fixture.cjs']])docker(['cp',resolve(root,source),node+':'+target]);
 docker(['start',pg]);docker(['start',redis]);let ready=false;for(let attempt=0;attempt<80;attempt++){try{docker(['exec',pg,'pg_isready','-h','127.0.0.1','-U','postgres','-d',database]);ready=true;break;}catch{await setTimeout(250);}}assert(ready,'Test PostgreSQL not ready');
 assert.equal(docker(['exec',redis,'valkey-cli','ping']).trim(),'PONG');
 console.log(docker(['start','--attach',node]).trim());
 const details=JSON.parse(docker(['inspect',node]))[0];assert.equal(details.State.ExitCode,0,'Worker entry fixture failed');
 console.log(JSON.stringify({kind:'worker_entry_staged_raw_only',images,cleanup:'pending',fullWorkerAcceptance:false}));
}finally{
 if(node){try{docker(['cp',node+':/tmp/worker-entry-process.log',resolve(build,'worker-entry-process.log')]);}catch{}}
 const errors=[];for(const name of owned.reverse()){try{const d=JSON.parse(docker(['inspect',name]))[0];assert.equal(d.Config.Labels['com.unimich.entry-test'],owner,'Refusing to remove foreign container');docker(['rm','--force','--volumes',name]);assert(!docker(['ps','-a','--filter','name=^/'+name+'$','--format','{{.Names}}']).trim());}catch(error){errors.push(error);}}
 if(errors.length)throw new AggregateError(errors,'Worker entry cleanup failed');
}
console.log(JSON.stringify({kind:'worker_entry_cleanup',cleanup:'verified',mediaTouched:false}));
