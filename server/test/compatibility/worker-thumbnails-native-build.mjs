/** 只在离线自有构建容器编译原生图片扩展，返回独立工件；不升级部署或挂载图库。 */
import assert from'node:assert/strict';
import{execFileSync}from'node:child_process';
import{randomBytes,createHash}from'node:crypto';
import{mkdirSync,readFileSync}from'node:fs';
import{resolve}from'node:path';
/** prepareWorkerThumbnailsNative 编译root下现有头像工具及worker扩展，build为本轮可写工件目录。
 * 返回binary与不可变builder摘要；全部容器按随机owner标签回收，不启动任何业务服务。 */
export function prepareWorkerThumbnailsNative(root,build){
 const owner='unimich-worker-thumbnails-native-'+randomBytes(6).toString('hex'),label='com.unimich.worker-thumbnail-builder',directory=resolve(build,owner);mkdirSync(directory,{recursive:true});
 /** docker 使用参数数组调用固定命令，错误保留原stderr，不经shell解释。 */
 const docker=args=>execFileSync('docker',args,{encoding:'utf8',maxBuffer:4*1024*1024});
 const builder=JSON.parse(docker(['image','inspect','unimich-native-image-builder:r198']))[0].Id;
 let created=false;
 try{
  docker(['create','--name',owner,'--label',label+'='+owner,'--network','none','--entrypoint','sh',builder,'-c','sleep infinity']);created=true;
  docker(['cp',resolve(root,'server/tools/profile-image/main.cpp'),owner+':/tmp/worker_thumbnails_main.cpp']);docker(['cp',resolve(root,'server/tools/profile-image/worker_thumbnails.hpp'),owner+':/tmp/worker_thumbnails.hpp']);docker(['start',owner]);
  const flags=docker(['exec',owner,'pkg-config','--cflags','--libs','vips-cpp']).trim().split(/\s+/);
  docker(['exec',owner,'g++','-std=c++20','-O2','-Wall','-Wextra','-Wpedantic','-Wconversion','-Wshadow','-Werror','/tmp/worker_thumbnails_main.cpp','-o','/tmp/unimich-profile-image',...flags]);
  const binary=resolve(directory,'unimich-profile-image');docker(['cp',owner+':/tmp/unimich-profile-image',binary]);return{binary,builder,sha256:createHash('sha256').update(readFileSync(binary)).digest('hex')};
 }finally{
  if(created){const details=JSON.parse(docker(['inspect',owner]))[0];assert.equal(details.Config.Labels[label],owner,'Refusing to remove foreign native builder');docker(['rm','--force','--volumes',owner]);assert(!docker(['ps','-a','--filter','name=^/'+owner+'$','--format','{{.Names}}']).trim());}
 }
}
