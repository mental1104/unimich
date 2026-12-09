/** 在无网络出口的独立 PG/Node 容器中对照存储模板迁移两个主体与失败边界；仅使用合成数据，最终核验容器清理。 */
import assert from 'node:assert/strict';
import {prepareWorkerMigrations}from'./worker-current-migrations.mjs';
import {prepareWorkerMetadataSource}from'./worker-metadata-source.mjs';
import {execFileSync}from'node:child_process';
import {randomBytes}from'node:crypto';
import {mkdirSync}from'node:fs';
import {dirname,resolve}from'node:path';
import {fileURLToPath}from'node:url';
import {setTimeout}from'node:timers/promises';
const root=resolve(dirname(fileURLToPath(import.meta.url)),'../../..'),build=resolve(root,'build');
mkdirSync(resolve(build,'go-worker-tmp'),{recursive:true});
const migrations=prepareWorkerMigrations(root,build);
const reference=prepareWorkerMetadataSource(root,build);
execFileSync(process.env.GO||'go',['-C',resolve(root,'server'),'test','-c','-o',resolve(build,'worker-timeline-date.test'),'./internal/adapters/postgres'],{env:{...process.env,CGO_ENABLED:'0',GOTMPDIR:resolve(build,'go-worker-tmp')},stdio:'inherit'});
/** docker 以固定参数执行命令，返回文本；失败保留退出码，不经 shell 拼接。 */
function docker(args){return execFileSync('docker',args,{encoding:'utf8',maxBuffer:16*1024*1024,stdio:['ignore','pipe','pipe']});}
/** image 固定本地镜像 ID，不拉取变化的远端标签。 */
function image(name){return JSON.parse(docker(['image','inspect',name]))[0].Id;}
const images={postgres:image('homelab-postgres:17.11-vchord0.4.3-vector0.8.1-20261110'),valkey:image('valkey/valkey:9-alpine'),node:image('unimich-worker:lean-20261207-r318')};
const owner='unimich-worker-timeline-date-'+randomBytes(6).toString('hex'),database='unimich_worker_test_'+randomBytes(6).toString('hex'),owned=[];
/** create 记录 name 的本轮所有权；args 明确网络和入口，禁止启动原 TS worker。 */
function create(name,args){docker(['create','--name',name,'--label','com.unimich.timeline-date-test='+owner,'--no-healthcheck',...args]);owned.push(name);}
try{
 const pg=owner+'-pg',redis=owner+'-redis',node=owner+'-node',url='postgres://postgres@127.0.0.1/'+database+'?sslmode=disable';
 create(pg,['--network','none','--memory','512m','--tmpfs','/var/lib/postgresql/data:size=256m','-e','POSTGRES_HOST_AUTH_METHOD=trust','-e','POSTGRES_DB='+database,images.postgres]);
 create(redis,['--network','container:'+pg,images.valkey,'valkey-server','--save','','--appendonly','no']);
 create(node,['--network','container:'+pg,'-e','UNIMICH_WORKER_TIMELINE_DATE_TEST=isolated','-e','UNIMICH_WORKER_SCHEMA_COMPOSITION_TEST=isolated','-e','UNIMICH_WORKER_FULL_SCHEMA_TEST=isolated','--entrypoint','sh',images.node,'-c','sleep infinity']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-timeline-date-fixture.cjs'),node+':/tmp/worker-timeline-date-fixture.cjs']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-timeline-date-queue-fixture.cjs'),node+':/tmp/worker-timeline-date-queue-fixture.cjs']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-schema-bootstrap.cjs'),node+':/tmp/worker-schema-bootstrap.cjs']);
 docker(['cp',migrations.directory+'/.',node+':/usr/src/app/server/dist/schema/migrations/']);
 docker(['cp',migrations.manifestFile,node+':/tmp/worker-current-migrations.json']);
 docker(['cp',reference.directory+'/.',node+':/usr/src/app/server/dist/']);
 docker(['start',pg]);docker(['start',redis]);docker(['start',node]);
 let ready=false;for(let attempt=0;attempt<80;attempt++){try{docker(['exec',pg,'pg_isready','-h','127.0.0.1','-U','postgres','-d',database]);ready=true;break;}catch{await setTimeout(250);}}assert(ready,'Test PostgreSQL not ready');
 const details=JSON.parse(docker(['inspect',pg]))[0];assert.equal(details.HostConfig.NetworkMode,'none');assert.equal(Object.keys(details.HostConfig.PortBindings||{}).length,0);
 docker(['cp',resolve(build,'worker-timeline-date.test'),node+':/tmp/worker-timeline-date.test']);
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-schema-bootstrap.cjs']).trim());
 if(process.env.UNIMICH_TIMELINE_QUEUE_ONLY!=='1')console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-timeline-date-fixture.cjs']).trim());
 if(process.env.UNIMICH_TIMELINE_QUEUE_ONLY!=='1')docker(['cp',node+':/tmp/worker-timeline-date-receipt.json',resolve(build,'worker-timeline-date-receipt.json')]);
 if(process.env.UNIMICH_TIMELINE_BUSINESS_ONLY!=='1')console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-timeline-date-queue-fixture.cjs']).trim());
 if(process.env.UNIMICH_TIMELINE_BUSINESS_ONLY!=='1')docker(['cp',node+':/tmp/worker-timeline-date-queue-receipt.json',resolve(build,'worker-timeline-date-queue-receipt.json')]);

}finally{
 const errors=[];for(const name of owned.reverse()){try{const details=JSON.parse(docker(['inspect',name]))[0];assert.equal(details.Config.Labels['com.unimich.timeline-date-test'],owner,'Refusing to remove foreign container');docker(['rm','--force','--volumes',name]);assert(!docker(['ps','-a','--filter','name=^/'+name+'$','--format','{{.Names}}']).trim());}catch(error){errors.push(error);}}
 if(errors.length)throw new AggregateError(errors,'Worker integrity cleanup failed');
}
console.log(JSON.stringify({kind:'worker_timeline_date_isolated',fullMigrationSchema:true,currentMigrations:migrations.manifest.length,images,customQueues:1,businessStubs:false,realPostgreSQL:true,realFiles:true,realBullMQ:true,realSocketIORedis:false,cleanup:'verified',mediaTouched:'synthetic-only',productionMediaTouched:false,fullQueueAcceptance:false}));
