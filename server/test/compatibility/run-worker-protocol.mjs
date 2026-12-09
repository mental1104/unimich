/**
 * 冻结 Node BullMQ 6.4 生产 -> 原生 Go 消费 -> Node 独立回读的隔离协议测试。
 * 本机依赖 Go、Docker 和已存在的 postgres:16-alpine、valkey/valkey:9-alpine、r318 worker 镜像。
 * GO 可指定工具链；所有程序/数据仅进入随机名称且带本轮标签的容器，无宿主端口和业务卷。
 * PostgreSQL 使用 network=none，Valkey 和客户端仅共享该私有 loopback；finally 验证清理。
 * 不读取生产凭据、队列或图库；通过结果不表示完整 JobService 生命周期已迁移。
 */
import assert from 'node:assert/strict';
import { randomBytes } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { mkdirSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { setTimeout } from 'node:timers/promises';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../../..');
const build = resolve(root, 'build');
const temporary = resolve(build, 'go-worker-tmp');
mkdirSync(temporary, { recursive: true });
execFileSync(process.env.GO || 'go', ['-C', resolve(root, 'server'), 'test', '-c', '-o', resolve(build, 'worker-protocol.test'),
  './internal/adapters/jobqueue'], { env: { ...process.env, CGO_ENABLED: '0', GOTMPDIR: temporary }, stdio: 'inherit' });

/** docker 执行参数列表，返回文本；失败保留 Docker 诊断，不通过 shell 插值。 */
function docker(args) { return execFileSync('docker', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }); }
/** image 把本地标签解析为不可变 ID，整轮测试固定该镜像。 */
function image(name) { return JSON.parse(docker(['image', 'inspect', name]))[0].Id; }
/** ready 有界等待本轮容器中的专用服务；传入的 Docker 参数不包含生产地址。 */
async function ready(args) {
  for (let attempt = 0; attempt < 80; attempt++) {
    try { docker(args); return; } catch { await setTimeout(250); }
  }
  throw new Error('Isolated worker dependency did not become ready');
}

const prefix = 'unimich-worker-protocol-' + randomBytes(6).toString('hex');
const database = 'unimich_worker_test_' + randomBytes(6).toString('hex');
const images = { postgres: image('postgres:16-alpine'), valkey: image('valkey/valkey:9-alpine'),
  node: image('unimich-worker:lean-20261207-r318') };
const owned = [];
/** create 创建并记录 name 所属容器；调用方提供显式镜像和命令，不继承原 worker 启动器。 */
function create(name, args) {
  docker(['create', '--name', name, '--label', 'com.unimich.worker-protocol=' + prefix, '--no-healthcheck', ...args]);
  owned.push(name);
}
try {
  const pg = prefix + '-pg', redis = prefix + '-redis', node = prefix + '-node';
  create(pg, ['--network', 'none', '--memory', '512m', '--tmpfs', '/var/lib/postgresql/data:size=256m',
    '-e', 'POSTGRES_HOST_AUTH_METHOD=trust', '-e', 'POSTGRES_DB=' + database, images.postgres]);
  create(redis, ['--network', 'container:' + pg, '--memory', '128m', images.valkey, 'valkey-server', '--save', '', '--appendonly', 'no']);
  create(node, ['--network', 'container:' + pg, '--entrypoint', 'sh', images.node, '-c', 'sleep infinity']);
  docker(['start', pg]); docker(['start', redis]); docker(['start', node]);
  await ready(['exec', pg, 'pg_isready', '-h', '127.0.0.1', '-U', 'postgres', '-d', database]);
  await ready(['exec', redis, 'valkey-cli', 'ping']);
  const details = JSON.parse(docker(['inspect', pg]))[0];
  assert.equal(details.HostConfig.NetworkMode, 'none');
  assert.equal(Object.keys(details.HostConfig.PortBindings || {}).length, 0);
  docker(['cp', resolve(root, 'server/test/compatibility/worker-protocol-fixture.cjs'), node + ':/tmp/worker-fixture.cjs']);
  console.log(docker(['exec', node, 'node', '/tmp/worker-fixture.cjs', 'seed']).trim());
  docker(['cp', resolve(build, 'worker-protocol.test'), pg + ':/tmp/worker-protocol.test']);
  console.log(docker(['exec', '-e', 'UNIMICH_WORKER_PROTOCOL_TEST=isolated', '-e',
    'UNIMICH_WORKER_TEST_DATABASE_URL=postgres://postgres@127.0.0.1/' + database + '?sslmode=disable',
    pg, '/tmp/worker-protocol.test', '-test.run', '^TestConsumer(SessionCleanupProtocol|GracefulShutdown|ForcedShutdown|PermanentFailure|Abort|DynamicConcurrency)$', '-test.v']).trim());
  console.log(docker(['exec', node, 'node', '/tmp/worker-fixture.cjs', 'check']).trim());
} finally {
  const errors = [];
  for (const name of owned.reverse()) {
    try {
      const details = JSON.parse(docker(['inspect', name]))[0];
      assert.equal(details.Config.Labels['com.unimich.worker-protocol'], prefix, 'Refusing to remove foreign container');
      docker(['rm', '--force', '--volumes', name]);
      assert(!docker(['ps', '-a', '--filter', 'name=^/' + name + '$', '--format', '{{.Names}}']).trim());
    } catch (error) { errors.push(error); }
  }
  if (errors.length) throw new AggregateError(errors, 'Worker protocol cleanup failed');
}
console.log(JSON.stringify({ kind: 'worker_consumer_protocol_only', images, isolated: true, cleanup: 'verified',
  fullTaskLifecycleAcceptance: false }));
