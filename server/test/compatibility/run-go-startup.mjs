/** 只覆盖拥有的隔离API依赖地址，验证启动失败/等待期间不开放HTTP，恢复后原worker与数据不变。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { createHash, randomBytes } from 'node:crypto';
import { execFileSync, spawnSync } from 'node:child_process';

const states = process.argv.slice(2);
assert(states.length >= 1 && states.length <= 2 && states.every(value => value.startsWith('/')));
const runID = 'startup1970-' + Date.now() + '-' + randomBytes(3).toString('hex'), results = [];
for (const state of states) {
  const identity = JSON.parse(fs.readFileSync(state + '/identity.json'));
  const originalText = fs.readFileSync(state + '/compose.json','utf8');
  const original = JSON.parse(originalText);
  assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(state).digest('hex').slice(0, 10));
  assert.equal(original.name, identity.project);
  const output = state + '/runs/' + runID;
  fs.mkdirSync(output, { recursive: true, mode: 0o700 });
  fs.writeFileSync(output + '/original-compose.json', originalText, { mode: 0o600 });
  let base, generation = 0, changed = false, failure, cleanup;
  const observations = [];
  /** inspect 校验当前角色的镜像、归属和卷，不接收任意容器目标。 */
  function inspect(role) {
    const container = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-' + role + '-1']))[0];
    assert.equal(container.Config.Labels['com.docker.compose.project'], identity.project);
    assert.equal(container.Image, identity[role === 'database' ? 'postgres' : role]);
    assert(container.Mounts.every(mount => mount.Type === 'volume' && mount.Name.startsWith(identity.project + '_')));
    return container;
  }
  const worker = inspect('worker'), database = inspect('database'), redis = inspect('redis');
  assert.equal(inspect('api').HostConfig.RestartPolicy.Name, 'no');
  const network = identity.project + '_default';
  assert(JSON.parse(execFileSync('docker', ['network', 'inspect', network]))[0].Internal);
  /** archive 记录每代实际日志；仅脱敏原环境中的密码/令牌值，不把私有Compose输出到终端。 */
  function archive() {
    const response = spawnSync('docker', ['logs', identity.project + '-api-1'], { encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 });
    assert.equal(response.status, 0);
    let text = response.stdout + '\n' + response.stderr;
    for (const [key, value] of Object.entries(original.services.api.environment)) if (/password|secret|token/i.test(key) && typeof value === 'string' && value) text = text.replaceAll(value, '<redacted>');
    fs.writeFileSync(output + '/api-' + generation++ + '.sanitized.log', text, { mode: 0o600 });
  }
  /** address 只读取当前隔离API的实际IP；即使已退出也保留最后地址供观察拒绝连接。 */
  function address() {
    const value = inspect('api').NetworkSettings.Networks?.[network]?.IPAddress;
    if (value) base = 'http://' + value + ':2283';
  }
  /** ready 使用公开ping等待当前配置的真实就绪，失败不重放有副作用的操作。 */
  async function ready() {
    const end = Date.now() + 60000;
    while (Date.now() < end) { try { address(); const response = await fetch(base + '/api/server/ping', { headers: { Connection: 'close' }, signal: AbortSignal.timeout(1000) }); if (response.ok) return; } catch {} await new Promise(resolve => setTimeout(resolve, 100)); }
    throw Error('Restored API readiness timeout');
  }
  /** configure 只重建API服务；其他角色的配置、镜像和生命周期不变，空overrides恢复原Compose。 */
  function configure(overrides = {}) {
    archive(); const next = structuredClone(original);
    Object.assign(next.services.api.environment, overrides);
    // 恢复时保留原字节；只比较布尔结果，避免失败断言打印包含私有配置的整个Compose。
    fs.writeFileSync(state + '/compose.json', Object.keys(overrides).length ? JSON.stringify(next, null, 2) : originalText, { mode: 0o600 }); changed = true;
    execFileSync('docker', ['compose', '-p', identity.project, '-f', state + '/compose.json', 'up', '-d', '--no-deps', '--force-recreate', 'api'], { stdio: 'pipe' });
    address();
  }
  /** stop 只向当前归属且无重启策略的API发送TERM；超时强制清理必须记录为失败，不能伪称正常退出。 */
  async function stop() {
    const before = inspect('api');
    if (!before.State.Running) return { alreadyExited: true, exitCode: before.State.ExitCode, oomKilled: before.State.OOMKilled };
    execFileSync('docker', ['kill', '--signal', 'TERM', before.Id], { stdio: 'pipe' });
    const end = Date.now() + 22000;
    while (Date.now() < end) { const current = inspect('api'); if (!current.State.Running) return { signal: 'SIGTERM', exitCode: current.State.ExitCode, oomKilled: current.State.OOMKilled }; await new Promise(resolve => setTimeout(resolve, 100)); }
    // 已拥有的失败测试进程不能留在后台；明确记录强制清理，随后恢复原配置，不把137计作通过。
    execFileSync('docker', ['kill', '--signal', 'KILL', before.Id], { stdio: 'pipe' });
    return { forcedCleanup: true, exitCode: 137 };
  }
  /** dataCounts 只读专属数据库，核对无测试用户/媒体被启动过程意外创建，不执行迁移或清空表。 */
  function dataCounts() { return execFileSync('docker', ['exec', identity.project + '-database-1', 'psql', '-XAtq', '-U', 'postgres', '-d', 'immich', '-c', 'SELECT(SELECT count(*)FROM asset),(SELECT count(*)FROM "user"WHERE"isAdmin"=false);'], { encoding: 'utf8' }).trim(); }
  try {
    await ready(); assert.equal(dataCounts(), '0|0');
    for (const [dependency, overrides] of [['postgres', { DB_HOSTNAME: '127.0.0.1', DB_PORT: '1' }], ['valkey', { REDIS_HOSTNAME: '127.0.0.1', REDIS_PORT: '1' }]]) {
      configure(overrides);
      const begin = Date.now(), probes = []; let current;
      const end = begin + 40000;
      do {
        current = inspect('api');
        if (!current.State.Running) break;
        address();
        try {
          const response = await fetch(base + '/api/server/ping', { headers: { Connection: 'close' }, signal: AbortSignal.timeout(350) }); await response.arrayBuffer();
          probes.push({ elapsedMs: Date.now() - begin, status: response.status });
        } catch (error) { probes.push({ elapsedMs: Date.now() - begin, error: error.cause?.code ?? error.name }); }
        fs.writeFileSync(output + '/' + dependency + '-probes.json', JSON.stringify(probes, null, 2));
        if (probes.some(probe => probe.status !== undefined)) break;
        await new Promise(resolve => setTimeout(resolve, 200));
      } while (Date.now() < end);
      const terminal = await stop(); archive();
      const observation = { dependency, configuredLoopbackPort: 1, observedMs: Date.now() - begin, exitedBeforeObservationEnd: !current.State.Running, observedHTTPResponses: probes.filter(probe => probe.status !== undefined), probeCount: probes.length, terminal };
      observations.push(observation); fs.writeFileSync(output + '/observations.json', JSON.stringify(observations, null, 2));
      assert.equal(observation.observedHTTPResponses.length, 0, 'API opened HTTP without ' + dependency);
      assert(!terminal.forcedCleanup, 'Startup did not stop after SIGTERM'); assert.equal(terminal.oomKilled, false);
      configure(); await ready();
      for (const [role, previous] of [['worker', worker], ['database', database], ['redis', redis]]) { const value = inspect(role); assert.equal(value.Id, previous.Id); assert.equal(value.State.StartedAt, previous.State.StartedAt); }
      assert.equal(dataCounts(), '0|0');
    }
  } catch (error) { failure = error.message; }
  finally {
    try {
      if (changed) { const terminal = await stop(); if (terminal.forcedCleanup) failure ??= 'Forced startup cleanup'; configure(); await ready(); }
      assert(fs.readFileSync(state + '/compose.json','utf8')===originalText,'Original Compose bytes not restored');
      assert.equal(dataCounts(), '0|0');
      for (const [role, previous] of [['worker', worker], ['database', database], ['redis', redis]]) { const value = inspect(role); assert.equal(value.Id, previous.Id); assert.equal(value.State.StartedAt, previous.State.StartedAt); }
      archive(); cleanup = { originalComposeRestored: true, apiReady: true, workerDatabaseRedisUnchanged: true, noOwnedMediaOrUsers: true };
    } catch (error) { failure ??= error.message; cleanup = { retainedForReconciliation: true }; }
  }
  const result = { runID, apiImage: identity.api, passed: !failure, failure, observations, cleanup, evidence: output, scope: 'API-only wrong dependency address, actual startup observation and restored readiness; no live database/Valkey stop, packet loss, delayed authentication or full dependency-fault corpus' };
  fs.writeFileSync(output + '/summary.json', JSON.stringify(result, null, 2)); results.push(result); if (failure) break;
}
console.log(JSON.stringify({ runID, results }, null, 2));
if (results.length !== states.length || results.some(result => !result.passed)) process.exitCode = 1;
