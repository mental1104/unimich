/**
 * 用专属 PostgreSQL 验证原生 Go SessionCleanup 与任务阶段账本 SQL；不接触应用配置、生产数据库或媒体。
 * 依赖本机 Go/Docker 和已有 postgres:16-alpine 镜像；GO 可指定工具链，构建产物在 build/。
 * 容器使用 network=none、无端口、临时内存数据目录；finally 仅删除本轮随机名称和标签的容器。
 * 任意构建、断言或清理失败均非零退出；测试通过只证明会话清理用例，不代表 BullMQ 已迁移。
 */
import assert from 'node:assert/strict';
import { randomBytes } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { mkdirSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { setTimeout } from 'node:timers/promises';

const repository = resolve(dirname(fileURLToPath(import.meta.url)), '../../..');
const temporary = resolve(repository, 'build/go-worker-tmp');
const binary = resolve(repository, 'build/worker-postgres.test');
mkdirSync(temporary, { recursive: true });
execFileSync(process.env.GO || 'go', ['-C', resolve(repository, 'server'), 'test', '-c', '-o', binary,
  './internal/adapters/postgres'], {
  env: { ...process.env, CGO_ENABLED: '0', GOTMPDIR: temporary }, stdio: 'inherit',
});

/** docker 对明确参数调用 Docker；返回标准输出，命令失败保留非零退出与诊断。 */
function docker(args) {
  return execFileSync('docker', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
}

const name = 'unimich-worker-test-' + randomBytes(6).toString('hex');
const database = 'unimich_worker_test_' + randomBytes(6).toString('hex');
const image = JSON.parse(docker(['image', 'inspect', 'postgres:16-alpine']))[0].Id;
let created = false;
try {
  docker(['create', '--name', name, '--label', 'com.unimich.test-owner=' + name, '--network', 'none',
    '--memory', '512m', '--tmpfs', '/var/lib/postgresql/data:size=256m', '-e', 'POSTGRES_HOST_AUTH_METHOD=trust',
    '-e', 'POSTGRES_DB=' + database, image]);
  created = true;
  const details = JSON.parse(docker(['inspect', name]))[0];
  assert.equal(details.Config.Labels['com.unimich.test-owner'], name);
  assert.equal(details.HostConfig.NetworkMode, 'none');
  assert.equal(Object.keys(details.HostConfig.PortBindings || {}).length, 0);
  docker(['start', name]);
  // 等待本轮新数据库就绪；这段有界等待不属于生产 worker 的轮询。
  let ready = false;
  for (let attempt = 0; attempt < 80; attempt++) {
    try { docker(['exec', name, 'pg_isready', '-h', '127.0.0.1', '-U', 'postgres', '-d', database]); ready = true; break; }
    catch { await setTimeout(250); }
  }
  assert(ready, 'Isolated PostgreSQL did not become ready');
  docker(['cp', binary, name + ':/tmp/worker-postgres.test']);
  console.log(docker(['exec', '-e', 'UNIMICH_WORKER_TEST_DATABASE_URL=postgres://postgres@127.0.0.1/' + database + '?sslmode=disable',
    name, '/tmp/worker-postgres.test', '-test.run', '^Test(SessionCleanupPostgres|WorkerTaskLedgerPostgres)$', '-test.v']).trim());
} finally {
  if (created) {
    const details = JSON.parse(docker(['inspect', name]))[0];
    assert.equal(details.Config.Labels['com.unimich.test-owner'], name, 'Refusing to remove foreign container');
    docker(['rm', '--force', '--volumes', name]);
    assert(!docker(['ps', '-a', '--filter', 'name=^/' + name + '$', '--format', '{{.Names}}']).trim(), 'Test container remains');
  }
}
console.log(JSON.stringify({ kind: 'worker_session_cleanup_and_ledger_sql_only', postgresImage: image,
  network: 'none', cleanup: 'verified', bullmqAcceptance: false }));
