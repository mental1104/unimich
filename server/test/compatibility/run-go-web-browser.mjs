/** 在拥有的隔离API创建临时用户，通过独立Chromium登录现有Web构建；最终精确删除本轮用户。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { createHash, randomBytes } from 'node:crypto';
import { execFileSync, spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
const [state] = process.argv.slice(2);
assert(state?.startsWith('/'));
const identity = JSON.parse(fs.readFileSync(state + '/identity.json'));
assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(state).digest('hex').slice(0, 10));
const container = JSON.parse(execFileSync('docker', ['inspect', identity.project + '-api-1']))[0];
assert.equal(container.Image, identity.api);
assert.equal(container.Config.Labels['com.docker.compose.project'], identity.project);
assert(container.Mounts.every(mount => mount.Type === 'volume' && mount.Name.startsWith(identity.project + '_') && mount.Destination !== '/build/www'));
const network = identity.project + '_default';
assert(JSON.parse(execFileSync('docker', ['network', 'inspect', network]))[0].Internal);
const base = 'http://' + container.NetworkSettings.Networks[network].IPAddress + ':2283';
const runID = 'webbrowser1970-' + Date.now() + '-' + randomBytes(3).toString('hex');
const output = state + '/runs/' + runID;
fs.mkdirSync(output, { recursive: true, mode: 0o700 });
let admin, user, result, failure;
/** api 通过公开协议管理本轮账号，token仅存内存；不把响应凭据输出到证据。 */
async function api(method, path, status, body, token = admin) {
  const response = await fetch(base + path, { method, headers: { 'Content-Type': 'application/json', ...(token ? { Authorization: 'Bearer ' + token } : {}) }, body: body === undefined ? undefined : JSON.stringify(body), signal: AbortSignal.timeout(30000) });
  assert.equal(response.status, status, path);
  return status === 204 ? undefined : response.json();
}
try {
  admin = (await api('POST', '/api/auth/login', 201, JSON.parse(fs.readFileSync(state + '/admin.json')))).accessToken;
  const password = randomBytes(24).toString('hex');
  const email = runID + '@example.invalid';
  user = await api('POST', '/api/admin/users', 201, { email, password, name: 'Browser 1970', shouldChangePassword: false });
  fs.writeFileSync(output + '/owned-user.json', JSON.stringify({ runID, userID: user.id }));
  const token = (await api('POST', '/api/auth/login', 201, { email, password }, null)).accessToken;
  await api('PUT', '/api/users/me/onboarding', 200, { isOnboarded: true }, token);
  const album = await api('POST', '/api/albums', 201, { albumName: 'Browser deep link 1970' }, token);
  fs.writeFileSync(output + '/owned-album.json', JSON.stringify({ userID: user.id, albumID: album.id }));
  const client = fileURLToPath(new URL('./web-browser-client.mjs', import.meta.url));
  const process = spawnSync('docker', ['run', '--rm', '-i', '--network', network, '--memory', '1g', '--cpu-shares', '256', '--read-only', '--tmpfs', '/tmp:rw,exec,size=256m', '--ipc', 'private', '--shm-size', '256m', '-v', '/volume2/workflow/code/apps/immich-nas-dev/node_modules:/deps:ro', '-v', client + ':/client.mjs:ro', '--entrypoint', 'node', 'mcr.microsoft.com/playwright:v1.65.0-noble', '/client.mjs'], { input: JSON.stringify({ base, email, password, albumID: album.id }), encoding: 'utf8', timeout: 120000, maxBuffer: 4 * 1024 * 1024 });
  // 不转发可能包含表单值的浏览器错误；保留协议路径和退出结果供定位。
  if (process.status !== 0) {
    fs.writeFileSync(output + '/browser.stderr', process.stderr.replaceAll(password, '<redacted>').replaceAll(email, '<synthetic-email>'), { mode: 0o600 });
    throw Error('Browser process failed: ' + process.status);
  }
  result = JSON.parse(process.stdout.trim());
} catch (error) {
  failure = error.message;
} finally {
  if (user) {
    await api('DELETE', '/api/admin/users/' + user.id, 200, { force: true });
    const end = Date.now() + 30000;
    while ((await api('GET', '/api/admin/users?withDeleted=true', 200)).some(value => value.id === user.id)) {
      assert(Date.now() < end, 'Owned user cleanup timeout');
      await new Promise(resolve => setTimeout(resolve, 100));
    }
  }
  if (admin) await api('POST', '/api/auth/logout', 200);
}
const summary = { runID, apiImage: identity.api, passed: !failure, failure, result, cleanup: { ownedUserRemoved: true }, evidence: output };
fs.writeFileSync(output + '/summary.json', JSON.stringify(summary, null, 2), { mode: 0o600 });
console.log(JSON.stringify(summary, null, 2));
if (failure) process.exitCode = 1;
