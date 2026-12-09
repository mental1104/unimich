/**
 * 冻结 StackRepository 与原生 Go 自动叠放的 PostgreSQL/ICU 差分；不读写媒体文件。
 * 依赖本机 Go、Docker、PostgreSQL 16、r318 worker 及同版新增 sort 模式的 ICU 本地工件。
 * GO 可指定工具链；测试只使用随机专属数据库及无网络容器共享 loopback，无宿主端口。
 * 夹具是最小关系 schema，不能代表完整生产触发器/客户端验收；finally 核验全部容器清理。
 */
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { setTimeout } from 'node:timers/promises';
const root=resolve(dirname(fileURLToPath(import.meta.url)),'../../..'), build=resolve(root,'build');
mkdirSync(resolve(build,'go-worker-tmp'),{recursive:true});
execFileSync(process.env.GO||'go',['-C',resolve(root,'server'),'test','-c','-o',resolve(build,'worker-raw-pair.test'),'./internal/adapters/postgres'],{env:{...process.env,CGO_ENABLED:'0',GOTMPDIR:resolve(build,'go-worker-tmp')},stdio:'inherit'});
execFileSync(process.env.GO||'go',['-C',resolve(root,'server'),'test','-c','-o',resolve(build,'worker-unicode.test'),'./internal/adapters/searchunicode'],{env:{...process.env,CGO_ENABLED:'0',GOTMPDIR:resolve(build,'go-worker-tmp')},stdio:'inherit'});
/** docker 只传递参数列表，返回文本；失败保留真实 Docker 诊断。 */
function docker(args){return execFileSync('docker',args,{encoding:'utf8',maxBuffer:16*1024*1024,stdio:['ignore','pipe','pipe']});}
/** dockerAsync 启动需要并行协作的独立客户端，等待真实退出码并保留完整合成测试诊断。 */
function dockerAsync(args){
 return new Promise((resolve,reject)=>{
  const child=spawn('docker',args,{stdio:['ignore','pipe','pipe']});let stdout='',stderr='';
  child.stdout.on('data',chunk=>{stdout+=chunk});child.stderr.on('data',chunk=>{stderr+=chunk});
  child.once('error',reject);child.once('close',code=>{if(code===0)resolve(stdout);else reject(new Error('Docker fixture failed ('+code+'):\n'+stdout+'\n'+stderr));});
 });
}
/** image 把已有本地镜像标签固定为不可变工件，不自动拉取外部镜像。 */
function image(name){return JSON.parse(docker(['image','inspect',name]))[0].Id;}
const images={postgres:image('postgres:16-alpine'),node:image('unimich-worker:lean-20261207-r318'),valkey:image('valkey/valkey:9-alpine'),unicode:image('unimich-search-unicode:worker-raw-pair-20261208')};
const owner='unimich-worker-raw-pair-'+randomBytes(6).toString('hex'), database='unimich_worker_test_'+randomBytes(6).toString('hex');
const containers=[];
/** create 记录本轮 name 容器所有权，参数 args 必须明确网络与入口，不继承 worker 启动器。 */
function create(name,args){docker(['create','--name',name,'--label','com.unimich.raw-pair-test='+owner,'--no-healthcheck',...args]);containers.push(name);}
try{
 const pg=owner+'-pg',node=owner+'-node',tool=owner+'-tool',redis=owner+'-redis';
 create(pg,['--network','none','--memory','512m','--tmpfs','/var/lib/postgresql/data:size=256m','-e','POSTGRES_HOST_AUTH_METHOD=trust','-e','POSTGRES_DB='+database,images.postgres]);
 create(redis,['--network','container:'+pg,'--memory','128m',images.valkey,'valkey-server','--save','','--appendonly','no']);
 create(node,['--network','container:'+pg,'--entrypoint','sh',images.node,'-c','sleep infinity']);
 create(tool,['--network','none',images.unicode]);
 docker(['cp',tool+':/usr/local/bin/unimich-search-unicode',resolve(build,'unimich-search-unicode')]);
 for(const [source,target]of [['server/test/compatibility/raw-pairing-cases.json','/tmp/raw-pairing-cases.json'],['server/test/compatibility/raw-pairing-schema.sql','/tmp/raw-pairing-schema.sql'],['server/test/compatibility/raw-pairing-fixture.cjs','/tmp/raw-pairing-fixture.cjs'],['server/test/compatibility/raw-pairing-protocol.cjs','/tmp/raw-pairing-protocol.cjs'],['build/worker-raw-pair.test','/tmp/worker-raw-pair.test'],['build/unimich-search-unicode','/tmp/unimich-search-unicode']])docker(['cp',resolve(root,source),node+':'+target]);
 docker(['start',pg]);docker(['start',redis]);docker(['start',node]);
 let ready=false;for(let attempt=0;attempt<80;attempt++){try{docker(['exec',pg,'pg_isready','-h','127.0.0.1','-U','postgres','-d',database]);ready=true;break;}catch{await setTimeout(250);}}
 assert(ready,'Isolated PostgreSQL did not become ready');
 assert.equal(docker(['exec',redis,'valkey-cli','ping']).trim(),'PONG');
 docker(['exec',node,'mkdir','-p','/tmp/unicode-test/testdata']);
 docker(['cp',resolve(root,'server/internal/adapters/searchunicode/testdata/node-icu-reference.json'),node+':/tmp/unicode-test/testdata/node-icu-reference.json']);
 docker(['cp',resolve(build,'worker-unicode.test'),node+':/tmp/worker-unicode.test']);
 console.log(docker(['exec','-w','/tmp/unicode-test','-e','UNIMICH_TEST_SEARCH_UNICODE=/tmp/unimich-search-unicode',node,'/tmp/worker-unicode.test','-test.run','^TestNativeUnicodeFrozenReference$','-test.v']).trim());

 const environment=['-e','UNIMICH_RAW_PAIR_DATABASE_URL=postgres://postgres@127.0.0.1/'+database+'?sslmode=disable'];
 const originalText=docker(['exec',...environment,node,'node','/tmp/raw-pairing-fixture.cjs']);
 const original=JSON.parse(originalText);assert.equal(original.kind,'raw_pair_repository_sql_only');assert.equal(original.icu,'78.3');assert.equal(original.locale.locale,'en-US');
 writeFileSync(resolve(build,'raw-pairing-original.json'),originalText);docker(['cp',resolve(build,'raw-pairing-original.json'),node+':/tmp/raw-pairing-original.json']);
 console.log(JSON.stringify({phase:'original',images,cases:original.cases.length,unicodeNames:original.unicode.names.length,locale:original.locale}));
 console.log(docker(['exec',...environment,node,'/tmp/worker-raw-pair.test','-test.run','^TestRawPair(ingAgainstTypeScript|ingRollback)$','-test.v']).trim());
 // 两个独立客户端并行；Go 等待原生产者/订阅者真实就绪，不用固定 sleep 猜测顺序。
 const runs=await Promise.allSettled([
  dockerAsync(['exec',...environment,node,'node','/tmp/raw-pairing-protocol.cjs']),
  dockerAsync(['exec',...environment,node,'/tmp/worker-raw-pair.test','-test.run','^TestRawPairingQueueProtocol$','-test.v']),
 ]);
 const failures=[];for(const run of runs){if(run.status==='fulfilled')console.log(run.value.trim());else failures.push(run.reason);}
 if(failures.length)throw new AggregateError(failures,'Raw pair protocol clients failed');
}finally{
 const errors=[];for(const name of containers.reverse()){try{const d=JSON.parse(docker(['inspect',name]))[0];assert.equal(d.Config.Labels['com.unimich.raw-pair-test'],owner,'Refusing to remove foreign container');docker(['rm','--force','--volumes',name]);assert(!docker(['ps','-a','--filter','name=^/'+name+'$','--format','{{.Names}}']).trim());}catch(error){errors.push(error);}}
 if(errors.length)throw new AggregateError(errors,'Raw pair cleanup failed');
}
console.log(JSON.stringify({kind:'raw_pair_repository_sql_only',cleanup:'verified',images,mediaTouched:false,fullWorkerAcceptance:false}));
