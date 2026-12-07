/** 对照隔离API的路由及开发CORS；无鉴权请求仅访问公开/拒绝路径，临时环境覆盖只重建API并在finally恢复。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import http from 'node:http';
import { createHash, randomBytes } from 'node:crypto';
import { execFileSync } from 'node:child_process';

const states = process.argv.slice(2);
assert.equal(states.length, 2);
assert(states.every(value => value.startsWith('/')));
const runID = 'routing1970-' + Date.now() + '-' + randomBytes(3).toString('hex');
const selected = ['content-type', 'content-length', 'etag', 'vary', 'allow', 'content-security-policy', 'x-content-type-options', 'access-control-allow-origin', 'access-control-allow-methods', 'access-control-allow-headers', 'access-control-allow-credentials', 'access-control-max-age'];
const cases = [];
for (const path of ['/api/server/ping', '/api/server/ping/', '/api/SERVER/PING', '/api/SERVER/PING/', '/API/server/ping', '/api/server/ping//', '/api//server/ping', '/api/server/%70ing', '/api/server/ping?raw=1', '/api/users/me', '/api/USERS/ME/', '/api/assets/ABCdef/original/', '/api/ASSETS/ABCdef/ORIGINAL/', '/api/synthetic-not-a-route', '/api', '/api/', '/apix', '/api2/x', '/api%2Fserver/ping', '/.well-known/immich/missing', '/favicon.ico/missing', '/.well-known/immich']) {
  for (const method of ['GET', 'HEAD', 'OPTIONS']) cases.push({ label: method + ' ' + path, path, method });
}
for (const path of ['/apix?x=1', '/.well-known/immich/missing?x=1', '/api/missing?x=1', '/apix/%3Ctag%3E']) for (const method of ['GET', 'HEAD', 'OPTIONS']) cases.push({ label: method + ' ' + path, path, method });
for (const path of ['/favicon.ico', '/custom.css', '/.well-known/immich/', '/.well-known/immich//']) for (const method of ['GET', 'HEAD', 'OPTIONS']) cases.push({ label: method + ' ' + path, path, method });
for (const method of ['GET', 'HEAD']) {
  cases.push({ label: method + ' css-fresh', path: '/custom.css', method, headers: { 'If-None-Match': '*' } });
  cases.push({ label: method + ' css-empty-gzip', path: '/custom.css', method, headers: { 'Accept-Encoding': 'gzip' } });
}
for (const method of ['POST', 'PUT', 'PATCH', 'DELETE', 'TRACE']) cases.push({ label: method + ' ping', path: '/api/server/ping', method });
for (const path of ['/api/server/ping', '/api/synthetic-not-a-route', '/auth/login']) {
  for (const [label, headers] of [['origin', { Origin: 'https://synthetic.invalid' }], ['preflight', { Origin: 'https://synthetic.invalid', 'Access-Control-Request-Method': 'POST', 'Access-Control-Request-Headers': 'x-api-key,content-type' }], ['empty-preflight', {}]]) {
    cases.push({ label: label + ' ' + path, path, method: label === 'origin' ? 'GET' : 'OPTIONS', headers });
  }
}
cases.push({ label: 'malformed-before-cors', path: '/api/server/ping', method: 'OPTIONS', headers: { Origin: 'https://synthetic.invalid', 'Content-Type': 'application/json' }, body: '{' });
const results = [];
for (const state of states) {
  const identity = JSON.parse(fs.readFileSync(state + '/identity.json'));
  const original = JSON.parse(fs.readFileSync(state + '/compose.json'));
  assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(state).digest('hex').slice(0, 10));
  assert.equal(original.name, identity.project);
  const network = identity.project + '_default';
  assert(JSON.parse(execFileSync('docker', ['network', 'inspect', network]))[0].Internal);
  const output = state + '/runs/' + runID;
  fs.mkdirSync(output, { recursive: true, mode: 0o700 });
  const records = []; let changed = false, failure, cleanup, swaggerVolume, fixtureCreated = false;
  const fixtureVolume = identity.project + '_routing_web_' + runID;
  /** inspect 限定当前测试项目、镜像及专属卷；返回实时容器信息，不允许任意目标。 */
  function inspect(role) {
    const value = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-' + role + '-1']))[0];
    assert.equal(value.Config.Labels['com.docker.compose.project'], identity.project);
    assert.equal(value.Image, identity[role === 'database' ? 'postgres' : role]);
    assert(value.Mounts.every(mount => mount.Type === 'volume' && mount.Name.startsWith(identity.project + '_')));
    return value;
  }
  const peers = Object.fromEntries(['worker', 'database', 'redis'].map(role => [role, inspect(role)]));
  /** ready 观察本次API配置真实可达；超时抛错，不重放任何业务写入。 */
  async function ready() {
    const end = Date.now() + 60000;
    while (Date.now() < end) {
      try { const ip = inspect('api').NetworkSettings.Networks[network].IPAddress; const response = await fetch('http://' + ip + ':2283/api/server/ping', { signal: AbortSignal.timeout(1000) }); await response.arrayBuffer(); if (response.ok) return; } catch {}
      await new Promise(resolve => setTimeout(resolve, 100));
    }
    throw Error('Isolated API readiness timeout');
  }
  /** configure 临时改变API的运行环境；不重建worker/依赖，恢复时写回原始配置。 */
  function configure(environment) {
    const next = structuredClone(original);
    if (environment) {
      next.services.api.environment.IMMICH_ENV = environment;
      next.volumes ??= {}; next.volumes.routing_web = { external: true, name: fixtureVolume };
      next.services.api.volumes.push({ type: 'volume', source: 'routing_web', target: '/build/www', read_only: true });
      // 冻结原版生产镜像没有源码open-api目录；开发模式写规范只允许落入本次专属临时卷。
      if (environment === 'development') {
        const key = 'routing_swagger_' + runID.replaceAll('-', '_');
        swaggerVolume = identity.project + '_' + key;
        execFileSync('docker', ['volume', 'create', swaggerVolume], { stdio: 'pipe' });
        execFileSync('docker', ['run', '--rm', '--network', 'none', '--user', '0', '-v', swaggerVolume + ':/spec', '--entrypoint', '/bin/sh', identity.worker, '-c', 'chmod 0777 /spec'], { stdio: 'pipe' });
        next.volumes ??= {}; next.volumes[key] = { external: true, name: swaggerVolume };
        next.services.api.volumes.push({ type: 'volume', source: key, target: '/usr/src/open-api' });
      }
    }
    fs.writeFileSync(state + '/compose.json', JSON.stringify(next, null, 2), { mode: 0o600 }); changed = true;
    execFileSync('docker', ['compose', '-p', identity.project, '-f', state + '/compose.json', 'up', '-d', '--no-deps', '--force-recreate', 'api'], { stdio: 'pipe' });
  }
  /** request 保留原始路径和方法，返回全部实体摘要及协议相关响应头；网络失败直接拒绝。 */
  async function request(item) {
    const ip = inspect('api').NetworkSettings.Networks[network].IPAddress;
    return new Promise((resolve, reject) => {
      const request = http.request({ hostname: ip, port: 2283, path: item.path, method: item.method, headers: { Host: 'synthetic.invalid', Accept: 'application/json', Connection: 'close', ...(item.body ? { 'Content-Length': Buffer.byteLength(item.body) } : {}), ...item.headers } }, response => {
        const chunks = []; response.on('data', chunk => chunks.push(chunk)); response.on('error', reject);
        response.on('end', () => { const body = Buffer.concat(chunks); resolve({ status: response.statusCode, headers: Object.fromEntries(selected.map(name => [name, response.headers[name] ?? null])), bytes: body.length, sha256: createHash('sha256').update(body).digest('hex'), ...(body.length < 4096 ? { body: body.toString() } : {}) }); });
      });
      request.setTimeout(15000, () => request.destroy(Error('Routing HTTP timeout'))); request.on('error', reject); request.end(item.body);
    });
  }
  try {
    await ready();
    // 两个独立Web构建的真实mtime不同，不能比较其静态ETag；使用相同字节/1970mtime公开夹具，仍严格比较ETag。
    execFileSync('docker', ['volume', 'create', fixtureVolume], { stdio: 'pipe' }); fixtureCreated = true;
    const program = 'const fs=require("node:fs"); for(const [name,body]of[["index.html","<html>routing1970</html>"],["favicon.ico","synthetic-favicon1970"]]){fs.writeFileSync("/out/"+name,body);fs.utimesSync("/out/"+name,86400,86400);}';
    execFileSync('docker', ['run', '--rm', '--network', 'none', '--user', '0', '-v', fixtureVolume + ':/out', '--entrypoint', 'node', identity.worker, '-e', program], { stdio: 'pipe' });
    configure('production'); await ready();
    for (const environment of ['production', 'development']) {
      if (environment === 'development') { configure(environment); await ready(); }
      for (const item of cases) { records.push({ environment, label: item.label, response: await request(item) }); fs.writeFileSync(output + '/http.json', JSON.stringify(records, null, 2)); }
    }
  } catch (error) { failure = error.message; }
  finally {
    try {
      if (changed) { configure(); await ready(); }
      assert.deepEqual(JSON.parse(fs.readFileSync(state + '/compose.json')), original);
      if (swaggerVolume) { execFileSync('docker', ['volume', 'rm', swaggerVolume], { stdio: 'pipe' }); swaggerVolume = undefined; }
      if (fixtureCreated) { execFileSync('docker', ['volume', 'rm', fixtureVolume], { stdio: 'pipe' }); fixtureCreated = false; }
      for (const [role, previous] of Object.entries(peers)) { const value = inspect(role); assert.equal(value.Id, previous.Id); assert.equal(value.State.StartedAt, previous.State.StartedAt); }
      cleanup = { originalComposeRestored: true, apiReady: true, workerDatabaseRedisUnchanged: true, temporarySwaggerVolumeRemoved: true, publicFixtureVolumeRemoved: true };
    } catch (error) { failure ??= error.message; cleanup = { retainedForReconciliation: true }; }
  }
  const summary = { runID, apiImage: identity.api, requests: records.length, passed: !failure, failure, cleanup, evidence: output };
  fs.writeFileSync(output + '/summary.json', JSON.stringify(summary, null, 2)); results.push({ summary, records });
  if (failure) break;
}
const differences = [], wireDifferences = [];
if (results.length === 2) for (let index = 0; index < Math.max(results[0].records.length, results[1].records.length); index++) {
  const source = results[0].records[index], candidate = results[1].records[index];
  if (JSON.stringify(source) !== JSON.stringify(candidate)) {
    const a = structuredClone(source), b = structuredClone(candidate);
    // 原cors发204+Content-Length:0，Go net/http按HTTP规则省略该字段；保留线差异，只等价比较确认为空的204。
    if ([a, b].every(value => value?.response.status === 204 && value.response.bytes === 0 && [null, '0'].includes(value.response.headers['content-length']))) {
      a.response.headers['content-length'] = null; b.response.headers['content-length'] = null;
    }
    if (JSON.stringify(a) === JSON.stringify(b)) wireDifferences.push({ environment: source.environment, label: source.label, field: 'content-length', source: source.response.headers['content-length'], candidate: candidate.response.headers['content-length'] });
    else differences.push({ source, candidate });
  }
}
const comparison = { runID, results: results.map(value => value.summary), differences, wireDifferences, responseParity: results.length === 2 && results.every(value => value.summary.passed) && differences.length === 0, comparisonRule: 'All body digests and selected headers equal except absent versus zero Content-Length on a verified empty 204; raw records retained' };
console.log(JSON.stringify(comparison, null, 2));
if (!comparison.responseParity) process.exitCode = 1;
