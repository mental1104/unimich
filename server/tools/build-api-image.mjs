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
  assert(binary.subarray(0, 4).equals(Buffer.from([127, 69, 76, 70])), 'API ELF binary required');
  assert(fs.readFileSync(path.join(context, 'content-inventory')).subarray(0, 4).equals(Buffer.from([127, 69, 76, 70])), 'Content inventory ELF binary required');
  for (const name of ['postgres-runtime', 'compression-runtime', 'profile-image-runtime', 'panorama-runtime',
    'search-unicode-runtime', 'photo-edit-metadata-runtime', 'photo-edit-image-runtime', 'restic-runtime',
    'restic-proxy-runtime', 'geodata', 'identity', 'certs', 'notices', 'build-versions', 'web-runtime']) {
    assert(fs.statSync(path.join(context, name)).isDirectory(), 'Missing API runtime layer: ' + name);
  }
  let revision = process.env.UNIMICH_SOURCE_REVISION || 'unknown';
  // 源码归档可以没有Git；本地检出在业务层记录实际HEAD，不把版本写入工具层。
  if (revision === 'unknown') {
    try { revision = execFileSync('git', ['rev-parse', 'HEAD'], {cwd: repository, encoding: 'utf8'}).trim(); }
    catch { /* 源码归档保留unknown标记。 */ }
  }
  assert(/^(?:[a-f0-9]{40}|unknown)$/.test(revision), 'Invalid source revision');
  execFileSync('docker', ['build', '--build-arg', 'UNIMICH_SOURCE_REVISION=' + revision, '-f', path.join(server, 'Dockerfile.api'), '-t', tag, context], {stdio: 'inherit'});
  const image = JSON.parse(execFileSync('docker', ['image', 'inspect', tag]))[0];
  console.log(JSON.stringify({image: image.Id, size: image.Size, layers: image.RootFS.Layers.length}));
}

build(...process.argv.slice(2));
