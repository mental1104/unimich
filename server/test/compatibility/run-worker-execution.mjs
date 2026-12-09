/**
 * 对照冻结 TypeScript JobService 与 Go 执行器的真实调用顺序，限定为依赖边界组件差分。
 * 使用共享固定夹具，事件/账本/后续为记录器；不把此结果声称为真实数据库或事件消费者验收。
 * 依赖本机 Go、Docker 和已存在的 r318 worker 镜像；GO 可指定工具链。无网络、无业务卷。
 * 原始输出保存在已忽略的 build/，finally 只删除本轮带所有权标签的容器及匿名卷。
 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../../..');
const build = resolve(root, 'build');
const temporary = resolve(build, 'go-worker-tmp');
mkdirSync(temporary, { recursive: true });
execFileSync(process.env.GO || 'go', ['-C', resolve(root, 'server'), 'test', '-c', '-o', resolve(build, 'worker-execution.test'), './internal/application'],
  { env: { ...process.env, CGO_ENABLED: '0', GOTMPDIR: temporary }, stdio: 'inherit' });
/** docker 仅执行显式参数列表并返回文本，失败向调用方保留原诊断。 */
function docker(args) { return execFileSync('docker', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }); }
const name = 'unimich-worker-execution-' + randomBytes(6).toString('hex');
const image = JSON.parse(docker(['image', 'inspect', 'unimich-worker:lean-20261207-r318']))[0].Id;
let created = false;
try {
  docker(['create', '--name', name, '--label', 'com.unimich.execution-test=' + name, '--no-healthcheck',
    '--network', 'none', '--entrypoint', 'sh', image, '-c', 'sleep infinity']);
  created = true;
  for (const [source, target] of [
    [resolve(root, 'server/test/compatibility/worker-execution-cases.json'), '/tmp/worker-execution-cases.json'],
    [resolve(root, 'server/test/compatibility/worker-execution-fixture.cjs'), '/tmp/worker-execution-fixture.cjs'],
    [resolve(build, 'worker-execution.test'), '/tmp/worker-execution.test'],
  ]) docker(['cp', source, name + ':' + target]);
  docker(['start', name]);
  const originalText = docker(['exec', name, 'node', '/tmp/worker-execution-fixture.cjs']);
  const original = JSON.parse(originalText);
  assert.equal(original.kind, 'worker_execution_control_flow_only');
  writeFileSync(resolve(build, 'worker-execution-original.json'), originalText);
  docker(['cp', resolve(build, 'worker-execution-original.json'), name + ':/tmp/worker-execution-original.json']);
  console.log(JSON.stringify({ phase: 'original', image, cases: original.cases.length, methodSHA256: original.originalMethodSHA256 }));
  console.log(docker(['exec', '-e', 'UNIMICH_WORKER_EXECUTION_EXPECTED=/tmp/worker-execution-original.json', name,
    '/tmp/worker-execution.test', '-test.run', '^TestWorkerExecutionAgainstTypeScript$', '-test.v']).trim());
} finally {
  if (created) {
    const details = JSON.parse(docker(['inspect', name]))[0];
    assert.equal(details.Config.Labels['com.unimich.execution-test'], name, 'Refusing to remove foreign container');
    assert.equal(details.HostConfig.NetworkMode, 'none');
    docker(['rm', '--force', '--volumes', name]);
    assert(!docker(['ps', '-a', '--filter', 'name=^/' + name + '$', '--format', '{{.Names}}']).trim());
  }
}
console.log(JSON.stringify({ kind: 'worker_execution_control_flow_only', cleanup: 'verified', productionDependencies: false }));
