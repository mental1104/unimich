/** 离线编译原生图片命令，在独占容器对照原Sharp文件/像素/ICC并回归头像；不涉及真实图库。 */
import assert from'node:assert/strict';
import{execFileSync}from'node:child_process';
import{randomBytes}from'node:crypto';
import{mkdirSync}from'node:fs';
import{dirname,resolve}from'node:path';
import{fileURLToPath}from'node:url';
import{prepareWorkerThumbnailsNative}from'./worker-thumbnails-native-build.mjs';
const root=resolve(dirname(fileURLToPath(import.meta.url)),'../../..'),build=resolve(root,'build');mkdirSync(build,{recursive:true});const native=prepareWorkerThumbnailsNative(root,build),owner='unimich-worker-thumbnails-primitives-'+randomBytes(6).toString('hex'),label='com.unimich.worker-thumbnail-primitives';
mkdirSync(resolve(build,'go-worker-tmp'),{recursive:true});
execFileSync(process.env.GO||'go',['-C',resolve(root,'server'),'test','-c','-o',resolve(build,'worker-thumbnails-hash.test'),'./internal/adapters/workerthumbnails'],{env:{...process.env,CGO_ENABLED:'0',GOTMPDIR:resolve(build,'go-worker-tmp')},stdio:'inherit'});
/** docker 以固定参数执行调用，返回文本，失败原样传播stderr。 */
function docker(args){return execFileSync('docker',args,{encoding:'utf8',maxBuffer:4*1024*1024});}
const image=JSON.parse(docker(['image','inspect','unimich-worker:lean-20261207-r318']))[0].Id;let created=false;
try{docker(['create','--name',owner,'--label',label+'='+owner,'--network','none','--entrypoint','sh','-e','UNIMICH_WORKER_THUMBNAILS_NATIVE_TEST=isolated',image,'-c','sleep infinity']);created=true;docker(['cp',native.binary,owner+':/tmp/unimich-profile-image']);docker(['cp',resolve(build,'worker-thumbnails-hash.test'),owner+':/tmp/worker-thumbnails-hash.test']);docker(['cp',resolve(root,'server/test/compatibility/worker-thumbnails-native-fixture.cjs'),owner+':/tmp/worker-thumbnails-native-fixture.cjs']);docker(['start',owner]);console.log(docker(['exec',owner,'node','/tmp/worker-thumbnails-native-fixture.cjs']).trim());console.log(docker(['exec',owner,'/tmp/worker-thumbnails-hash.test','-test.run','^TestWorkerThumbnail(HashAgainstOriginal|RendererBridge)$','-test.v']).trim());docker(['cp',owner+':/tmp/worker-thumbnails-native-reference.json',resolve(build,'worker-thumbnails-native-reference.json')]);}
finally{if(created){const details=JSON.parse(docker(['inspect',owner]))[0];assert.equal(details.Config.Labels[label],owner);docker(['rm','--force','--volumes',owner]);assert(!docker(['ps','-a','--filter','name=^/'+owner+'$','--format','{{.Names}}']).trim());}}
console.log(JSON.stringify({kind:'worker_thumbnails_native_isolated',native,image,cleanup:'verified',productionMediaTouched:false,fullBusinessHandlerAcceptance:false}));
