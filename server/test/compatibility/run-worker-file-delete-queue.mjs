/** 原版 Node BullMQ → 原生 Go FileDelete → 独立 Node 完成检查及 Go 文件核验；仅专属私网与 tmpfs。 */
import assert from 'node:assert/strict';
import {execFileSync, spawn} from 'node:child_process';
import {randomBytes} from 'node:crypto';
import {mkdirSync} from 'node:fs';
import {dirname, resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {setTimeout} from 'node:timers/promises';
const root=resolve(dirname(fileURLToPath(import.meta.url)),'../../..'), build=resolve(root,'build');
mkdirSync(resolve(build,'go-worker-tmp'),{recursive:true});
execFileSync(process.env.GO||'go',['-C',resolve(root,'server'),'test','-c','-o',resolve(build,'worker-file-delete-queue.test'),'./internal/adapters/jobqueue'],{env:{...process.env,CGO_ENABLED:'0',GOTMPDIR:resolve(build,'go-worker-tmp')},stdio:'inherit'});
/** docker 执行明确参数，返回 stdout；失败保留非零退出，不经 shell。 */
function docker(args){return execFileSync('docker',args,{encoding:'utf8',maxBuffer:16*1024*1024,stdio:['ignore','pipe','pipe']});}
/** image 解析本地标签为不可变镜像 ID，不拉取远端。 */
function image(name){return JSON.parse(docker(['image','inspect',name]))[0].Id;}
const images={node:image('unimich-worker:lean-20261207-r318'),native:image('unimich-search-unicode:worker-raw-pair-20261208'),valkey:image('valkey/valkey:9-alpine')};
const owner='unimich-worker-file-delete-queue-'+randomBytes(6).toString('hex'),owned=[];
/** create 用本轮标签跟踪 name，网络/用户均由 args 显式指定；返回前记录清理责任。 */
function create(name,args){docker(['create','--name',name,'--label','com.unimich.file-delete-queue-test='+owner,'--no-healthcheck',...args]);owned.push(name);}
try{
 const node=owner+'-node',redis=owner+'-redis',native=owner+'-native';
 create(node,['--network','none','--memory','256m','-e','UNIMICH_WORKER_FILE_DELETE_QUEUE_TEST=isolated','--entrypoint','sh',images.node,'-c','sleep infinity']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-file-delete-queue.cjs'),node+':/worker-file-delete-queue.cjs']);
 create(redis,['--network','container:'+node,'--memory','128m',images.valkey,'valkey-server','--save','','--appendonly','no']);
 create(native,['--network','container:'+node,'--user','65534:65534','--memory','256m','--tmpfs','/tmp:size=64m,mode=1777','-e','UNIMICH_WORKER_FILE_DELETE_QUEUE_TEST=isolated','--entrypoint','/worker-file-delete-queue.test',images.native,'-test.run','^TestWorkerFileDeleteRealQueue$','-test.v']);
 docker(['cp',resolve(build,'worker-file-delete-queue.test'),native+':/worker-file-delete-queue.test']);
 docker(['start',node]);docker(['start',redis]);
 let ready=false;for(let attempt=0;attempt<80;attempt++){try{assert.equal(docker(['exec',redis,'valkey-cli','ping']).trim(),'PONG');ready=true;break;}catch{await setTimeout(100);}}assert(ready,'Isolated Valkey not ready');
 const details=JSON.parse(docker(['inspect',node]))[0];assert.equal(details.HostConfig.NetworkMode,'none');assert.equal(Object.keys(details.HostConfig.PortBindings||{}).length,0);
 const results=await Promise.allSettled([dockerAsync(['exec',node,'node','/worker-file-delete-queue.cjs']),dockerAsync(['start','--attach',native])]);
 for(const result of results)if(result.status==='fulfilled')console.log(result.value.trim());
 const failures=results.filter(result=>result.status==='rejected');if(failures.length)throw new AggregateError(failures.map(result=>result.reason),'File deletion queue validation failed');
 assert.equal(JSON.parse(docker(['inspect',native]))[0].State.ExitCode,0,'Native file validation failed');
}finally{
 const errors=[];for(const name of owned.reverse()){try{const details=JSON.parse(docker(['inspect',name]))[0];assert.equal(details.Config.Labels['com.unimich.file-delete-queue-test'],owner,'Refusing to remove foreign container');docker(['rm','--force','--volumes',name]);assert(!docker(['ps','-a','--filter','name=^/'+name+'$','--format','{{.Names}}']).trim());}catch(error){errors.push(error);}}
 if(errors.length)throw new AggregateError(errors,'File queue cleanup failed');
}
console.log(JSON.stringify({kind:'worker_file_delete_real_queue',images,jobs:3,independentNodeChecks:3,uid:65534,cleanup:'verified',mediaTouched:'synthetic-files-only',fullQueueAcceptance:false}));

/** dockerAsync 等待参数 args 对应的真实进程结束；返回 stdout，非零退出携带 stdout/stderr。 */
function dockerAsync(args){return new Promise((resolve,reject)=>{const child=spawn('docker',args,{stdio:['ignore','pipe','pipe']});let stdout='',stderr='';child.stdout.on('data',data=>{stdout+=data});child.stderr.on('data',data=>{stderr+=data});child.once('error',reject);child.once('close',code=>{if(code===0)resolve(stdout);else reject(new Error('Docker client failed: '+code+'\n'+stdout+'\n'+stderr));});});}
