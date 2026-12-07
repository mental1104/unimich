/** 为修图工具生成独立稳定层；参数为工具ELF、全新仓库外目录、配套私有zlib ELF。只复制公共依赖/原策略/来源，不含Node/应用/用户数据。 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { chmodSync, copyFileSync, existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const [binaryArg, outputArg, zlibArg] = process.argv.slice(2);
assert(binaryArg?.startsWith('/') && outputArg?.startsWith('/') && zlibArg?.startsWith('/'), 'Absolute image binary, fresh output and private zlib required');
const binary = resolve(binaryArg), output = resolve(outputArg);
const repository = resolve(dirname(fileURLToPath(import.meta.url)), '../../../..');
assert(!existsSync(output) && output !== repository && !output.startsWith(repository + '/'), 'Fresh runtime outside repository required');
assert(readFileSync(binary).subarray(0, 4).equals(Buffer.from([127, 69, 76, 70])), 'Native ELF required');
assert(readFileSync(zlibArg).subarray(0,4).equals(Buffer.from([127,69,76,70])),'Private zlib ELF required');
mkdirSync(output, { recursive: true, mode: 0o700 });
chmodSync(output, 0o700);
const source = 'sha256:cbcc339d27998713a88421c80824bdb2b8e91f8a7966f326c1c9c3d301ceb754';
const script = String.raw`
const fs=require('fs'),path=require('path'),crypto=require('crypto'),files=[];
/** 复制明确的公共 source 到镜像内同名位置；记录 bytes/hash，无秘密输入或符号链接跟随。 */
function copy(source) {
  if(!fs.statSync(source).isFile()||fs.lstatSync(source).isSymbolicLink())throw Error('Regular public file required');
  const target=path.join('/out',source);fs.mkdirSync(path.dirname(target),{recursive:true});fs.copyFileSync(source,target);fs.chmodSync(target,0o644);
  const bytes=fs.readFileSync(target);files.push({path:source,bytes:bytes.length,sha256:crypto.createHash('sha256').update(bytes).digest('hex')});
}
for(const directory of ['/usr/local/lib/ImageMagick-7.1.2/modules-Q16HDRI/coders','/usr/local/lib/ImageMagick-7.1.2/modules-Q16HDRI/filters']) {
  for(const name of fs.readdirSync(directory).sort())if(name.endsWith('.la'))copy(path.join(directory,name));
}
copy('/etc/ImageMagick/policy.xml');
process.stdout.write(JSON.stringify(files));
`;
const files = JSON.parse(execFileSync('docker', ['run', '--rm', '--network', 'none', '--read-only',
  '--user', `${process.getuid()}:${process.getgid()}`,
  '--entrypoint', 'node', '-v', output + ':/out', source, '-e', script], { encoding: 'utf8', maxBuffer: 1024 * 1024 }));
const target = resolve(output, 'usr/local/bin/unimich-photo-edit-image');
mkdirSync(dirname(target), { recursive: true });
copyFileSync(binary, target);
chmodSync(target, 0o755);
const binaryHash = createHash('sha256').update(readFileSync(target)).digest('hex');
const privateZlib=resolve(output,'usr/local/lib/unimich-photo-edit/libz.so.1');
mkdirSync(dirname(privateZlib),{recursive:true});copyFileSync(zlibArg,privateZlib);chmodSync(privateZlib,0o644);
const notices = resolve(output, 'usr/share/doc/unimich/photo-edit-image');
mkdirSync(notices, { recursive: true });
for (const name of ['SHARP-LICENSE', 'LIBVIPS-LICENSE', 'IMAGEMAGICK-LICENSE']) {
  copyFileSync(resolve(repository, 'server/go-api/runtime/notices/profile-image', name), resolve(notices, name));
}
copyFileSync(resolve(repository,'server/go-api/runtime/notices/photo-edit-image/ZLIB-LICENSE'),resolve(notices,'ZLIB-LICENSE'));
copyFileSync(resolve(repository,'server/go-api/runtime/notices/photo-edit-image/ZLIB-SOURCE.json'),resolve(notices,'ZLIB-SOURCE.json'));
const manifest = { kind: 'native_photo_edit_image_runtime', source, binarySHA256: binaryHash, files,
  dependencies: 'ELF libraries and codec modules reused from the existing frozen profile-image layer',
  requiredEnvironment: { MAGICK_CONFIGURE_PATH: '/etc/ImageMagick',LD_LIBRARY_PATH:'/usr/local/lib/unimich-photo-edit:/usr/local/lib:/lib/x86_64-linux-gnu:/usr/lib/x86_64-linux-gnu' },
  privateZlibSHA256:createHash('sha256').update(readFileSync(privateZlib)).digest('hex'),
  algorithmSource: 'Sharp 0.35.5 pipeline.cc/common.cc/operations.cc; Apache-2.0, Lovell Fuller and others',
  excluded: ['Node', 'TypeScript application', 'database credentials', 'personal media'] };
writeFileSync(resolve(notices, 'SOURCE.json'), JSON.stringify(manifest, null, 2));
console.log(JSON.stringify({ output, binarySHA256: binaryHash, publicSupportFiles: files.length }));
