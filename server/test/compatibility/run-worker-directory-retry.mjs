/**
 * 原 StorageRepository.unlinkDir 与 Go 用户目录删除的真实文件/权限差分；GO 可指定工具链。
 * 两个 network=none、uid=65534 的专属容器只挂载临时 tmpfs，不访问宿主媒体或任何数据库。
 * 本地冻结 worker/原生工具镜像复用已有层；finally 只按本轮标签删除容器和匿名卷并核验。
 */
import assert from'node:assert/strict';
import{execFileSync}from'node:child_process';
import{randomBytes}from'node:crypto';
import{mkdirSync,writeFileSync}from'node:fs';
import{dirname,resolve}from'node:path';
import{fileURLToPath}from'node:url';
const root=resolve(dirname(fileURLToPath(import.meta.url)),'../../..'),build=resolve(root,'build');mkdirSync(resolve(build,'go-worker-tmp'),{recursive:true});
execFileSync(process.env.GO||'go',['-C',resolve(root,'server'),'test','-c','-o',resolve(build,'worker-directory-retry.test'),'./internal/adapters/storage'],{env:{...process.env,CGO_ENABLED:'0',GOTMPDIR:resolve(build,'go-worker-tmp')},stdio:'inherit'});
/** docker 只执行明确参数列表，失败保留真实退出码，不拼接宿主命令或私密数据。 */
function docker(args){return execFileSync('docker',args,{encoding:'utf8',maxBuffer:16*1024*1024,stdio:['ignore','pipe','pipe']});}
/** image 固定本地不可变镜像，避免验证过程中标签变化。 */
function image(name){return JSON.parse(docker(['image','inspect',name]))[0].Id;}
const images={node:image('unimich-worker:lean-20261207-r318'),native:image('unimich-search-unicode:worker-raw-pair-20261208')},owner='unimich-worker-directory-retry-'+randomBytes(6).toString('hex'),owned=[];
/** create 标记本轮容器所有权，强制非 root/无网络和临时文件系统，不继承生产启动器。 */
function create(name,args){docker(['create','--name',name,'--label','com.unimich.directory-retry-test='+owner,'--user','65534:65534','--network','none','--memory','256m','--tmpfs','/tmp:size=64m,mode=1777','--no-healthcheck',...args]);owned.push(name);}
try{
 const node=owner+'-node',native=owner+'-native';
 create(node,['-e','UNIMICH_WORKER_DIRECTORY_RETRY_TEST=isolated','--entrypoint','sh',images.node,'-c','sleep infinity']);
 docker(['cp',resolve(root,'server/test/compatibility/worker-directory-retry-fixture.cjs'),node+':/worker-directory-retry-fixture.cjs']);
 docker(['start',node]);
 // 原冻结镜像部分编译目录是 root:0700；仅调整本轮容器 COW 层读取权限，代码字节和全局镜像不变。
 docker(['exec','--user','0',node,'chmod','-R','a+rX','/usr/src/app/server/dist']);
 console.log(docker(['exec',node,'node','--expose-internals','/worker-directory-retry-fixture.cjs']).trim());
 // NAS Docker 的 archive 接口不回读此 tmpfs；通过仍在运行的容器显式读取合成 JSON，保留真实原始字节。
 writeFileSync(resolve(build,'worker-directory-retry-original.json'),docker(['exec',node,'node','-e','process.stdout.write(require("node:fs").readFileSync("/tmp/worker-directory-retry-original.json"))']));
 create(native,['-e','UNIMICH_WORKER_DIRECTORY_RETRY_TEST=isolated','-e','UNIMICH_WORKER_DIRECTORY_RETRY_REFERENCE=/worker-directory-retry-original.json','--entrypoint','/worker-directory-retry.test',images.native,'-test.run','^TestWorkerDirectoryRetriesAgainstTypeScript$','-test.v']);
 docker(['cp',resolve(build,'worker-directory-retry.test'),native+':/worker-directory-retry.test']);docker(['cp',resolve(build,'worker-directory-retry-original.json'),native+':/worker-directory-retry-original.json']);
 console.log(docker(['start','--attach',native]).trim());assert.equal(JSON.parse(docker(['inspect',native]))[0].State.ExitCode,0,'Go file fixture failed');
}finally{
 const errors=[];for(const name of owned.reverse()){try{const details=JSON.parse(docker(['inspect',name]))[0];assert.equal(details.Config.Labels['com.unimich.directory-retry-test'],owner,'Refusing to remove foreign container');docker(['rm','--force','--volumes',name]);assert(!docker(['ps','-a','--filter','name=^/'+name+'$','--format','{{.Names}}']).trim());}catch(error){errors.push(error);}}
 if(errors.length)throw new AggregateError(errors,'File deletion cleanup failed');
}
console.log(JSON.stringify({kind:'worker_directory_retry_boundary_differential',images,cases:12,boundaryInjection:true,realOSFaultInjection:false,uid:65534,network:'none',cleanup:'verified',productionMediaTouched:false,fullQueueAcceptance:false}));
