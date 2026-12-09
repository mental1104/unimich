/** 在离线、自有PG/Valkey/原工具容器验证完整资产和编辑缩略图主体，初始化当前全部迁移。 */
import assert from'node:assert/strict';
import{execFileSync}from'node:child_process';
import{randomBytes,createHash}from'node:crypto';
import{mkdirSync,readFileSync}from'node:fs';
import{dirname,resolve}from'node:path';
import{fileURLToPath}from'node:url';
import{setTimeout}from'node:timers/promises';
import{prepareWorkerMigrations}from'./worker-current-migrations.mjs';
import{prepareWorkerThumbnailsNative}from'./worker-thumbnails-native-build.mjs';
const root=resolve(dirname(fileURLToPath(import.meta.url)),'../../..'),build=resolve(root,'build');mkdirSync(resolve(build,'go-worker-tmp'),{recursive:true});
const migrations=prepareWorkerMigrations(root,build),native=process.env.UNIMICH_WORKER_THUMBNAILS_NATIVE_BINARY?{binary:resolve(process.env.UNIMICH_WORKER_THUMBNAILS_NATIVE_BINARY),sha256:createHash('sha256').update(readFileSync(process.env.UNIMICH_WORKER_THUMBNAILS_NATIVE_BINARY)).digest('hex'),reusedPriorArtifact:true}:prepareWorkerThumbnailsNative(root,build);
execFileSync(process.env.GO||'go',['-C',resolve(root,'server'),'test','-c','-o',resolve(build,'worker-thumbnails-asset.test'),'./internal/adapters/postgres'],{env:{...process.env,CGO_ENABLED:'0',GOTMPDIR:resolve(build,'go-worker-tmp')},stdio:'inherit'});
/** docker 使用参数数组调用固定命令，不执行shell表达式，异常保留原诊断。 */
function docker(args){return execFileSync('docker',args,{encoding:'utf8',maxBuffer:16*1024*1024});}
/** image 固定已有本机镜像摘要，不自动拉取变化标签。 */
function image(name){return JSON.parse(docker(['image','inspect',name]))[0].Id;}
const images={postgres:image('homelab-postgres:17.11-vchord0.4.3-vector0.8.1-20261110'),valkey:image('valkey/valkey:9-alpine'),node:image('unimich-worker:lean-20261207-r318')},owner='unimich-worker-thumbnails-asset-'+randomBytes(6).toString('hex'),database='unimich_worker_test_'+randomBytes(6).toString('hex'),owned=[];
/** create 在启动前记录随机容器的本轮所有权，网络只共用专属PG的loopback。 */
function create(name,args){docker(['create','--name',name,'--label','com.unimich.thumbnails-asset-test='+owner,'--no-healthcheck',...args]);owned.push(name);}
try{const pg=owner+'-pg',redis=owner+'-redis',node=owner+'-node',url='postgres://postgres@127.0.0.1/'+database+'?sslmode=disable';
 create(pg,['--network','none','--memory','512m','--tmpfs','/var/lib/postgresql/data:size=256m','-e','POSTGRES_HOST_AUTH_METHOD=trust','-e','POSTGRES_DB='+database,images.postgres]);
 create(redis,['--network','container:'+pg,images.valkey,'valkey-server','--save','','--appendonly','no']);
 create(node,['--network','container:'+pg,'-e','UNIMICH_WORKER_THUMBNAILS_ASSET_TEST=isolated','-e','UNIMICH_WORKER_SCHEMA_COMPOSITION_TEST=isolated','--entrypoint','sh',images.node,'-c','sleep infinity']);
 docker(['cp',native.binary,node+':/tmp/unimich-profile-image']);docker(['cp',resolve(build,'worker-thumbnails-asset.test'),node+':/tmp/worker-thumbnails-asset.test']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-thumbnails-asset-fixture.cjs'),node+':/tmp/worker-thumbnails-asset-fixture.cjs']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-thumbnails-embedded-fixture.cjs'),node+':/tmp/worker-thumbnails-embedded-fixture.cjs']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-schema-bootstrap.cjs'),node+':/tmp/worker-schema-bootstrap.cjs']);
 docker(['cp',migrations.directory+'/.',node+':/usr/src/app/server/dist/schema/migrations/']);docker(['cp',migrations.manifestFile,node+':/tmp/worker-current-migrations.json']);
 docker(['start',pg]);docker(['start',redis]);docker(['start',node]);let ready=false;for(let i=0;i<80;i++){try{docker(['exec',pg,'pg_isready','-h','127.0.0.1','-U','postgres','-d',database]);ready=true;break;}catch{await setTimeout(250);}}assert(ready,'Dedicated PostgreSQL not ready');const details=JSON.parse(docker(['inspect',pg]))[0];assert.equal(details.HostConfig.NetworkMode,'none');assert.equal(Object.keys(details.HostConfig.PortBindings||{}).length,0);
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-schema-bootstrap.cjs']).trim());
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-thumbnails-asset-fixture.cjs']).trim());
 docker(['cp',node+':/tmp/worker-thumbnails-asset-original.json',resolve(build,'worker-thumbnails-asset-original.json')]);
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-thumbnails-asset-fixture.cjs','validate-go']).trim());
}finally{const errors=[];for(const name of owned.reverse()){try{const details=JSON.parse(docker(['inspect',name]))[0];assert.equal(details.Config.Labels['com.unimich.thumbnails-asset-test'],owner);docker(['rm','--force','--volumes',name]);assert(!docker(['ps','-a','--filter','name=^/'+name+'$','--format','{{.Names}}']).trim());}catch(error){errors.push(error);}}if(errors.length)throw new AggregateError(errors,'Asset thumbnail cleanup failed');}
const cases=JSON.parse(readFileSync(resolve(build,'worker-thumbnails-asset-original.json'))).cases.length;
console.log(JSON.stringify({kind:'worker_asset_thumbnails_differential',images,native,currentMigrations:migrations.manifest.length,cases,typescriptBusinessCalls:cases,goBusinessCalls:cases,totalBusinessCalls:cases*2,independentNodeChecks:cases,fullMigrationSchema:true,realPostgreSQL:true,realFiles:true,realLibvips:true,realSharpReference:true,realExifTool:true,realFFmpeg:true,realBullMQ:true,cleanup:'verified',mediaTouched:'synthetic-only',fullQueueAcceptance:false}));
