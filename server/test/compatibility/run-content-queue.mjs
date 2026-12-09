/** 用无网络、无持久卷的独占 Redis 跑真实 BullMQ DAG 测试。输入：已编译 build/content-queue.test；输出：断言与清理回执。 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { setTimeout } from 'node:timers/promises';
const root = resolve(dirname(fileURLToPath(import.meta.url)), '../../..');
const owner = 'unimich-content-queue-' + randomBytes(6).toString('hex');
/** docker 仅接收参数数组 args，失败抛出错误；不经过 shell。 */
function docker(args) { return execFileSync('docker', args, { encoding: 'utf8', maxBuffer: 1024 * 1024 }); }
let created = false;
try {
  const image = docker(['image', 'inspect', 'valkey/valkey:9', '--format', '{{.Id}}']).trim();
  docker(['create', '--name', owner, '--label', 'com.unimich.content-queue-test=' + owner,
    '--network', 'none', '--memory', '128m', image, 'valkey-server', '--save', '', '--appendonly', 'no']);
  created = true;
  docker(['cp', resolve(root, 'build/content-queue.test'), owner + ':/tmp/content-queue.test']);
  docker(['start', owner]);
  let ready = false;
  for (let attempt = 0; attempt < 40; attempt++) {
    try { assert.equal(docker(['exec', owner, 'redis-cli', 'ping']).trim(), 'PONG'); ready = true; break; }
    catch { await setTimeout(100); }
  }
  assert(ready);
  assert.equal(docker(['exec', owner, 'redis-cli', '-n', '15', 'dbsize']).trim(), '0');
  process.stdout.write(docker(['exec', '-e', 'UNIMICH_CONTENT_QUEUE_TEST_ADDR=127.0.0.1:6379', owner,
    '/tmp/content-queue.test', '-test.run', '^TestContentIndexOwnedRedis$', '-test.v', '-test.timeout', '25s']));
} finally {
  if (created) {
    const container = JSON.parse(docker(['inspect', owner]))[0];
    assert.equal(container.Config.Labels['com.unimich.content-queue-test'], owner);
    docker(['rm', '--force', '--volumes', owner]);
    assert.equal(docker(['ps', '-a', '--filter', 'name=^/' + owner + '$', '--format', '{{.Names}}']).trim(), '');
    console.log(JSON.stringify({ kind: 'content_index_queue', isolatedRedisRemoved: true, productionTouched: false }));
  }
}
