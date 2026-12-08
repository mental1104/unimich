/** 替换独占隔离栈的 API/worker 候选并保存旧启动证据。参数：已有私有状态目录、API 标签、worker 标签；不动生产。 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFileSync, writeFileSync, copyFileSync, chmodSync } from 'node:fs';
import { createHash } from 'node:crypto';
import { isAbsolute, resolve } from 'node:path';
const [directory, api, worker] = process.argv.slice(2);
assert(directory && isAbsolute(directory));
assert.match(api ?? '', /^unimich-api:[a-zA-Z0-9_.-]+$/);
assert.match(worker ?? '', /^unimich-worker:[a-zA-Z0-9_.-]+$/);
const state = resolve(directory), file = state + '/compose.json', identityFile = state + '/identity.json';
const compose = JSON.parse(readFileSync(file)), identity = JSON.parse(readFileSync(identityFile));
assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(state).digest('hex').slice(0, 10));
assert.equal(compose.name, identity.project);
/** docker 以固定参数 args 调用 Docker，不使用 shell 展开或输出任何环境凭据。 */
function docker(args) { return execFileSync('docker', args, { maxBuffer: 32 * 1024 * 1024 }); }
for (const role of ['api', 'worker', 'database', 'redis']) {
  const container = JSON.parse(docker(['inspect', identity.project + '-' + role + '-1']))[0];
  assert.equal(container.Config.Labels['com.docker.compose.project'], identity.project);
  assert.equal(Object.keys(container.HostConfig.PortBindings ?? {}).length, 0);
  assert(container.Mounts.every(value => value.Type === 'volume' && value.Name.startsWith(identity.project + '_')));
}
const args = ['compose', '-p', identity.project, '-f', file];
docker([...args, 'stop', 'api', 'worker']);
const stamp = Date.now(), log = state + '/startup-' + stamp + '.log';
writeFileSync(log, docker([...args, 'logs', '--no-color']), { mode: 0o600 }); chmodSync(log, 0o600);
for (const [source, name] of [[file, 'compose'], [identityFile, 'identity']]) copyFileSync(source, state + '/' + name + '-' + stamp + '.json');
for (const [role, tag] of [['api', api], ['worker', worker]]) {
  const id = docker(['image', 'inspect', tag, '--format', '{{.Id}}']).toString().trim();
  assert.match(id, /^sha256:[a-f0-9]{64}$/);
  compose.services[role].image = id; identity[role] = id;
}
writeFileSync(file, JSON.stringify(compose, null, 2), { mode: 0o600 });
writeFileSync(identityFile, JSON.stringify(identity, null, 2), { mode: 0o600 });
docker([...args, 'up', '-d', '--no-deps', '--force-recreate', 'api', 'worker']);
console.log(JSON.stringify({ project: identity.project, api: identity.api, worker: identity.worker, productionTouched: false }));
