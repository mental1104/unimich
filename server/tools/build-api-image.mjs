/** 从已准备的仓库外工具上下文构建API镜像，稳定工具层在前，Web和静态Go程序在后。
 * 参数为unimich-api标签及绝对上下文目录；只构建本地镜像，不运行容器、部署或读取业务卷。
 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
import {execFileSync} from 'node:child_process';

/** build 验证公开上下文及静态ELF程序，使用仓库维护的Dockerfile构建并输出镜像ID/大小收据。
 * tag只能是本地产品标签，context须在仓库外；Docker失败保留现场，不修改来源上下文。
 */
function build(tag, context) {
  assert.match(tag || '', /^unimich-api:[a-zA-Z0-9_.-]+$/);
  assert(context && path.isAbsolute(context), 'Absolute API build context required');
  context = fs.realpathSync(context);
  const server = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
  const repository = path.dirname(server);
  assert(context !== repository && !context.startsWith(repository + path.sep), 'Build context must be outside repository');
  const binary = fs.readFileSync(path.join(context, 'binary'));
  assert(binary.length >= 20 && binary[4] === 2 && binary[5] === 1 && binary.readUInt16LE(18) === 62, 'Linux amd64 binary required');
  assert(binary.subarray(0, 4).equals(Buffer.from([127, 69, 76, 70])), 'API ELF binary required');
  const inventory = fs.readFileSync(path.join(context, 'content-inventory'));
  assert(inventory.length >= 20 && inventory[4] === 2 && inventory[5] === 1 && inventory.readUInt16LE(18) === 62, 'Linux amd64 inventory required');
  assert(inventory.subarray(0, 4).equals(Buffer.from([127, 69, 76, 70])), 'Content inventory ELF binary required');
  for (const name of ['postgres-runtime', 'compression-runtime', 'profile-image-runtime', 'panorama-runtime',
    'search-unicode-runtime', 'photo-edit-metadata-runtime', 'photo-edit-image-runtime', 'restic-runtime',
    'restic-proxy-runtime', 'geodata', 'identity', 'certs', 'notices', 'build-versions', 'web-runtime']) {
    assert(fs.statSync(path.join(context, name)).isDirectory(), 'Missing API runtime layer: ' + name);
  }
  const renderer = path.join(context, 'photo-edit-image-runtime/usr/local/bin/unimich-reframe');
  if (!fs.existsSync(renderer)) {
    execFileSync('sh', [path.join(server, 'tools/reframe/build.sh'), context,
      process.env.UNIMICH_VIPS_LIBRARY || path.join(context, 'photo-edit-image-runtime/usr/local/lib/libvips.so.42')], {stdio: 'inherit'});
  }
  const elf = fs.readFileSync(renderer);
  assert(elf.subarray(0, 6).equals(Buffer.from([127,69,76,70,2,1])) && elf.readUInt16LE(18) === 62, 'Linux amd64 crop renderer required');
  let revision = process.env.UNIMICH_SOURCE_REVISION || 'unknown';
  // 源码归档可以没有Git；本地检出在业务层记录实际HEAD，不把版本写入工具层。
  if (revision === 'unknown') {
    try { revision = execFileSync('git', ['rev-parse', 'HEAD'], {cwd: repository, encoding: 'utf8'}).trim(); }
    catch { /* 源码归档保留unknown标记。 */ }
  }
  assert(/^(?:[a-f0-9]{40}|unknown)$/.test(revision), 'Invalid source revision');
  const builder = process.platform === 'darwin' ? 'container' : 'docker';
  const [program, ...prefix] = builder === 'container'
    ? ['/usr/bin/python3', path.join(repository, 'docker/mac-development/builder_guard.py')]
    : [builder, 'build'];
  execFileSync(program, [...prefix, '--platform', 'linux/amd64', '--build-arg', 'UNIMICH_SOURCE_REVISION=' + revision, '-f', path.join(server, 'Dockerfile.api'), '-t', tag, context], {stdio: 'inherit'});
  const inspected = JSON.parse(execFileSync(builder, ['image', 'inspect', tag]));
  // Docker 保持原有收据；Apple Container 使用自己的 OCI 描述，不猜测镜像 ID。
  if (builder === 'docker') {
    const image = inspected[0];
    console.log(JSON.stringify({image: image.Id, size: image.Size, layers: image.RootFS.Layers.length}));
  } else {
    console.log(JSON.stringify({builder, tag, platform: 'linux/amd64', revision, inspected}));
  }
}

build(...process.argv.slice(2));
