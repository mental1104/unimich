/** 在无网络出口的独立 PG/Node 容器中对照DATABASE_BACKUP 识别与持久化；仅使用合成文件，最终核验容器清理。 */
import assert from 'node:assert/strict';
import {execFileSync}from'node:child_process';
import {randomBytes}from'node:crypto';
import {mkdirSync}from'node:fs';
import {dirname,resolve}from'node:path';
import {fileURLToPath}from'node:url';
import {setTimeout}from'node:timers/promises';
const root=resolve(dirname(fileURLToPath(import.meta.url)),'../../..'),build=resolve(root,'build');
mkdirSync(resolve(build,'go-worker-tmp'),{recursive:true});
execFileSync(process.env.GO||'go',['-C',resolve(root,'server'),'test','-c','-o',resolve(build,'worker-database-backup.test'),'./internal/adapters/backup'],{env:{...process.env,CGO_ENABLED:'0',GOTMPDIR:resolve(build,'go-worker-tmp')},stdio:'inherit'});
/** docker 以固定参数执行命令，返回文本；失败保留退出码，不经 shell 拼接。 */
function docker(args){return execFileSync('docker',args,{encoding:'utf8',maxBuffer:16*1024*1024,stdio:['ignore','pipe','pipe']});}
/** image 固定本地镜像 ID，不拉取变化的远端标签。 */
function image(name){return JSON.parse(docker(['image','inspect',name]))[0].Id;}
const images={postgres:image('postgres:16-alpine'),valkey:image('valkey/valkey:9-alpine'),node:image('unimich-worker:lean-20261207-r318')};
const owner='unimich-worker-database-backup-'+randomBytes(6).toString('hex'),database='unimich_worker_test_'+randomBytes(6).toString('hex'),owned=[];
/** create 记录 name 的本轮所有权；args 明确网络和入口，禁止启动原 TS worker。 */
function create(name,args){docker(['create','--name',name,'--label','com.unimich.database-backup-test='+owner,'--no-healthcheck',...args]);owned.push(name);}
try{
 const pg=owner+'-pg',redis=owner+'-redis',node=owner+'-node',url='postgres://postgres@127.0.0.1/'+database+'?sslmode=disable';
 create(pg,['--network','none','--memory','512m','--tmpfs','/var/lib/postgresql/data:size=256m','-e','POSTGRES_HOST_AUTH_METHOD=trust','-e','POSTGRES_DB='+database,images.postgres]);
 create(redis,['--network','container:'+pg,images.valkey,'valkey-server','--save','','--appendonly','no']);
 create(node,['--network','container:'+pg,'-e','UNIMICH_WORKER_DATABASE_BACKUP_TEST=isolated','--entrypoint','sh',images.node,'-c','sleep infinity']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-database-backup-fixture.cjs'),node+':/tmp/worker-database-backup-fixture.cjs']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-database-backup-lifecycle.cjs'),node+':/tmp/worker-database-backup-lifecycle.cjs']);
 docker(['start',pg]);docker(['start',redis]);docker(['start',node]);
 let ready=false;for(let attempt=0;attempt<80;attempt++){try{docker(['exec',pg,'pg_isready','-h','127.0.0.1','-U','postgres','-d',database]);ready=true;break;}catch{await setTimeout(250);}}assert(ready,'Test PostgreSQL not ready');
 const details=JSON.parse(docker(['inspect',pg]))[0];assert.equal(details.HostConfig.NetworkMode,'none');assert.equal(Object.keys(details.HostConfig.PortBindings||{}).length,0);
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-database-backup-fixture.cjs']).trim());
 docker(['cp',node+':/tmp/worker-database-backup-original.json',resolve(build,'worker-database-backup-original.json')]);
  docker(['cp',resolve(build,'worker-database-backup.test'),node+':/tmp/worker-database-backup.test']);
 console.log(docker(['exec',node,'/tmp/worker-database-backup.test','-test.run','^TestWorkerDatabaseBackupRulesAgainstTypeScript$','-test.v']).trim());
 // 同一独立 Node 客户端持有只用于验收的连接，每个 Go 场景仍在独立进程执行。
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-database-backup-fixture.cjs','validate-go']).trim());
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-database-backup-lifecycle.cjs']).trim());
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'/tmp/worker-database-backup.test','-test.run','^TestWorkerDatabaseBackupLifecycle$','-test.v']).trim());
 console.log(docker(['exec','-e','UNIMICH_WORKER_TEST_DATABASE_URL='+url,node,'node','/tmp/worker-database-backup-lifecycle.cjs','check-go']).trim());

}finally{
 const errors=[];for(const name of owned.reverse()){try{const details=JSON.parse(docker(['inspect',name]))[0];assert.equal(details.Config.Labels['com.unimich.database-backup-test'],owner,'Refusing to remove foreign container');docker(['rm','--force','--volumes',name]);assert(!docker(['ps','-a','--filter','name=^/'+name+'$','--format','{{.Names}}']).trim());}catch(error){errors.push(error);}}
 if(errors.length)throw new AggregateError(errors,'Worker database-backup cleanup failed');
}
console.log(JSON.stringify({kind:'worker_database_backup_differential',images,cases:15,steps:30,independentNodeChecks:15,realPostgreSQL:true,realPGDump:true,realRestore:true,realFiles:true,realBullMQ:true,cleanup:'verified',mediaTouched:'synthetic-files-only',fullQueueAcceptance:false}));
