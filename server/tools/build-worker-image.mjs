/** 从明确的不可变生产来源构建独立 worker 镜像，不重编译或升级后台程序。
 * 参数为来源 sha256 ID、unimich-worker 输出标签、全新仓库外绝对上下文；需要本地 Docker。
 * 仅读取镜像公开元数据，创建冻结本地标签和构建目录，不启动服务、不挂载业务卷或修改部署。
 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
import {execFileSync} from 'node:child_process';

/** build 验证来源、还原 scratch 阶段不会继承的公开 ENV，再调用 Docker 构建三层运行镜像。
 * 工具层、原后台程序层和监督器层分别缓存；任何来源漂移或疑似私有环境均拒绝构建。
 */
function build(source, tag, output) {
  assert.match(source || '', /^sha256:[a-f0-9]{64}$/);
  assert.match(tag || '', /^unimich-worker:[a-zA-Z0-9_.-]+$/);
  assert(output?.startsWith('/') && !fs.existsSync(output), 'Fresh external absolute context required');
  const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
  const repository = path.resolve(root, '..');
  assert(path.resolve(output) !== repository && !path.resolve(output).startsWith(repository + '/'), 'Build context must be outside repository');
  const image = JSON.parse(execFileSync('docker', ['image', 'inspect', source]))[0];
  assert.equal(image.Id, source);
  const allowed = /^(PATH|NODE_VERSION|YARN_VERSION|LD_LIBRARY_PATH|XDG_DATA_DIRS|MAGICK_CONFIGURE_PATH|NODE_ENV|NVIDIA_DRIVER_CAPABILITIES|NVIDIA_VISIBLE_DEVICES|VK_DRIVER_FILES|IMMICH_(BUILD(?:_URL|_IMAGE|_IMAGE_URL)?|REPOSITORY(?:_URL)?|SOURCE_(REF|COMMIT|URL)|FORK_INSTA360_ENABLED|WORKERS_INCLUDE))$/;
  for (const entry of image.Config.Env || []) {
    assert(allowed.test(entry.split('=')[0]) && !/[\r\n]/.test(entry), 'Only original public image environment permitted');
  }
  fs.mkdirSync(output, {recursive: true, mode: 0o700});
  const frozenTag = 'unimich-worker-source:' + source.slice(7);
  execFileSync('docker', ['tag', source, frozenTag]);
  assert.equal(JSON.parse(execFileSync('docker', ['image', 'inspect', frozenTag]))[0].Id, source);
  const marker = '# SOURCE_ENVIRONMENT：构建器在这里恢复冻结来源镜像的公开环境元数据。';
  const template = fs.readFileSync(path.join(root, 'Dockerfile.worker'), 'utf8');
  assert(template.includes(marker));
  const environment = 'ENV ' + image.Config.Env.map(entry => {
    const separator = entry.indexOf('=');
    return entry.slice(0, separator) + '=' + JSON.stringify(entry.slice(separator + 1)).replaceAll('$', '\\$');
  }).join(' \\\n    ');
  fs.writeFileSync(path.join(output, 'Dockerfile'), template.replace(marker, environment));
  fs.copyFileSync(path.join(root, 'runtime/microservices-supervisor.mjs'), path.join(output, 'microservices-supervisor.mjs'));
  execFileSync('docker', ['build', '--build-arg', 'IMMICH_WORKER_BASE=' + frozenTag, '-t', tag, output], {stdio: 'inherit'});
  const result = JSON.parse(execFileSync('docker', ['image', 'inspect', tag]))[0];
  const receipt = {sourceImage: source, sourceSize: image.Size, image: result.Id, size: result.Size,
    layers: result.RootFS.Layers.length, removed: ['/build/www', '/usr/src/app/cli', '/usr/src/app/server/bin/immich'],
    sourceEnvironmentPreserved: image.Config.Env.every(entry => result.Config.Env.includes(entry) || entry.startsWith('IMMICH_WORKERS_INCLUDE='))};
  assert(receipt.sourceEnvironmentPreserved);
  fs.writeFileSync(output + '.source.json', JSON.stringify(receipt, null, 2) + '\n', {mode: 0o600});
  console.log(JSON.stringify(receipt));
}

build(...process.argv.slice(2));
