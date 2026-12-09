/** 在无网络出口的独立 PG/Node 容器中对照工作流/真实WASM和部分提交；仅使用合成数据，最终核验容器清理。 */
import assert from 'node:assert/strict';
import {prepareWorkerMigrations}from'./worker-current-migrations.mjs';
import {prepareWorkerWorkflowSource}from'./worker-workflow-source.mjs';
import {execFileSync}from'node:child_process';
import {randomBytes}from'node:crypto';
import {mkdirSync,readFileSync,writeFileSync}from'node:fs';
import {dirname,resolve}from'node:path';
import {fileURLToPath}from'node:url';
import {setTimeout}from'node:timers/promises';
const root=resolve(dirname(fileURLToPath(import.meta.url)),'../../..'),build=resolve(root,'build');
mkdirSync(resolve(build,'go-worker-tmp'),{recursive:true});
const migrations=prepareWorkerMigrations(root,build),reference=prepareWorkerWorkflowSource(root,build);
writeFileSync(resolve(build,'worker-workflow-source.json'),JSON.stringify(reference.manifest,null,2));
const fixture=resolve(build,'worker-workflow-plugin');mkdirSync(fixture,{recursive:true});
writeFileSync(resolve(fixture,'main.go'),readFileSync(resolve(root,'server/test/compatibility/worker-workflow-plugin.go')));
writeFileSync(resolve(fixture,'go.mod'),'module unimich-worker-workflow-fixture\n\ngo 1.27.4\n\nrequire github.com/extism/go-pdk v1.1.3\n');
execFileSync(process.env.GO||'go',['-C',fixture,'build','-mod=mod','-buildmode=c-shared','-o','plugin.wasm','.'],{env:{...process.env,GOOS:'wasip1',GOARCH:'wasm',CGO_ENABLED:'0',GOTMPDIR:resolve(build,'go-worker-tmp')},stdio:'inherit'});
execFileSync(process.env.GO||'go',['-C',resolve(root,'server'),'test','-c','-o',resolve(build,'worker-workflow.test'),'./internal/adapters/postgres'],{env:{...process.env,CGO_ENABLED:'0',GOTMPDIR:resolve(build,'go-worker-tmp')},stdio:'inherit'});
/** docker 以固定参数执行命令，返回文本；失败保留退出码，不经 shell 拼接。 */
function docker(args){return execFileSync('docker',args,{encoding:'utf8',maxBuffer:16*1024*1024,stdio:['ignore','pipe','pipe']});}
/** image 固定本地镜像 ID，不拉取变化的远端标签。 */
function image(name){return JSON.parse(docker(['image','inspect',name]))[0].Id;}
const images={postgres:image('homelab-postgres:17.11-vchord0.4.3-vector0.8.1-20261110'),valkey:image('valkey/valkey:9-alpine'),node:image('unimich-worker:lean-20261207-r318')};
const owner='unimich-worker-workflow-'+randomBytes(6).toString('hex'),database='unimich_worker_test_'+randomBytes(6).toString('hex'),owned=[];
/** create 记录 name 的本轮所有权；args 明确网络和入口，禁止启动原 TS worker。 */
function create(name,args){docker(['create','--name',name,'--label','com.unimich.workflow-test='+owner,'--no-healthcheck',...args]);owned.push(name);}
try{
 const pg=owner+'-pg',redis=owner+'-redis',node=owner+'-node',url='postgres://postgres@127.0.0.1/'+database+'?sslmode=disable';
 create(pg,['--network','none','--memory','1g','--tmpfs','/var/lib/postgresql/data:size=512m','-e','POSTGRES_HOST_AUTH_METHOD=trust','-e','POSTGRES_DB='+database,images.postgres]);
 create(redis,['--network','container:'+pg,images.valkey,'valkey-server','--save','','--appendonly','no']);
 create(node,['--network','container:'+pg,'-e','UNIMICH_WORKER_WORKFLOW_TEST=isolated','-e','UNIMICH_WORKER_SCHEMA_COMPOSITION_TEST=isolated','-e','UNIMICH_WORKER_FULL_SCHEMA_TEST=isolated','--entrypoint','sh',images.node,'-c','sleep infinity']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-workflow-fixture.cjs'),node+':/tmp/worker-workflow-fixture.cjs']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-workflow-manifest-fixture.cjs'),node+':/tmp/worker-workflow-manifest-fixture.cjs']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-workflow-import-fixture.cjs'),node+':/tmp/worker-workflow-import-fixture.cjs']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-workflow-load-failure-fixture.cjs'),node+':/tmp/worker-workflow-load-failure-fixture.cjs']);
 docker(['cp',resolve(build,'worker-workflow-plugin/plugin.wasm'),node+':/tmp/worker-workflow-plugin.wasm']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-schema-bootstrap.cjs'),node+':/tmp/worker-schema-bootstrap.cjs']);
 docker(['cp',migrations.directory+'/.',node+':/usr/src/app/server/dist/schema/migrations/']);
 docker(['cp',reference.directory+'/.',node+':/usr/src/app/server/dist/']);
 docker(['cp',migrations.manifestFile,node+':/tmp/worker-current-migrations.json']);
 docker(['start',pg]);docker(['start',redis]);docker(['start',node]);
 let ready=false;for(let attempt=0;attempt<80;attempt++){try{docker(['exec',pg,'pg_isready','-h','127.0.0.1','-U','postgres','-d',database]);ready=true;break;}catch{await setTimeout(250);}}assert(ready,'Test PostgreSQL not ready');
 const details=JSON.parse(docker(['inspect',pg]))[0];assert.equal(details.HostConfig.NetworkMode,'none');assert.equal(Object.keys(details.HostConfig.PortBindings||{}).length,0);
 docker(['cp',resolve(build,'worker-workflow.test'),node+':/tmp/worker-workflow.test']);
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-schema-bootstrap.cjs']).trim());
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node',process.argv[2]==='manifest'?'/tmp/worker-workflow-manifest-fixture.cjs':process.argv[2]==='import'?'/tmp/worker-workflow-import-fixture.cjs':process.argv[2]==='load-failure'?'/tmp/worker-workflow-load-failure-fixture.cjs':'/tmp/worker-workflow-fixture.cjs',...(process.argv[2]&&!['manifest','import','load-failure'].includes(process.argv[2])?[process.argv[2]]:[])]).trim());
 docker(['cp',node+':/tmp/worker-workflow-receipt.json',resolve(build,process.argv[2]==='manifest'?'worker-workflow-manifest-receipt.json':process.argv[2]==='import'?'worker-workflow-import-receipt.json':process.argv[2]==='load-failure'?'worker-workflow-load-failure-receipt.json':'worker-workflow-receipt.json')]);

}finally{
 const errors=[];for(const name of owned.reverse()){try{const details=JSON.parse(docker(['inspect',name]))[0];assert.equal(details.Config.Labels['com.unimich.workflow-test'],owner,'Refusing to remove foreign container');docker(['rm','--force','--volumes',name]);assert(!docker(['ps','-a','--filter','name=^/'+name+'$','--format','{{.Names}}']).trim());}catch(error){errors.push(error);}}
 if(errors.length)throw new AggregateError(errors,'Worker workflow cleanup failed');
}
console.log(JSON.stringify({kind:'worker_workflow_isolated',referenceSources:reference.manifest,fullMigrationSchema:true,currentMigrations:migrations.manifest.length,images,businessStubs:false,realPostgreSQL:true,realBullMQ:true,cleanup:'verified',mediaTouched:'synthetic-only',runtimeWired:false,fullQueueAcceptance:false}));
