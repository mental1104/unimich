/**
 * 在所属隔离栈通过真实 HTTP 验证相簿接收者主时间线与只读权限；不连接生产或使用私人照片。
 * 参数为 isolated-stack.mjs 创建的绝对状态目录。业务写入仅经 API，SQL 仅验证清理终态。
 * 结束删除本轮精确账号；凭据只在私人文件或内存中，HTTP 证据不保存登录正文。
 */
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
import { chmodSync, existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { isAbsolute, resolve } from 'node:path';
import { setTimeout } from 'node:timers/promises';

const state = process.argv[2]; assert(state && isAbsolute(state));
const identity = JSON.parse(readFileSync(resolve(state, 'identity.json')));
assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(resolve(state)).digest('hex').slice(0, 10));

/** docker 对固定参数 args 执行 Docker，options 只用于所属数据库的只读核验输入。 */
function docker(args, options = {}) { return execFileSync('docker', args, { encoding: 'utf8', maxBuffer: 4 * 1024 * 1024, ...options }); }

for (const role of ['api', 'worker', 'database', 'redis']) {
  const container = JSON.parse(docker(['inspect', identity.project + '-' + role + '-1']))[0];
  assert.equal(container.Image, identity[role === 'database' ? 'postgres' : role]);
  assert.equal(container.Config.Labels['com.docker.compose.project'], identity.project);
  assert(container.Mounts.every(value => value.Type === 'volume' && value.Name.startsWith(identity.project + '_')));
  assert.equal(Object.keys(container.HostConfig.PortBindings ?? {}).length, 0);
}
const network = JSON.parse(docker(['network', 'inspect', identity.project + '_default']))[0]; assert(network.Internal);
const api = JSON.parse(docker(['inspect', identity.project + '-api-1']))[0];
const base = 'http://' + api.NetworkSettings.Networks[network.Name].IPAddress + ':2283';
const runID = 'shared-timeline-' + Date.now() + '-' + randomBytes(4).toString('hex');
const output = resolve(state, 'runs', runID); mkdirSync(output, { recursive: true, mode: 0o700 }); chmodSync(output, 0o700);
const records = [], users = []; let admin, failure, cleanup;

/** request 对 actor 执行 method/path，expected 限定状态；body 是 DTO 或表单，返回解析结果。
 * binary 为真时返回字节，不把媒体、密码或令牌写入请求证据。
 */
async function request(label, method, path, expected, actor, body, binary = false) {
  const multipart = body instanceof FormData;
  const response = await fetch(base + path, { method, redirect: 'manual', signal: AbortSignal.timeout(20000),
    headers: { ...(actor ? { Authorization: 'Bearer ' + actor.token } : {}), ...(body !== undefined && !multipart ? { 'content-type': 'application/json' } : {}) },
    body: body === undefined ? undefined : multipart ? body : JSON.stringify(body) });
  const bytes = Buffer.from(await response.arrayBuffer());
  records.push({ label, method, path, status: response.status, expected, passed: response.status === expected });
  writeFileSync(resolve(output, 'http.json'), JSON.stringify(records, null, 2), { mode: 0o600 });
  assert.equal(response.status, expected, label);
  return binary ? bytes : bytes.length ? JSON.parse(bytes) : null;
}

/** upload 用 actor 上传独立合成 SVG，label 同时区分图像内容，返回正常创建的资产 ID。 */
async function upload(label, actor) {
  const bytes = Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="32" height="24"><rect width="32" height="24" fill="blue"/><desc>${runID}-${label}</desc></svg>`);
  const form = new FormData(); form.set('fileCreatedAt', '1970-01-02T00:00:00.000Z'); form.set('fileModifiedAt', '1970-01-02T00:00:00.000Z');
  form.set('assetData', new Blob([bytes]), label + '.svg');
  const asset = await request(label + '-upload', 'POST', '/api/assets', 201, actor, form);
  assert.equal(asset.status, 'created'); return { id: asset.id, bytes };
}

/** timeline 为 actor 读取真实主时间线月计数及桶，expected 是唯一资产集合；extra 只用于明确的筛选回归。
 * 同时验证计数、无重复、ownerId、堆叠字段与列表一致，防止只修改一个端点。
 */
async function timeline(label, actor, expected, extra = {}) {
  const query = new URLSearchParams({ visibility: 'timeline', withStacked: 'true', ...extra });
  const buckets = await request(label + '-buckets', 'GET', '/api/timeline/buckets?' + query, 200, actor);
  assert.equal(buckets.reduce((sum, value) => sum + value.count, 0), expected.length, label + ': count');
  const ids = [], owners = {}, stacks = {};
  for (const bucket of buckets) {
    const rows = await request(label + '-bucket', 'GET', '/api/timeline/bucket?' + query + '&timeBucket=' + encodeURIComponent(bucket.timeBucket), 200, actor);
    for (let index = 0; index < rows.id.length; index++) { ids.push(rows.id[index]); owners[rows.id[index]] = rows.ownerId[index]; stacks[rows.id[index]] = rows.stack?.[index]; }
  }
  assert.deepEqual(ids.sort(), [...expected].sort(), label + ': IDs'); assert.equal(new Set(ids).size, ids.length);
  return { owners, stacks };
}

/** album 创建 owner 的相簿并仅加入给定 asset，授权 receiver 为 viewer；返回相簿 ID。 */
async function album(label, owner, receiver, asset) {
  const value = await request(label + '-create', 'POST', '/api/albums', 201, owner, { albumName: runID + '-' + label });
  await request(label + '-add-asset', 'PUT', '/api/albums/' + value.id + '/assets', 200, owner, { ids: [asset] });
  await request(label + '-share', 'PUT', '/api/albums/' + value.id + '/users', 200, owner, { albumUsers: [{ userId: receiver.id, role: 'viewer' }] });
  return value.id;
}

try {
  const end = Date.now() + 60000;
  while (true) { try { const response = await fetch(base + '/api/server/ping', { signal: AbortSignal.timeout(2000) }); if (response.ok) break; } catch {} assert(Date.now() < end); await setTimeout(250); }
  const adminFile = resolve(state, 'admin.json');
  const credentials = existsSync(adminFile) ? JSON.parse(readFileSync(adminFile)) : { email: 'shared-admin@example.invalid', password: randomBytes(24).toString('hex'), name: 'Shared timeline admin' };
  if (!existsSync(adminFile)) { await request('admin-signup', 'POST', '/api/auth/admin-sign-up', 201, undefined, credentials); writeFileSync(adminFile, JSON.stringify(credentials), { mode: 0o600, flag: 'wx' }); }
  admin = { token: (await request('admin-login', 'POST', '/api/auth/login', 201, undefined, credentials)).accessToken };
  const actors = [];
  for (const name of ['owner', 'receiver', 'stranger']) {
    const account = { email: runID + '-' + name + '@example.invalid', password: randomBytes(24).toString('hex'), name, shouldChangePassword: false };
    const user = await request(name + '-create', 'POST', '/api/admin/users', 201, admin, account); users.push(user.id);
    const login = await request(name + '-login', 'POST', '/api/auth/login', 201, undefined, account); actors.push({ id: user.id, token: login.accessToken });
  }
  const [owner, receiver, stranger] = actors;
  const shared = await upload('shared', owner), privateAsset = await upload('private', owner), own = await upload('receiver-own', receiver);
  await timeline('before-sharing', receiver, [own.id]);
  const first = await album('first', owner, receiver, shared.id);
  const visible = await timeline('viewer-shared-main', receiver, [own.id, shared.id]);
  assert.equal(visible.owners[shared.id], owner.id);
  await timeline('stranger-main', stranger, []);
  await request('viewer-original', 'GET', '/api/assets/' + shared.id + '/original', 200, receiver, undefined, true);
  await request('private-original-denied', 'GET', '/api/assets/' + privateAsset.id + '/original', 404, receiver, undefined, true);
  await request('viewer-edit-denied', 'PUT', '/api/assets/' + shared.id, 400, receiver, { description: 'forbidden' });
  await request('viewer-delete-denied', 'DELETE', '/api/assets', 400, receiver, { ids: [shared.id], force: true });
  await timeline('favorite-scope', receiver, [], { isFavorite: 'true' });
  await timeline('archive-scope', receiver, [], { visibility: 'archive' });
  await request('foreign-library-denied', 'GET', '/api/timeline/buckets?userId=' + owner.id, 400, receiver);
  const second = await album('second', owner, receiver, shared.id);
  await timeline('duplicate-albums-once', receiver, [own.id, shared.id]);
  await request('make-editor', 'PUT', '/api/albums/' + second + '/user/' + receiver.id, 204, owner, { role: 'editor' });
  await request('editor-edit-source-denied', 'PATCH', '/api/assets/' + shared.id, 400, receiver, { isFavorite: true });
  await request('editor-delete-source-denied', 'DELETE', '/api/assets', 400, receiver, { ids: [shared.id] });
  const stack = await request('private-primary-stack', 'POST', '/api/stacks', 201, owner, { assetIds: [privateAsset.id, shared.id] });
  const stacked = await timeline('shared-nonprimary-visible', receiver, [own.id, shared.id]);
  assert.equal(stacked.stacks[shared.id], null, 'Unshared stack membership leaked');
  await request('stack-delete', 'DELETE', '/api/stacks/' + stack.id, 204, owner);
  await request('revoke-first', 'DELETE', '/api/albums/' + first + '/user/' + receiver.id, 204, owner);
  await timeline('second-membership-still-visible', receiver, [own.id, shared.id]);
  await request('revoke-second', 'DELETE', '/api/albums/' + second + '/user/' + receiver.id, 204, owner);
  await timeline('last-membership-revoked', receiver, [own.id]);
  await request('revoked-original-denied', 'GET', '/api/assets/' + shared.id + '/original', 404, receiver, undefined, true);
  const ownerOriginal = await request('owner-original-preserved', 'GET', '/api/assets/' + shared.id + '/original', 200, owner, undefined, true);
  assert.deepEqual(ownerOriginal, shared.bytes);
  await request('restore-share', 'PUT', '/api/albums/' + first + '/users', 200, owner, { albumUsers: [{ userId: receiver.id, role: 'viewer' }] });
  await request('album-delete', 'DELETE', '/api/albums/' + first, 204, owner);
  await timeline('deleted-album-hidden', receiver, [own.id]);
} catch (error) { failure = { message: error.message }; }
finally {
  try {
    for (const id of users) await request('cleanup-user', 'DELETE', '/api/admin/users/' + id, 200, admin, { force: true });
    const end = Date.now() + 60000;
    while (users.length) {
      const count = Number(docker(['exec', '-i', identity.project + '-database-1', 'psql', '-XAtq', '-U', 'postgres', '-d', 'immich'], { input: `BEGIN READ ONLY; SELECT count(*) FROM "user" WHERE id IN (${users.map(value => { assert.match(value, /^[a-f0-9-]{36}$/i); return "'" + value + "'"; }).join(',')}); COMMIT;` }).trim());
      if (count === 0) break; assert(Date.now() < end, 'Owned cleanup timed out'); await setTimeout(300);
    }
    cleanup = { remainingFixtureUsers: 0 };
  } catch (error) { cleanup = { failed: true }; failure ??= { message: error.message }; }
  const summary = { kind: 'shared_album_main_timeline_http', apiImage: identity.api, passed: !failure, requests: records.length, failure, cleanup, evidence: output };
  writeFileSync(resolve(output, 'summary.json'), JSON.stringify(summary, null, 2), { mode: 0o600 }); console.log(JSON.stringify(summary, null, 2)); if (failure) process.exitCode = 1;
}
