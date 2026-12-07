/** 从已下载的固定Node源码包构建私有zlib；参数为源码包绝对路径和全新仓库外目录。校验官方SHA后仅解压deps/zlib，在无网络冻结构建镜像编译，不修改第三方C源码。 */
import assert from'node:assert/strict';
import{execFileSync}from'node:child_process';
import{createHash}from'node:crypto';
import{chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync}from'node:fs';
import{dirname,resolve}from'node:path';
import{fileURLToPath}from'node:url';
const[archiveArg,outputArg]=process.argv.slice(2);
assert(archiveArg?.startsWith('/')&&outputArg?.startsWith('/'),'Explicit archive and fresh absolute output required');
const archive=resolve(archiveArg),output=resolve(outputArg),repository=resolve(dirname(fileURLToPath(import.meta.url)),'../../../..');
assert(!existsSync(output)&&output!==repository&&!output.startsWith(repository+'/'),'Fresh output outside repository required');
const expected='4f5379796280cdaeb0c2f358fd04b6a16cc4fb7dfa83b5a8c91a9d963b435231';
assert.equal(createHash('sha256').update(readFileSync(archive)).digest('hex'),expected,'Node source archive checksum differs');
mkdirSync(output,{recursive:true,mode:0o700});chmodSync(output,0o700);mkdirSync(resolve(output,'source'));
execFileSync('tar',['-xJf',archive,'--strip-components=3','-C',resolve(output,'source'),'node-v24.22.1/deps/zlib']);
const image='sha256:bbb0b4ab8de165b1e11c4c04ef423e9054e6a34cff3f214de7ce38c83e42dfaa';
const common=['run','--rm','--network','none','--read-only','--tmpfs','/tmp','--entrypoint','cmake',
 '-e','PKG_CONFIG_LIBDIR=/usr/lib/x86_64-linux-gnu/pkgconfig:/usr/share/pkgconfig','-e','PKG_CONFIG_PATH=',
 '-v',resolve(repository,'server/go-api/tools')+':/tools:ro','-v',output+':/out',image];
const configure=execFileSync('docker',[...common,'-G','Ninja','-S','/tools/profile-image','-B','/out/build','-DCMAKE_BUILD_TYPE=Release','-DUNIMICH_PHOTO_ZLIB_SOURCE=/out/source'],{encoding:'utf8',maxBuffer:1024*1024});
writeFileSync(resolve(output,'configure.log'),configure);
const build=execFileSync('docker',[...common,'--build','/out/build','--target','unimich-photo-zlib','-j','2'],{encoding:'utf8',maxBuffer:1024*1024});
writeFileSync(resolve(output,'build.log'),build);
const library=resolve(output,'build/libz.so.1.3.2.1'),bytes=readFileSync(library);
assert(bytes.subarray(0,4).equals(Buffer.from([127,69,76,70])),'Shared library ELF required');
const receipt={source:'https://nodejs.org/dist/v24.22.1/node-v24.22.1.tar.xz',archiveSHA256:expected,builder:image,library,librarySHA256:createHash('sha256').update(bytes).digest('hex'),bytes:bytes.length,scope:'Original zlib C sources only; no Node runtime'};
writeFileSync(resolve(output,'build-receipt.json'),JSON.stringify(receipt,null,2));console.log(JSON.stringify(receipt));
