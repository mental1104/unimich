/** 通过公开 HTTP 执行隔离栈的兼容场景；逐请求保存脱敏证据，失败不改写为基线成功。 */
import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
import { chmodSync, existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

if (!process.argv[2]?.startsWith('/')) throw new Error('An absolute private state directory is required');
const state = resolve(process.argv[2]);
const repository = resolve(dirname(fileURLToPath(import.meta.url)), '../../..');
assert(state !== repository && !state.startsWith(repository + '/'), 'Private state must be outside the repository');
const identity = JSON.parse(readFileSync(resolve(state, 'identity.json'), 'utf8'));
assert.match(identity.project, /^immich-contract-[a-f0-9]{10}$/);
chmodSync(state, 0o700);
const inspection = JSON.parse(
  execFileSync('docker', ['inspect', `${identity.project}-api-1`], { encoding: 'utf8' }),
)[0];
assert.equal(inspection.Config.Labels['com.docker.compose.project'], identity.project);
assert.equal(inspection.Image, identity.api, 'Frozen API image changed');
assert(inspection.Mounts.every((mount) => mount.Type === 'volume' && mount.Name.startsWith(identity.project + '_')));
const workerInspection = JSON.parse(
  execFileSync('docker', ['inspect', `${identity.project}-worker-1`], { encoding: 'utf8' }),
)[0];
assert.equal(workerInspection.Image, identity.worker || identity.api, 'Frozen worker image changed');
assert.equal(workerInspection.Config.Labels['com.docker.compose.project'], identity.project);
assert(
  workerInspection.Mounts.every((mount) => mount.Type === 'volume' && mount.Name.startsWith(identity.project + '_')),
);
const network = inspection.NetworkSettings.Networks[`${identity.project}_default`];
assert(network?.IPAddress, 'Owned isolated network is missing');
const networkDetails = JSON.parse(
  execFileSync('docker', ['network', 'inspect', network.NetworkID], { encoding: 'utf8' }),
)[0];
assert.equal(networkDetails.Internal, true, 'Test network must have no external route');
const base = `http://${network.IPAddress}:2283`;
const sourceRoot = resolve(dirname(fileURLToPath(import.meta.url)), '../..');
const matrix = JSON.parse(readFileSync(resolve(sourceRoot, 'docs/go-api-compatibility/matrix.json'), 'utf8'));
const runId = `contract1970-${Date.now()}-${randomBytes(3).toString('hex')}`;
const evidence = resolve(state, 'runs', runId);
mkdirSync(evidence, { recursive: true, mode: 0o700 });
chmodSync(resolve(state, 'runs'), 0o700);
chmodSync(evidence, 0o700);
const records = [];
const failures = [];
const ledger = { users: [], assets: [], albums: [], tags: [], stacks: [], links: [], keys: [], files: [] };
const originals = new Map();
let admin;
let first;
let second;
let currentSuite;
let runningMode = 'normal';
const protocolEvidence = {};

/** @param value JSON 请求或响应。@returns 递归脱敏结果；保留字段存在性，凭据只标明存在。 */
function redact(value) {
  if (Array.isArray(value)) return value.map(redact);
  if (value && typeof value === 'object') {
    return Object.fromEntries(
      Object.entries(value).map(([key, item]) => [
        key,
        /password|secret|token|key$/i.test(key) && typeof item === 'string' && item !== 'compat.fixture'
          ? '<redacted>'
          : redact(item),
      ]),
    );
  }
  return value;
}

/** @returns 将本轮已经创建的精确资源 ID 持久化；崩溃后可独立复查，不扫描其他账号。 */
function saveLedger() {
  writeFileSync(resolve(evidence, 'ledger.json'), JSON.stringify(ledger, null, 2));
}

/** @param method HTTP 方法。@param path 含实际 ID 的路径。@returns 对应的矩阵操作；未知或歧义路由直接失败。 */
function operation(method, path) {
  const pathname = path.split('?')[0];
  const candidates = runningMode === 'maintenance' ? matrix.alternateModeOperations : matrix.operations;
  const matches = candidates.filter(
    (item) =>
      item.method === method && new RegExp('^' + item.wirePath.replace(/\{[^}]+\}/g, '[^/]+') + '$').test(pathname),
  );
  matches.sort((a, b) => (a.wirePath.match(/\{/g)?.length || 0) - (b.wirePath.match(/\{/g)?.length || 0));
  assert(matches[0], `Unmapped request: ${method} ${pathname}`);
  return matches[0];
}

/** @param label 稳定用例名。@param method 方法。@param path 实际路径。@param status 精确预期状态。@param actor 会话或 Key 身份，空值表示匿名。@param body JSON 或 FormData。@param verify 业务断言，失败写入证据并抛出。@param transport 可选 headers 和 binary；二进制保存为独立文件，JSONL 按逐行协议解析。@returns JSON、JSONL 帧数组、文本或原始 Buffer；请求和断言失败均抛出。 */
async function request(label, method, path, status, actor, body, verify, transport = {}) {
  const contract = operation(method, path);
  const headers = { ...transport.headers };
  if (actor?.token) headers.Authorization = `Bearer ${actor.token}`;
  if (actor?.key) headers['x-api-key'] = actor.key;
  if (actor?.cookie) headers.Cookie = actor.cookie;
  const multipart = body instanceof FormData;
  if (body !== undefined && !multipart) headers['content-type'] = 'application/json';
  const record = {
    suite: currentSuite,
    label,
    contractId: contract.contractId,
    scenarioId: contract.scenarioId,
    method,
    path: path.replace(/([?&]key=)[^&]+/g, '$1<redacted>'),
    auth: actor?.key ? 'api_key' : actor?.cookie ? 'cookie' : actor?.token ? 'bearer' : 'anonymous',
    request: multipart ? { multipart: true } : redact(body),
    expectedStatus: status,
    requestHeaders: transport.headers,
  };
  records.push(record);
  try {
    const response = await fetch(base + path, {
      method,
      headers,
      redirect: 'manual',
      body: body === undefined ? undefined : multipart ? body : JSON.stringify(body),
      signal: AbortSignal.timeout(20000),
    });
    const bytes = Buffer.from(await response.arrayBuffer());
    const type = response.headers.get('content-type') || '';
    const decoded = type.startsWith('application/jsonlines+json')
      ? bytes
          .toString()
          .trim()
          .split('\n')
          .filter(Boolean)
          .map((line) => JSON.parse(line))
      : type.includes('json') && bytes.length
        ? JSON.parse(bytes.toString())
        : transport.binary && response.status < 400
          ? bytes
          : bytes.toString();
    const artifact = Buffer.isBuffer(decoded) ? `${records.length}-${label.replace(/[^a-zA-Z0-9-]/g, '-')}.bin` : null;
    if (artifact) writeFileSync(resolve(evidence, artifact), bytes);
    record.response = {
      status: response.status,
      headers: Object.fromEntries(
        [...response.headers].map(([key, value]) => [
          key,
          key === 'set-cookie' ? value.replace(/(immich_[^=;, ]+)=([^;,]*)/g, '$1=<redacted>') : value,
        ]),
      ),
      body: artifact ? { binaryArtifact: artifact } : redact(decoded),
      bytes: bytes.length,
      sha256: createHash('sha256').update(bytes).digest('hex'),
    };
    assert.equal(response.status, status, `${label}: ${artifact || JSON.stringify(redact(decoded))}`);
    if (status === 204) assert.equal(bytes.length, 0);
    if (verify) await verify(decoded, response);
    record.result = 'passed';
    return decoded;
  } catch (error) {
    record.result = 'failed';
    record.error = error.message;
    throw error;
  } finally {
    writeFileSync(resolve(evidence, 'http.json'), JSON.stringify(records, null, 2));
  }
}

/** @param email 测试邮箱。@param password 本轮密码，只存内存或私有夹具。@returns Bearer 身份和用户 ID。 */
async function login(email, password) {
  const data = await request(
    'login-valid',
    'POST',
    '/api/auth/login',
    201,
    null,
    { email, password },
    (body, response) => {
      assert.equal(typeof body.accessToken, 'string');
      assert(response.headers.get('set-cookie')?.includes('HttpOnly'));
    },
  );
  return { token: data.accessToken, id: data.userId, name: data.name, email, password };
}

/** @param kind ledger 中的资源类别。@param value 新创建响应。@returns 原响应，先保存资源 ID 再开展后续断言。 */
function created(kind, value) {
  assert.match(value.id, /^[a-f\d-]{36}$/);
  ledger[kind].push(value.id);
  saveLedger();
  return value;
}

/** @returns 首次注册或正常登录测试管理员，并创建本轮两个普通账号；不接触生产账号。 */
async function accounts() {
  const deadline = Date.now() + 60000;
  // 启动等待不算业务验收；连接还未建立时不创建任何夹具。
  while (true) {
    try {
      const probe = await fetch(base + '/api/server/ping', { signal: AbortSignal.timeout(2000) });
      if (probe.status === 200 && (await probe.json()).res === 'pong') break;
    } catch {}
    assert(Date.now() < deadline, 'Isolated API did not become ready');
    await new Promise((done) => setTimeout(done, 500));
  }
  const file = resolve(state, 'admin.json');
  const credentials = existsSync(file)
    ? JSON.parse(readFileSync(file, 'utf8'))
    : { email: 'baseline-admin@example.invalid', password: randomBytes(24).toString('hex'), name: 'Contract admin' };
  if (!existsSync(file)) {
    await request('first-admin-signup', 'POST', '/api/auth/admin-sign-up', 201, null, credentials, (body) =>
      assert.equal(body.isAdmin, true),
    );
    writeFileSync(file, JSON.stringify(credentials), { mode: 0o600 });
    chmodSync(file, 0o600);
  }
  admin = await login(credentials.email, credentials.password);
  await request('repeat-admin-signup', 'POST', '/api/auth/admin-sign-up', 400, null, credentials);
  for (const suffix of ['u1', 'u2']) {
    const user = {
      email: `${runId}-${suffix}@example.invalid`,
      password: randomBytes(24).toString('hex'),
      name: suffix,
      shouldChangePassword: false,
      quotaSizeInBytes: 33554432,
    };
    created(
      'users',
      await request('create-user-' + suffix, 'POST', '/api/admin/users', 201, admin, user, (body) =>
        assert.equal(body.isAdmin, false),
      ),
    );
    const actor = await login(user.email, user.password);
    if (suffix === 'u1') first = actor;
    else second = actor;
  }
}

/** @returns 验证三种认证方式、Key 权限、轮换和注销后的身份失效。 */
async function authentication() {
  await request('missing-auth', 'GET', '/api/users/me', 401);
  await request('invalid-auth', 'GET', '/api/users/me', 401, { token: 'invalid' });
  await request('wrong-password', 'POST', '/api/auth/login', 401, null, {
    email: first.email,
    password: 'invalid-password',
  });
  await request('invalid-login-body', 'POST', '/api/auth/login', 400, null, { email: 'invalid' });
  await request('bearer-me', 'GET', '/api/users/me', 200, first, undefined, (body) => assert.equal(body.id, first.id));
  await request(
    'cookie-me',
    'GET',
    '/api/users/me',
    200,
    { cookie: `immich_access_token=${first.token}` },
    undefined,
    (body) => assert.equal(body.id, first.id),
  );
  await request('non-admin-denied', 'GET', '/api/admin/users', 403, first);
  await request('validate-session', 'POST', '/api/auth/validateToken', 200, first, undefined, (body) =>
    assert.equal(body.authStatus, true),
  );
  await request('auth-status', 'GET', '/api/auth/status', 200, first, undefined, (body) =>
    assert.equal(body.password, true),
  );
  await request('key-empty-permissions', 'POST', '/api/api-keys', 400, first, { permissions: [] });
  const key = created(
    'keys',
    await request('key-create', 'POST', '/api/api-keys', 201, first, { name: runId, permissions: ['user.read'] }),
  );
  await request('key-me', 'GET', '/api/api-keys/me', 200, { key: key.secret }, undefined, (body) => {
    assert.equal(body.id, key.id);
    assert(!('secret' in body));
  });
  await request('key-user-read', 'GET', '/api/users/me', 200, { key: key.secret }, undefined, (body) =>
    assert.equal(body.id, first.id),
  );
  await request('key-scope-denied', 'POST', '/api/albums', 403, { key: key.secret }, { albumName: 'denied' });
  await request('key-list-no-secrets', 'GET', '/api/api-keys', 200, first, undefined, (body) => {
    assert(body.some((item) => item.id === key.id));
    assert(body.every((item) => !('secret' in item)));
  });
  await request('key-read', 'GET', `/api/api-keys/${key.id}`, 200, first, undefined, (body) =>
    assert.equal(body.name, runId),
  );
  await request('key-cross-user', 'GET', `/api/api-keys/${key.id}`, 400, second);
  await request('key-update', 'PUT', `/api/api-keys/${key.id}`, 200, first, { name: runId + '-put' });
  await request('key-legacy-update', 'PATCH', `/api/api-keys/${key.id}`, 200, first, { name: runId + '-patch' });
  const rotated = await request('key-rotate', 'POST', `/api/api-keys/${key.id}/rotate`, 201, first);
  await request('rotated-old-denied', 'GET', '/api/users/me', 401, { key: key.secret });
  await request('rotated-new-works', 'GET', '/api/users/me', 200, { key: rotated.secret });
  await request('key-delete', 'DELETE', `/api/api-keys/${key.id}`, 204, first);
  await request('deleted-key-denied', 'GET', '/api/users/me', 401, { key: rotated.secret });
  const extra = await login(first.email, first.password);
  await request('logout', 'POST', '/api/auth/logout', 200, extra);
  await request('logged-out-token', 'GET', '/api/users/me', 401, extra);
}

/** @returns 验证用户资料的 PUT/PATCH 兼容以及改密后的旧密码失效。 */
async function profile() {
  await request('profile-put', 'PUT', '/api/users/me', 200, first, { name: '测试用户1970' });
  await request('profile-patch', 'PATCH', '/api/users/me', 200, first, { name: 'Contract 1970' });
  await request('profile-readback', 'GET', '/api/users/me', 200, first, undefined, (body) =>
    assert.equal(body.name, 'Contract 1970'),
  );
  await request('preferences', 'GET', '/api/users/me/preferences', 200, first, undefined, (body) =>
    assert.equal(typeof body, 'object'),
  );
  const password = randomBytes(24).toString('hex');
  await request('password-change', 'POST', '/api/auth/change-password', 200, first, {
    password: first.password,
    newPassword: password,
  });
  await request('old-password-denied', 'POST', '/api/auth/login', 401, null, {
    email: first.email,
    password: first.password,
  });
  first = await login(first.email, password);
}

/** @returns 管理员资料修改和普通用户偏好独立持久化；所有目标都来自本轮创建响应。 */
async function userAdministration() {
  await request('admin-user-detail', 'GET', `/api/admin/users/${first.id}`, 200, admin, undefined, (body) =>
    assert.equal(body.id, first.id),
  );
  await request('admin-user-update', 'PUT', `/api/admin/users/${first.id}`, 200, admin, { name: 'admin-put' });
  await request('admin-user-legacy-update', 'PATCH', `/api/admin/users/${first.id}`, 200, admin, {
    name: 'admin-patch',
  });
  await request('admin-user-update-readback', 'GET', '/api/users/me', 200, first, undefined, (body) =>
    assert.equal(body.name, 'admin-patch'),
  );
  for (const suffix of ['statistics', 'sessions', 'preferences']) {
    await request('admin-user-' + suffix, 'GET', `/api/admin/users/${first.id}/${suffix}`, 200, admin);
  }
  await request('admin-preferences-put', 'PUT', `/api/admin/users/${first.id}/preferences`, 200, admin, {
    memories: { enabled: false },
  });
  await request('admin-preferences-patch', 'PATCH', `/api/admin/users/${first.id}/preferences`, 200, admin, {
    memories: { enabled: true },
  });
  await request('self-preferences-put', 'PUT', '/api/users/me/preferences', 200, first, {
    memories: { enabled: false },
  });
  await request('self-preferences-patch', 'PATCH', '/api/users/me/preferences', 200, first, {
    memories: { enabled: true },
  });
  await request('self-preferences-readback', 'GET', '/api/users/me/preferences', 200, first, undefined, (body) =>
    assert.equal(body.memories.enabled, true),
  );
  await request('self-preferences-invalid', 'PUT', '/api/users/me/preferences', 400, first, {
    memories: { duration: 0 },
  });
  await request('onboarding-get', 'GET', '/api/users/me/onboarding', 200, first);
  await request('onboarding-put', 'PUT', '/api/users/me/onboarding', 200, first, { isOnboarded: true });
  await request('onboarding-readback', 'GET', '/api/users/me/onboarding', 200, first, undefined, (body) =>
    assert.equal(body.isOnboarded, true),
  );
  await request('onboarding-delete', 'DELETE', '/api/users/me/onboarding', 204, first);
  await request('onboarding-reset-readback', 'GET', '/api/users/me/onboarding', 200, first, undefined, (body) =>
    assert.equal(body.isOnboarded, false),
  );
  const range = '?from=1970-01-01&to=1970-01-03';
  await request('heatmap-empty', 'GET', '/api/users/me/calendar-heatmap' + range, 200, first, undefined, (body) =>
    assert.equal(body.totalCount, 0),
  );
  await request(
    'heatmap-admin-empty',
    'GET',
    `/api/admin/users/${first.id}/calendar-heatmap` + range,
    200,
    admin,
    undefined,
    (body) => assert.equal(body.totalCount, 0),
  );
  await request(
    'heatmap-invalid-range',
    'GET',
    '/api/users/me/calendar-heatmap?from=1970-01-03&to=1970-01-01',
    400,
    first,
  );
}

/** @returns 公开发现、管理员统计和配置读取；离线栈不会连接外部版本服务。 */
async function discovery() {
  await request('ping', 'GET', '/api/server/ping', 200, null, undefined, (body) =>
    assert.deepEqual(body, { res: 'pong' }),
  );
  await request('version', 'GET', '/api/server/version', 200, null, undefined, (body) => {
    assert.equal(body.major, 3);
    assert.equal(body.minor, 4);
    assert.equal(body.patch, 2);
  });
  for (const path of ['version-history', 'features', 'config', 'media-types']) {
    await request('discovery-' + path, 'GET', '/api/server/' + path, 200);
  }
  await request('well-known', 'GET', '/.well-known/immich', 200, null, undefined, (body) =>
    assert.equal(body.api.endpoint, '/api'),
  );
  for (const path of ['about', 'statistics', 'storage']) {
    await request('server-' + path, 'GET', '/api/server/' + path, 200, admin);
    await request('server-no-auth-' + path, 'GET', '/api/server/' + path, 401);
  }
  await request('server-role-statistics', 'GET', '/api/server/statistics', 403, first);
  await request('server-role-storage', 'GET', '/api/server/storage', 200, first);
}

/** @returns 对矩阵内每个受保护入口执行无凭据拒绝检查；只覆盖鉴权分支，不代表成功路径通过。 */
async function anonymousBoundary() {
  const errors = [];
  for (const item of matrix.operations.filter((entry) => !entry.auth.public)) {
    const path = item.wirePath.replace(/\{[^}]+\}/g, '00000000-0000-4000-8000-000000000001');
    try {
      await request('anonymous-boundary-' + item.operationId, item.method, path, 401);
    } catch (error) {
      errors.push(`${item.operationId}: ${error.message}`);
    }
  }
  assert.equal(errors.length, 0, errors.join('\n'));
}

/** @returns 每个明确要求管理员的入口都拒绝普通账号；仅覆盖角色分支。 */
async function administratorBoundary() {
  const errors = [];
  for (const item of matrix.operations.filter((entry) => entry.auth.admin)) {
    const path = item.wirePath.replace(/\{[^}]+\}/g, '00000000-0000-4000-8000-000000000001');
    try {
      await request('administrator-boundary-' + item.operationId, item.method, path, 403, first);
    } catch (error) {
      errors.push(error.message);
    }
  }
  assert.equal(errors.length, 0, errors.join('\n'));
}

/** @returns FUTO 本地空状态的实际读取；不冒充外部存储恢复成功。 */
async function backupLocal() {
  for (const path of [
    'config',
    'backend',
    'integrations',
    'integrations/immich/status',
    'repository',
    'schedule',
    'onboarding',
    'support-mode',
  ]) {
    await request('futo-local-' + path, 'GET', '/api/futo-backups/' + path, 200, admin);
  }
  await request('futo-jobs-missing-repository', 'GET', '/api/futo-backups/jobs', 400, admin);
  await request(
    'futo-jobs-empty-filter',
    'GET',
    `/api/futo-backups/jobs?repositoryId=${runId}`,
    200,
    admin,
    undefined,
    (body) => assert.deepEqual(body.jobs, []),
  );
}

/** @returns 子会话、跨账号撤销拒绝和 PIN 解锁/重新锁定的状态迁移。 */
async function sessions() {
  await request('sessions-list', 'GET', '/api/sessions', 200, first, undefined, (body) =>
    assert.equal(body.filter((item) => item.current).length, 1),
  );
  const child = await request('session-child', 'POST', '/api/sessions', 201, first, {
    duration: 300,
    deviceType: 'contract',
    deviceOS: 'test',
  });
  await request('session-child-valid', 'GET', '/api/users/me', 200, { token: child.token }, undefined, (body) =>
    assert.equal(body.id, first.id),
  );
  await request('session-child-put', 'PUT', `/api/sessions/${child.id}`, 200, first, { isPendingSyncReset: true });
  await request('session-child-patch', 'PATCH', `/api/sessions/${child.id}`, 200, first, { isPendingSyncReset: false });
  await request('session-cross-user-denied', 'DELETE', `/api/sessions/${child.id}`, 400, second);
  await request('session-child-delete', 'DELETE', `/api/sessions/${child.id}`, 204, first);
  await request('session-child-revoked', 'GET', '/api/users/me', 401, { token: child.token });
  await request('pin-invalid', 'POST', '/api/auth/pin-code', 400, first, { pinCode: 'abc' });
  await request('pin-setup', 'POST', '/api/auth/pin-code', 204, first, { pinCode: '123456' });
  await request('pin-status', 'GET', '/api/auth/status', 200, first, undefined, (body) =>
    assert.equal(body.pinCode, true),
  );
  await request('pin-wrong-unlock', 'POST', '/api/auth/session/unlock', 400, first, { pinCode: '000000' });
  await request('pin-unlock', 'POST', '/api/auth/session/unlock', 204, first, { pinCode: '123456' });
  await request('pin-elevated', 'GET', '/api/auth/status', 200, first, undefined, (body) =>
    assert.equal(body.isElevated, true),
  );
  await request('pin-lock', 'POST', '/api/auth/session/lock', 204, first);
  await request('pin-locked', 'GET', '/api/auth/status', 200, first, undefined, (body) =>
    assert.equal(body.isElevated, false),
  );
  await request('pin-change', 'PUT', '/api/auth/pin-code', 204, first, { pinCode: '123456', newPinCode: '654321' });
  await request('pin-reset', 'DELETE', '/api/auth/pin-code', 204, first, { password: first.password });
  await request('pin-reset-status', 'GET', '/api/auth/status', 200, first, undefined, (body) =>
    assert.equal(body.pinCode, false),
  );
}

/** @returns 独立实例的配置持久化、公开配置及 WebAuthn/CSS 路由；finally 恢复原始配置。 */
async function configuration() {
  const original = await request('config-admin-read', 'GET', '/api/admin/config', 200, admin);
  await request('config-admin-defaults', 'GET', '/api/admin/config/defaults', 200, admin);
  assert.equal(original.passkey.enabled, false, 'Expected the untouched isolated feature configuration');
  await request('webauthn-disabled', 'GET', '/.well-known/webauthn', 404);
  const customCss = ':root { --contract-test-1970: 1; }';
  const updated = structuredClone(original);
  updated.passkey = {
    ...updated.passkey,
    enabled: true,
    domain: 'https://contract.example.invalid',
    additionalDomains: [],
  };
  updated.theme.customCss = customCss;
  try {
    // utils/config.ts 在当前基线硬性关闭 Passkey；保存 true 也不能被误记为功能启用成功。
    await request('config-admin-update', 'PUT', '/api/admin/config', 200, admin, updated, (body) =>
      assert.equal(body.passkey.enabled, false),
    );
    await request('webauthn-hard-disabled', 'GET', '/.well-known/webauthn', 404);
    await request('custom-css-readback', 'GET', '/custom.css', 200, null, undefined, (body, response) => {
      assert.equal(body, customCss);
      assert.match(response.headers.get('content-type'), /^text\/css/);
    });
    await request('config-public-read', 'GET', '/api/public/config', 200);
    await request('config-public-defaults', 'GET', '/api/public/config/defaults', 200);
  } finally {
    await request('config-admin-restore', 'PUT', '/api/admin/config', 200, admin, original);
  }
  await request('webauthn-restored-disabled', 'GET', '/.well-known/webauthn', 404);
}

/** @param index 使每张合成图片内容不同的序号。@returns 1970 年合成 SVG 及新建资源 ID。 */
async function upload(index) {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><metadata><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" xmlns:xmp="http://ns.adobe.com/xap/1.0/" exif:DateTimeOriginal="1970-01-02T00:00:00Z" xmp:CreateDate="1970-01-02T00:00:00Z" xmp:ModifyDate="1970-01-02T00:00:00Z"/></rdf:RDF></x:xmpmeta></metadata><rect width="64" height="64" fill="blue"/><text x="1" y="20">${runId}-${index}</text></svg>`;
  const form = new FormData();
  form.set('assetData', new Blob([svg], { type: 'image/svg+xml' }), `${runId}-${index}.svg`);
  for (const [key, value] of Object.entries({
    deviceAssetId: `${runId}-${index}`,
    deviceId: runId,
    fileCreatedAt: '1970-01-02T00:00:00.000Z',
    fileModifiedAt: '1970-01-02T00:00:00.000Z',
  }))
    form.set(key, value);
  const asset = await request('upload-' + index, 'POST', '/api/assets', 201, first, form);
  assert.equal(asset.status, 'created');
  created('assets', asset);
  originals.set(asset.id, { bytes: Buffer.from(svg), filename: `${runId}-${index}.svg` });
  await request('upload-read-' + index, 'GET', `/api/assets/${asset.id}`, 200, first, undefined, (body) => {
    assert.equal(body.ownerId, first.id);
    assert.match(body.fileCreatedAt, /^1970-/);
    assert.match(body.originalPath, /^\/data\//);
    ledger.files.push(body.originalPath);
    saveLedger();
  });
  // 等待真实元数据落库后才测试或删除，避免受理成功与后台终态混淆。
  const deadline = Date.now() + 30000;
  while (true) {
    const value = await request('metadata-wait-' + index, 'GET', `/api/assets/${asset.id}`, 200, first);
    if (value.exifInfo?.dateTimeOriginal) {
      assert.match(value.exifInfo.dateTimeOriginal, /^1970-/);
      break;
    }
    assert(Date.now() < deadline, 'Metadata processing did not reach terminal state');
    await new Promise((done) => setTimeout(done, 250));
  }
  await request('download-bytes-' + index, 'GET', `/api/assets/${asset.id}/original`, 200, first, undefined, (body) =>
    assert.equal(body, svg),
  );
  return asset.id;
}

/** @returns 相册、共享成员、标签、叠放、软删恢复与原片保留的真实业务闭环。 */
async function media() {
  const a = await upload(1);
  const b = await upload(2);
  const c = await upload(3);
  await downloadSemantics(a, b);
  await synchronization([a, b, c]);
  await request('asset-cross-user', 'GET', `/api/assets/${a}`, 400, second);
  await request('asset-invalid-uuid', 'GET', '/api/assets/not-a-uuid', 400, first);
  await request('favorite-put', 'PUT', `/api/assets/${a}`, 200, first, { isFavorite: true });
  await request('favorite-readback', 'GET', `/api/assets/${a}`, 200, first, undefined, (body) =>
    assert.equal(body.isFavorite, true),
  );
  await request('favorite-patch', 'PATCH', `/api/assets/${a}`, 200, first, { isFavorite: false });
  await assetMetadata(a, b);
  const album = created(
    'albums',
    await request('album-create', 'POST', '/api/albums', 201, first, { albumName: runId }),
  );
  await request('album-empty', 'GET', `/api/albums/${album.id}`, 200, first, undefined, (body) =>
    assert.equal(body.assetCount, 0),
  );
  await request('album-other-denied', 'GET', `/api/albums/${album.id}`, 400, second);
  await request(
    'album-update',
    'PATCH',
    `/api/albums/${album.id}`,
    200,
    first,
    { albumName: runId + '-renamed', description: '' },
    (body) => {
      assert.equal(body.albumName, runId + '-renamed');
      assert.equal(body.description, '');
    },
  );
  await request('album-add-assets', 'PUT', `/api/albums/${album.id}/assets`, 200, first, { ids: [a, b] }, (body) =>
    assert(body.every((item) => item.success)),
  );
  await request('album-duplicate-asset', 'PUT', `/api/albums/${album.id}/assets`, 200, first, { ids: [a] }, (body) =>
    assert.equal(body[0].success, false),
  );
  await request('album-search-members', 'POST', '/api/search/metadata', 200, first, { albumIds: [album.id] }, (body) =>
    assert.deepEqual(body.assets.items.map((item) => item.id).sort(), [a, b].sort()),
  );
  await request('album-share-viewer', 'PUT', `/api/albums/${album.id}/users`, 200, first, {
    albumUsers: [{ userId: second.id, role: 'viewer' }],
  });
  await request('album-shared-read', 'GET', `/api/albums/${album.id}`, 200, second);
  await request('viewer-write-denied', 'PUT', `/api/albums/${album.id}/assets`, 400, second, { ids: [c] });
  await request('album-revoke', 'DELETE', `/api/albums/${album.id}/user/${second.id}`, 204, first);
  await request('album-revoked-read', 'GET', `/api/albums/${album.id}`, 400, second);
  const tag = created(
    'tags',
    await request('tag-create', 'POST', '/api/tags', 201, first, { name: '测试1970', color: '#123456' }),
  );
  await request('tag-read', 'GET', `/api/tags/${tag.id}`, 200, first, undefined, (body) =>
    assert.equal(body.name, '测试1970'),
  );
  await request('tag-other-denied', 'GET', `/api/tags/${tag.id}`, 400, second);
  await request('tag-put', 'PUT', `/api/tags/${tag.id}`, 200, first, { color: '#abcdef' });
  await request('tag-patch', 'PATCH', `/api/tags/${tag.id}`, 200, first, { color: null });
  await request('tag-add-assets', 'PUT', `/api/tags/${tag.id}/assets`, 200, first, { ids: [a] });
  await request('tag-search', 'POST', '/api/search/metadata', 200, first, { tagIds: [tag.id] }, (body) =>
    assert.deepEqual(
      body.assets.items.map((item) => item.id),
      [a],
    ),
  );
  await request('tag-remove-assets', 'DELETE', `/api/tags/${tag.id}/assets`, 200, first, { ids: [a] });
  await request('tag-invalid-name', 'POST', '/api/tags', 400, first, { name: 'invalid/slash' });
  const upserted = await request('tag-hierarchy-upsert', 'PUT', '/api/tags', 200, first, {
    tags: ['Parent1970/子标签'],
  });
  for (const item of upserted) created('tags', item);
  await request('tag-upsert-repeat', 'PUT', '/api/tags', 200, first, { tags: ['Parent1970/子标签'] }, (body) =>
    assert.deepEqual(
      body.map((item) => item.id),
      upserted.map((item) => item.id),
    ),
  );
  await request('tag-all', 'GET', '/api/tags', 200, first, undefined, (body) =>
    assert(body.some((item) => item.id === tag.id)),
  );
  await request('tag-bulk-assets', 'PUT', '/api/tags/assets', 200, first, { tagIds: [tag.id], assetIds: [a, b] });
  await request('tag-delete', 'DELETE', `/api/tags/${tag.id}`, 204, first);
  const stack = created(
    'stacks',
    await request('stack-create', 'POST', '/api/stacks', 201, first, { assetIds: [a, b, c] }),
  );
  await request('stack-read', 'GET', `/api/stacks/${stack.id}`, 200, first, undefined, (body) =>
    assert.equal(body.assets.length, 3),
  );
  await request('stack-search', 'GET', `/api/stacks?primaryAssetId=${a}`, 200, first, undefined, (body) =>
    assert.equal(body[0].id, stack.id),
  );
  await request('stack-too-small', 'POST', '/api/stacks', 400, first, { assetIds: [a] });
  await request('stack-other-denied', 'GET', `/api/stacks/${stack.id}`, 400, second);
  await request('stack-primary-put', 'PUT', `/api/stacks/${stack.id}`, 200, first, { primaryAssetId: b });
  await request('stack-primary-patch', 'PATCH', `/api/stacks/${stack.id}`, 200, first, { primaryAssetId: a });
  await request('stack-primary-readback', 'GET', `/api/stacks/${stack.id}`, 200, first, undefined, (body) =>
    assert.equal(body.primaryAssetId, a),
  );
  await request('stack-remove-member', 'DELETE', `/api/stacks/${stack.id}/assets/${c}`, 204, first);
  await request('stack-delete', 'DELETE', `/api/stacks/${stack.id}`, 204, first);
  const bulkStack = created(
    'stacks',
    await request('stack-recreate', 'POST', '/api/stacks', 201, first, { assetIds: [a, b] }),
  );
  await request('stack-bulk-delete', 'DELETE', '/api/stacks', 204, first, { ids: [bulkStack.id] });
  await request('stack-dissolve-preserves-asset', 'GET', `/api/assets/${b}`, 200, first);
  await sharing(a, b, c);
  await request('album-remove-assets', 'DELETE', `/api/albums/${album.id}/assets`, 200, first, { ids: [a, b] });
  await request('album-search-empty', 'POST', '/api/search/metadata', 200, first, { albumIds: [album.id] }, (body) =>
    assert.equal(body.assets.items.length, 0),
  );
  await request('album-delete', 'DELETE', `/api/albums/${album.id}`, 204, first);
  await request('album-delete-preserves-asset', 'GET', `/api/assets/${a}`, 200, first);
  await request('asset-soft-delete', 'DELETE', '/api/assets', 204, first, { ids: [c], force: false });
  await request('asset-trash-readback', 'GET', `/api/assets/${c}`, 200, first, undefined, (body) =>
    assert.equal(body.isTrashed, true),
  );
  await request('asset-restore', 'POST', '/api/trash/restore/assets', 200, first, { ids: [c] });
  await request('asset-restored-readback', 'GET', `/api/assets/${c}`, 200, first, undefined, (body) =>
    assert.equal(body.isTrashed, false),
  );
}

/** @param executable 固定 TypeScript worker 镜像内的 ffmpeg 或 ffprobe。@param args 媒体工具参数，不含 shell 语法。@param input 可选的 stdin 媒体字节。@returns 独立、无网络工具容器的 stdout；非零退出或超时直接抛出，不要求 Go API 镜像安装这些工具。 */
function mediaTool(executable, args, input) {
  return execFileSync(
    'docker',
    [
      'run',
      '--rm',
      '-i',
      '--network',
      'none',
      '--cap-drop',
      'ALL',
      '--security-opt',
      'no-new-privileges:true',
      '--memory',
      '512m',
      '--entrypoint',
      executable,
      identity.worker || identity.api,
      ...args,
    ],
    { input, maxBuffer: 8 * 1024 * 1024, timeout: 30000 },
  );
}

/** @param bytes 实际下载或生成的完整文件。@returns ffprobe 的流尺寸、编解码器及格式时长，不能用 HTTP MIME 冒充可解码。 */
function probeMedia(bytes) {
  return JSON.parse(
    mediaTool(
      '/usr/bin/ffprobe',
      [
        '-v',
        'error',
        '-show_entries',
        'stream=codec_name,codec_type,width,height:format=duration',
        '-of',
        'json',
        'pipe:0',
      ],
      bytes,
    ).toString(),
  );
}

/** @param large 为 true 时使用大于目标档位的视频，独立验证实际降采样。@returns 两秒真实 H.264 视频的上传、判重、元数据、缩略图、播放 Range 与原片字节闭环。 */
async function videoMedia(large = false) {
  const width = large ? 960 : 96;
  const height = large ? 640 : 64;
  const fixtureId = `${runId}-${width}x${height}`;
  const bytes = mediaTool('/usr/bin/ffmpeg', [
    '-v',
    'error',
    '-f',
    'lavfi',
    '-i',
    `testsrc2=size=${width}x${height}:rate=12`,
    '-t',
    '2',
    '-threads',
    '1',
    '-c:v',
    'libx264',
    '-pix_fmt',
    'yuv420p',
    '-metadata',
    'creation_time=1970-01-02T00:00:00Z',
    '-metadata',
    `title=${fixtureId}`,
    '-movflags',
    'frag_keyframe+empty_moov+default_base_moof',
    '-f',
    'mp4',
    'pipe:1',
  ]);
  writeFileSync(resolve(evidence, `${fixtureId}.mp4`), bytes);
  const sourceProbe = probeMedia(bytes);
  assert.equal(sourceProbe.streams[0].codec_name, 'h264');
  assert.equal(sourceProbe.streams[0].width, width);
  assert.equal(sourceProbe.streams[0].height, height);
  assert(Number(sourceProbe.format.duration) >= 1.9);
  /** @returns 独立的 multipart 载荷；第二次上传同一原片只测试判重，不把重复响应登记为新资源。 */
  function form() {
    const value = new FormData();
    value.set('assetData', new Blob([bytes], { type: 'video/mp4' }), `${fixtureId}.mp4`);
    for (const [key, item] of Object.entries({
      deviceAssetId: fixtureId + '-video',
      deviceId: runId,
      fileCreatedAt: '1970-01-02T00:00:00.000Z',
      fileModifiedAt: '1970-01-02T00:00:00.000Z',
    }))
      value.set(key, item);
    return value;
  }
  const asset = await request('video-upload-created', 'POST', '/api/assets', 201, first, form());
  assert.equal(asset.status, 'created');
  created('assets', asset);
  originals.set(asset.id, { bytes, filename: `${fixtureId}.mp4` });
  const deadline = Date.now() + 30000;
  while (true) {
    const detail = await request('video-wait-metadata-thumbnail', 'GET', `/api/assets/${asset.id}`, 200, first);
    assert.equal(detail.ownerId, first.id);
    assert.equal(detail.type, 'VIDEO');
    assert.match(detail.fileCreatedAt, /^1970-/);
    if (!ledger.files.includes(detail.originalPath)) {
      assert.match(detail.originalPath, /^\/data\//);
      ledger.files.push(detail.originalPath);
      saveLedger();
    }
    if (detail.thumbhash && detail.exifInfo?.fileSizeInByte) {
      assert.equal(detail.exifInfo.fileSizeInByte, bytes.length);
      break;
    }
    assert(Date.now() < deadline, 'Video metadata and thumbnail did not become ready');
    await new Promise((done) => setTimeout(done, 500));
  }
  await request('video-upload-duplicate', 'POST', '/api/assets', 200, first, form(), (body) => {
    assert.equal(body.status, 'duplicate');
    assert.equal(body.id, asset.id);
  });
  await request(
    'video-original-exact',
    'GET',
    `/api/assets/${asset.id}/original`,
    200,
    first,
    undefined,
    (body) => assert.deepEqual(body, bytes),
    { binary: true },
  );
  let playback;
  await request(
    'video-playback-decodable',
    'GET',
    `/api/assets/${asset.id}/video/playback`,
    200,
    first,
    undefined,
    (body, response) => {
      assert.match(response.headers.get('content-type'), /^video\//);
      playback = body;
      const probe = probeMedia(body);
      assert.equal(probe.streams[0].width, width);
      assert.equal(probe.streams[0].height, height);
      mediaTool('/usr/bin/ffmpeg', ['-v', 'error', '-i', 'pipe:0', '-map', '0:v:0', '-f', 'null', '-'], body);
      assert(Number(probe.format.duration) >= 1.9);
      writeFileSync(
        resolve(evidence, `video-probe-${asset.id}.json`),
        JSON.stringify({ source: sourceProbe, playback: probe }, null, 2),
      );
    },
    { binary: true },
  );
  await request(
    'video-playback-range',
    'GET',
    `/api/assets/${asset.id}/video/playback`,
    206,
    first,
    undefined,
    (body, response) => {
      assert.deepEqual(body, playback.subarray(0, 128));
      assert.equal(response.headers.get('content-range'), `bytes 0-127/${playback.length}`);
    },
    { binary: true, headers: { Range: 'bytes=0-127' } },
  );
  await request('video-playback-cross-user', 'GET', `/api/assets/${asset.id}/video/playback`, 404, second);
  await request(
    'video-thumbnail-decodable',
    'GET',
    `/api/assets/${asset.id}/thumbnail?size=thumbnail`,
    200,
    first,
    undefined,
    (body, response) => {
      assert.match(response.headers.get('content-type'), /^image\//);
      const probe = probeMedia(body);
      assert(probe.streams[0].width > 0 && probe.streams[0].height > 0);
      mediaTool('/usr/bin/ffmpeg', ['-v', 'error', '-i', 'pipe:0', '-map', '0:v:0', '-f', 'null', '-'], body);
      writeFileSync(
        resolve(evidence, `thumbnail-probe-${asset.id}.json`),
        JSON.stringify({ probe, decoded: true }, null, 2),
      );
    },
    { binary: true },
  );
  await hlsPlayback(asset.id);
}

/** @returns 使用独立 960×640 夹具验证正常缩小到 480p，保留小源视频的不一致失败。 */
async function largeVideoMedia() {
  await videoMedia(true);
}

/** @param socket 外部 Socket.IO 客户端。@param event 目标事件。@param predicate 匹配本轮业务 ID 的条件。@returns 首个匹配消息；断线、连接错误或八秒无消息时拒绝，并清理监听器。 */
function socketEvent(socket, event, predicate = () => true) {
  return new Promise((resolveEvent, rejectEvent) => {
    /** @param error 失败原因，空值表示成功。@param value 收到的协议数据。@returns 结算 Promise 并释放本等待拥有的监听器。 */
    function finish(error, value) {
      clearTimeout(timer);
      socket.off(event, receive);
      socket.off('disconnect', disconnected);
      socket.off('connect_error', failed);
      if (event !== 'error') socket.off('error', failed);
      if (error) rejectEvent(error);
      else resolveEvent(value);
    }
    /** @param value 客户端收到的事件数据。@returns 仅目标业务消息能结束等待。 */
    function receive(value) {
      if (predicate(value)) finish(null, value);
    }
    /** @param error 连接错误对象或服务端错误字符串。@returns 终止等待并保留实际错误。 */
    function failed(error) {
      finish(new Error(String(error?.message || error)));
    }
    /** @param reason Socket.IO 断开原因。@returns 正在等待业务消息时，断开是失败。 */
    function disconnected(reason) {
      finish(new Error('Socket disconnected: ' + reason));
    }
    const timer = setTimeout(() => finish(new Error('Socket event timed out: ' + event)), 8000);
    socket.on(event, receive);
    socket.on('disconnect', disconnected);
    socket.on('connect_error', failed);
    if (event !== 'error') socket.on('error', failed);
  });
}

/** @returns 真实 Socket.IO 的认证、用户房间事件隔离、会话撤销通知和重连；不是服务内事件替身。 */
async function websocketProtocol() {
  const require = createRequire(resolve(repository, 'e2e/package.json'));
  const { io } = require('socket.io-client');
  const clientVersion = require('socket.io-client/package.json').version;
  const sockets = [];
  const frames = [];
  /** @param actor 正常会话或明确的坏令牌。@param role 证据中使用的逻辑身份。@returns 尚未启动连接的真实客户端。 */
  function client(actor, role) {
    const socket = io(base, {
      path: '/api/socket.io',
      transports: ['websocket'],
      forceNew: true,
      reconnection: false,
      autoConnect: false,
      extraHeaders: { Authorization: `Bearer ${actor.token}` },
    });
    socket.onAny((event, ...args) =>
      frames.push({ role, event, args: redact(args), observedAt: new Date().toISOString() }),
    );
    socket.on('disconnect', (reason) => frames.push({ role, event: 'disconnect', reason }));
    sockets.push(socket);
    return socket;
  }
  try {
    const expectedVersion = await request('socket-version-reference', 'GET', '/api/server/version', 200);
    const invalid = client({ token: 'invalid' }, 'invalid');
    const rejected = socketEvent(invalid, 'error');
    invalid.connect();
    assert.equal(await rejected, 'unauthorized');
    const one = client(first, 'u1');
    const readyOne = socketEvent(one, 'on_server_version');
    one.connect();
    assert.deepEqual(await readyOne, expectedVersion);
    const secondSession = await login(second.email, second.password);
    const two = client(secondSession, 'u2');
    const readyTwo = socketEvent(two, 'on_server_version');
    two.connect();
    assert.deepEqual(await readyTwo, expectedVersion);
    const assetId = ledger.assets[0];
    assert(assetId, 'An owned fixture asset is required');
    const updated = socketEvent(one, 'on_asset_update', (value) => value.id === assetId && value.isFavorite === true);
    await Promise.all([
      updated,
      request('socket-trigger-asset-update', 'PUT', `/api/assets/${assetId}`, 200, first, { isFavorite: true }),
    ]);
    const revoked = socketEvent(two, 'on_session_delete');
    const [revokedSession] = await Promise.all([
      revoked,
      request('socket-revoke-second-session', 'POST', '/api/auth/logout', 200, secondSession),
    ]);
    assert(
      !frames.some((frame) => frame.role === 'u2' && frame.event === 'on_asset_update' && frame.args[0].id === assetId),
    );
    assert(
      !frames.some(
        (frame) => frame.role === 'u1' && frame.event === 'on_session_delete' && frame.args[0] === revokedSession,
      ),
    );
    one.disconnect();
    const reconnected = client(first, 'u1-reconnected');
    const readyAgain = socketEvent(reconnected, 'on_server_version');
    reconnected.connect();
    assert.deepEqual(await readyAgain, expectedVersion);
    const afterReconnect = socketEvent(
      reconnected,
      'on_asset_update',
      (value) => value.id === assetId && value.isFavorite === false,
    );
    await Promise.all([
      afterReconnect,
      request('socket-after-reconnect-update', 'PUT', `/api/assets/${assetId}`, 200, first, { isFavorite: false }),
    ]);
    protocolEvidence.socketio = {
      status: 'partial_passed',
      clientVersion,
      invalidAuthRejected: true,
      ownerEventReceived: true,
      crossUserEventAbsent: true,
      ownSessionRevocationReceived: true,
      reconnectedEventReceived: true,
    };
  } catch (error) {
    protocolEvidence.socketio = { status: 'failed', clientVersion, error: error.message };
    throw error;
  } finally {
    for (const socket of sockets) socket.disconnect();
    writeFileSync(
      resolve(evidence, 'websocket.json'),
      JSON.stringify({ ...protocolEvidence.socketio, frames }, null, 2),
    );
  }
}

/** @param assetId 本轮上传的真实视频。@returns HLS 启用、主/子列表、init/分片解码、跨账号拒绝和会话资源终态。 */
async function hlsPlayback(assetId) {
  const mainPath = `/api/assets/${assetId}/video/stream/main.m3u8`;
  await request('hls-disabled', 'GET', mainPath, 400, first);
  const original = await request('hls-config-original', 'GET', '/api/admin/config', 200, admin);
  const enabled = structuredClone(original);
  enabled.ffmpeg.realtime = { enabled: true, videoCodecs: ['h264'], resolutions: [480] };
  let sessionId;
  let variantPath;
  try {
    await request('hls-enable-config', 'PUT', '/api/admin/config', 200, admin, enabled);
    const main = await request('hls-main', 'GET', mainPath, 200, first, undefined, (body, response) => {
      assert(body.startsWith('#EXTM3U\n'));
      assert.match(response.headers.get('content-type'), /mpegurl/i);
    });
    const line = main.split('\n').find((value) => value && !value.startsWith('#'));
    assert.match(line, /^[a-f\d-]{36}\/\d+\/playlist\.m3u8$/);
    sessionId = line.split('/')[0];
    variantPath = new URL(line, base + mainPath).pathname;
    const expectedDimensions = main
      .match(/RESOLUTION=(\d+)x(\d+)/)
      .slice(1)
      .map(Number);
    const playlist = await request('hls-variant', 'GET', variantPath, 200, first, undefined, (body) => {
      assert(body.includes('#EXT-X-MAP:URI="init.mp4"'));
      assert(body.includes('#EXT-X-ENDLIST'));
    });
    await request('hls-other-user-variant-denied', 'GET', variantPath, 400, second);
    const initPath = new URL('init.mp4', base + variantPath).pathname;
    const segmentName = playlist.split('\n').find((value) => /^seg_\d+\.m4s$/.test(value));
    assert(segmentName, 'No real HLS media segment advertised');
    const segmentPath = new URL(segmentName, base + variantPath).pathname;
    const init = await request('hls-init', 'GET', initPath, 200, first, undefined, (body) => assert(body.length > 0), {
      binary: true,
    });
    await request(
      'hls-segment',
      'GET',
      segmentPath,
      200,
      first,
      undefined,
      (body) => {
        assert(body.length > 0);
        const playable = Buffer.concat([init, body]);
        const probe = probeMedia(playable);
        const video = probe.streams.find((stream) => stream.codec_type === 'video');
        mediaTool('/usr/bin/ffmpeg', ['-v', 'error', '-i', 'pipe:0', '-map', '0:v:0', '-f', 'null', '-'], playable);
        writeFileSync(
          resolve(evidence, `hls-probe-${assetId}.json`),
          JSON.stringify(
            {
              probe,
              decoded: true,
              sessionId,
              advertisedDimensions: expectedDimensions,
              observedDimensions: [video.width, video.height],
            },
            null,
            2,
          ),
        );
        assert.deepEqual(
          [video.width, video.height],
          expectedDimensions,
          'HLS advertised resolution differs from decoded segment',
        );
      },
      { binary: true },
    );
    await request('hls-other-user-segment-denied', 'GET', segmentPath, 400, second);
  } finally {
    try {
      if (sessionId) {
        await request('hls-end-session', 'DELETE', `/api/assets/${assetId}/video/stream/${sessionId}`, 204, first);
        assert.match(sessionId, /^[a-f\d-]{36}$/);
        const deadline = Date.now() + 30000;
        while (true) {
          const count = execFileSync(
            'docker',
            [
              'exec',
              '-i',
              `${identity.project}-database-1`,
              'psql',
              '-XAtq',
              '-v',
              'ON_ERROR_STOP=1',
              '-U',
              'postgres',
              '-d',
              'immich',
            ],
            {
              input: `BEGIN READ ONLY; SELECT count(*) FROM video_stream_session WHERE id='${sessionId}'; COMMIT;`,
              encoding: 'utf8',
            },
          ).trim();
          if (count === '0') break;
          assert(Date.now() < deadline, 'HLS session cleanup did not reach terminal state');
          await new Promise((done) => setTimeout(done, 500));
        }
        const folder = `/data/encoded-video/${first.id}/${sessionId.slice(0, 2)}/${sessionId.slice(2, 4)}/${sessionId}`;
        const remains = execFileSync(
          'docker',
          [
            'exec',
            `${identity.project}-worker-1`,
            'node',
            '-e',
            'process.stdout.write(String(require("node:fs").existsSync(process.argv[1])));',
            folder,
          ],
          { encoding: 'utf8' },
        );
        assert.equal(remains, 'false');
        writeFileSync(
          resolve(evidence, `hls-cleanup-${sessionId}.json`),
          JSON.stringify({ sessionId, remainingRows: 0, folderExists: false }, null, 2),
        );
      }
    } finally {
      // 会话关闭或独立核验失败，也必须尝试恢复全局配置。
      await request('hls-restore-config', 'PUT', '/api/admin/config', 200, admin, original);
    }
  }
  await request('hls-after-end-unavailable', 'GET', variantPath, 404, first);
}

/** @param a 第一个本轮资产。@param b 第二个本轮资产。@returns 原片 Range/条件请求与 ZIP 解包后的完整字节验证。 */
async function downloadSemantics(a, b) {
  const source = originals.get(a).bytes;
  const path = `/api/assets/${a}/original`;
  let etag;
  await request(
    'download-binary-exact',
    'GET',
    path,
    200,
    first,
    undefined,
    (body, response) => {
      assert.deepEqual(body, source);
      etag = response.headers.get('etag');
      assert.equal(response.headers.get('accept-ranges'), 'bytes');
      assert(etag);
    },
    { binary: true },
  );
  for (const [name, range, start, end] of [
    ['prefix', 'bytes=0-15', 0, 15],
    ['suffix', 'bytes=-16', source.length - 16, source.length - 1],
    ['open', 'bytes=16-', 16, source.length - 1],
  ]) {
    await request(
      'download-range-' + name,
      'GET',
      path,
      206,
      first,
      undefined,
      (body, response) => {
        assert.deepEqual(body, source.subarray(start, end + 1));
        assert.equal(response.headers.get('content-range'), `bytes ${start}-${end}/${source.length}`);
        assert.equal(Number(response.headers.get('content-length')), end - start + 1);
      },
      { binary: true, headers: { Range: range } },
    );
  }
  await request('download-not-modified', 'GET', path, 304, first, undefined, (body) => assert.equal(body, ''), {
    headers: { 'If-None-Match': etag, 'Cache-Control': 'max-age=0' },
  });
  // 当前 sendFile 把发送层 RangeError 转为 NotFoundException；冻结实际 404，不能擅自按 RFC 改成 416。
  await request(
    'download-range-unsatisfiable',
    'GET',
    path,
    404,
    first,
    undefined,
    (body, response) => {
      assert.deepEqual(body, { message: 'Not Found' });
      assert.equal(response.headers.get('content-range'), `bytes */${source.length}`);
    },
    { headers: { Range: `bytes=${source.length + 1}-` } },
  );
  await request('download-info-missing-selector', 'POST', '/api/download/info', 400, first, {});
  await request('download-info-other-denied', 'POST', '/api/download/info', 400, second, { assetIds: [a] });
  await request('download-info-assets', 'POST', '/api/download/info', 201, first, { assetIds: [a, b] }, (body) => {
    assert.deepEqual(body.archives.flatMap((archive) => archive.assetIds).sort(), [a, b].sort());
    assert.equal(body.totalSize, originals.get(a).bytes.length + originals.get(b).bytes.length);
  });
  await request(
    'download-archive-assets',
    'POST',
    '/api/download/archive',
    200,
    first,
    { assetIds: [a, b], archiveName: 'contract1970' },
    (body, response) => {
      assert.match(response.headers.get('content-type'), /zip|octet-stream/);
      const archive = resolve(evidence, 'download.zip');
      writeFileSync(archive, body);
      const names = execFileSync('unzip', ['-Z1', archive], { encoding: 'utf8' }).trim().split('\n');
      assert.deepEqual(names.sort(), [originals.get(a).filename, originals.get(b).filename].sort());
      for (const id of [a, b]) {
        const original = originals.get(id);
        assert.deepEqual(execFileSync('unzip', ['-p', archive, original.filename]), original.bytes);
      }
    },
    { binary: true },
  );
}

/** @param assetIds 本轮 U1 的资源 ID，不能包含其他账号资源。@returns JSONL 初始快照、增量、检查点隔离与重置的真实协议闭环。 */
async function synchronization(assetIds) {
  const types = ['AssetsV2', 'AssetExifsV1'];
  await request('sync-invalid-type', 'POST', '/api/sync/stream', 400, first, { types: ['invalid'] });
  const snapshot = await request(
    'sync-initial-snapshot',
    'POST',
    '/api/sync/stream',
    200,
    first,
    { types },
    (frames, response) => {
      assert.match(response.headers.get('content-type'), /^application\/jsonlines\+json/);
      assert.equal(response.headers.get('cache-control'), 'no-transform');
      assert.equal(frames.at(-1).type, 'SyncCompleteV1');
      assert.deepEqual(
        frames
          .filter((frame) => frame.type === 'AssetV2')
          .map((frame) => frame.data.id)
          .sort(),
        assetIds.slice().sort(),
      );
      assert(
        frames
          .filter((frame) => frame.type === 'AssetV2')
          .every((frame) => frame.data.ownerId === first.id && frame.data.fileCreatedAt.startsWith('1970-')),
      );
    },
  );
  await request('sync-other-account-no-assets', 'POST', '/api/sync/stream', 200, second, { types }, (frames) => {
    assert(!frames.some((frame) => frame.type === 'AssetV2'));
    assert.equal(frames.at(-1).type, 'SyncCompleteV1');
  });
  const acks = snapshot.map((frame) => frame.ack);
  await request('sync-ack-initial', 'POST', '/api/sync/ack', 204, first, { acks });
  const checkpoints = await request('sync-ack-read', 'GET', '/api/sync/ack', 200, first, undefined, (body) =>
    assert(body.some((item) => item.type === 'AssetV2')),
  );
  await request('sync-ack-repeat', 'POST', '/api/sync/ack', 204, first, { acks });
  await request('sync-ack-repeat-readback', 'GET', '/api/sync/ack', 200, first, undefined, (body) =>
    assert.deepEqual(body, checkpoints),
  );
  await request('sync-ack-other-isolated', 'GET', '/api/sync/ack', 200, second, undefined, (body) =>
    assert.deepEqual(body, []),
  );
  await request('sync-source-change', 'PUT', `/api/assets/${assetIds[0]}`, 200, first, { isFavorite: true });
  const delta = await request(
    'sync-incremental-change',
    'POST',
    '/api/sync/stream',
    200,
    first,
    { types },
    (frames) => {
      assert(
        frames.some(
          (frame) => frame.type === 'AssetV2' && frame.data.id === assetIds[0] && frame.data.isFavorite === true,
        ),
      );
      assert.equal(frames.at(-1).type, 'SyncCompleteV1');
      assert(frames.filter((frame) => frame.type === 'AssetV2').every((frame) => assetIds.includes(frame.data.id)));
    },
  );
  await request('sync-ack-delta', 'POST', '/api/sync/ack', 204, first, { acks: delta.map((frame) => frame.ack) });
  await request('sync-invalid-ack-type', 'POST', '/api/sync/ack', 400, first, { acks: ['invalid|checkpoint'] });
  await request('sync-ack-count-limit', 'POST', '/api/sync/ack', 400, first, { acks: Array(1001).fill(acks[0]) });
  await request('sync-ack-delete-one', 'DELETE', '/api/sync/ack', 204, first, { types: ['AssetV2'] });
  await request('sync-ack-delete-readback', 'GET', '/api/sync/ack', 200, first, undefined, (body) =>
    assert(!body.some((item) => item.type === 'AssetV2')),
  );
  await request('sync-ack-delete-all', 'DELETE', '/api/sync/ack', 204, first, {});
  await request('sync-ack-all-empty', 'GET', '/api/sync/ack', 200, first, undefined, (body) =>
    assert.deepEqual(body, []),
  );
}

/** @param a 第一个测试资产。@param b 第二个测试资产。@returns 任意 JSON 元数据的单项及批量增删、越权拒绝和独立回读。 */
async function assetMetadata(a, b) {
  const value = { label: '1970 测试', nested: { empty: null, list: [1, true, 'x'] } };
  const key = 'compat.fixture';
  await request('metadata-upsert', 'PUT', `/api/assets/${a}/metadata`, 200, first, { items: [{ key, value }] });
  await request('metadata-get-key', 'GET', `/api/assets/${a}/metadata/${key}`, 200, first, undefined, (body) =>
    assert.deepEqual(body.value, value),
  );
  await request('metadata-list', 'GET', `/api/assets/${a}/metadata`, 200, first, undefined, (body) =>
    assert(body.some((item) => item.key === key)),
  );
  await request('metadata-other-denied', 'GET', `/api/assets/${a}/metadata/${key}`, 400, second);
  await request('metadata-bulk-upsert', 'PUT', '/api/assets/metadata', 200, first, {
    items: [
      { assetId: a, key, value: { revision: 2 } },
      { assetId: b, key, value },
    ],
  });
  await request('metadata-bulk-readback', 'GET', `/api/assets/${a}/metadata/${key}`, 200, first, undefined, (body) =>
    assert.deepEqual(body.value, { revision: 2 }),
  );
  await request('metadata-bulk-delete', 'DELETE', '/api/assets/metadata', 204, first, { items: [{ assetId: b, key }] });
  await request('metadata-delete', 'DELETE', `/api/assets/${a}/metadata/${key}`, 204, first);
  await request('metadata-empty-after-delete', 'GET', `/api/assets/${a}/metadata`, 200, first, undefined, (body) =>
    assert(!body.some((item) => item.key === key)),
  );
}

/** @param a 分享内资源。@param b 后续加入的资源。@param c 分享外资源。@returns 分享链接的访问范围与撤销闭环。 */
async function sharing(a, b, c) {
  const link = created(
    'links',
    await request('share-create', 'POST', '/api/shared-links', 201, first, {
      type: 'INDIVIDUAL',
      assetIds: [a],
      description: runId,
      allowDownload: true,
    }),
  );
  const query = `?key=${encodeURIComponent(link.key)}`;
  await request('share-list', 'GET', '/api/shared-links', 200, first, undefined, (body) =>
    assert(body.some((item) => item.id === link.id)),
  );
  await request('share-read', 'GET', `/api/shared-links/${link.id}`, 200, first);
  await request('share-cross-user', 'GET', `/api/shared-links/${link.id}`, 400, second);
  await request('share-anonymous-me', 'GET', '/api/shared-links/me' + query, 200, null, undefined, (body) =>
    assert.equal(body.id, link.id),
  );
  await request('share-member-read', 'GET', `/api/assets/${a}` + query, 200);
  await request('share-nonmember-denied', 'GET', `/api/assets/${c}` + query, 400);
  await request('share-add', 'PUT', `/api/shared-links/${link.id}/assets`, 200, first, { assetIds: [b] });
  await request('share-added-read', 'GET', `/api/assets/${b}` + query, 200);
  await request('share-remove', 'DELETE', `/api/shared-links/${link.id}/assets`, 200, first, { assetIds: [b] });
  await request('share-removed-denied', 'GET', `/api/assets/${b}` + query, 400);
  await request('share-update', 'PATCH', `/api/shared-links/${link.id}`, 200, first, { allowDownload: false });
  await request('share-download-disabled', 'GET', `/api/assets/${a}/original` + query, 404);
  await request('share-delete', 'DELETE', `/api/shared-links/${link.id}`, 204, first);
  await request('share-revoked', 'GET', '/api/shared-links/me' + query, 401);
}

/** @returns 当前关闭的 OAuth/Passkey 的准确拒绝合同及移动重定向；不计作提供方或认证器成功路径。 */
async function disabledAuthentication() {
  await request(
    'oauth-disabled-authorize',
    'POST',
    '/api/oauth/authorize',
    400,
    null,
    { redirectUri: 'https://contract.example.invalid/auth/login' },
    (body) => assert.equal(body.message, 'OAuth is not enabled'),
  );
  await request(
    'oauth-disabled-callback',
    'POST',
    '/api/oauth/callback',
    400,
    null,
    { url: 'https://contract.example.invalid/auth/login?code=invalid', state: 'contract-state' },
    (body) => assert.equal(body.message, 'OAuth is not enabled'),
  );
  await request('oauth-disabled-backchannel', 'POST', '/api/oauth/backchannel-logout', 400, null, {
    logout_token: 'invalid',
  });
  await request(
    'oauth-mobile-redirect',
    'GET',
    '/api/oauth/mobile-redirect?code=contract-code&state=contract-state',
    307,
    null,
    undefined,
    (body, response) => {
      const location = new URL(response.headers.get('location'));
      assert.equal(location.protocol, 'app.immich:');
      assert.equal(location.searchParams.get('code'), 'contract-code');
      assert.equal(location.searchParams.get('state'), 'contract-state');
    },
  );
  await request(
    'passkey-disabled-authentication-start',
    'POST',
    '/api/passkeys/authentication/start',
    400,
    null,
    {},
    (body) => assert.equal(body.message, 'Passkeys are disabled'),
  );
  await request(
    'passkey-disabled-authentication-finish',
    'POST',
    '/api/passkeys/authentication/finish',
    400,
    null,
    { response: { id: 'Y29udHJhY3Q', response: {} } },
    (body) => assert.equal(body.message, 'Passkeys are disabled'),
  );
}

/** @param active 期待的维护模式状态。@returns 在六十秒内观察到稳定模式；仅等待启动，不算业务断言。 */
async function waitMaintenance(active) {
  const deadline = Date.now() + 60000;
  while (true) {
    try {
      const response = await fetch(base + '/api/admin/maintenance/status', { signal: AbortSignal.timeout(2000) });
      if (response.status === 200 && (await response.json()).active === active) return;
    } catch {}
    assert(Date.now() < deadline, 'Maintenance transition timed out');
    await new Promise((done) => setTimeout(done, 500));
  }
}

/** @returns 专用测试栈的正常/维护进程切换、备份文件上传下载删除及正常服务恢复；不执行真实数据库恢复。 */
async function maintenanceLifecycle() {
  await request('maintenance-normal-status', 'GET', '/api/admin/maintenance/status', 200, null, undefined, (body) =>
    assert.deepEqual(body, { active: false, action: 'end' }),
  );
  await request('maintenance-normal-login-rejected', 'POST', '/api/admin/maintenance/login', 400, null, {});
  await request('restore-setup-already-configured', 'POST', '/api/admin/database-backups/start-restore', 400);
  const worker = `${identity.project}-worker-1`;
  let maintenanceActor;
  let entered = false;
  // 避免 API 和独立 worker 同时竞争维护进程锁；只暂停本项目的 worker。
  execFileSync('docker', ['stop', '-t', '15', worker], { stdio: 'pipe' });
  try {
    await request(
      'maintenance-enter',
      'POST',
      '/api/admin/maintenance',
      201,
      admin,
      { action: 'start' },
      (body, response) => {
        const cookie = response.headers.get('set-cookie')?.match(/immich_maintenance_token=([^;]+)/)?.[1];
        assert(cookie, 'Maintenance transition did not provide a normal login cookie');
        maintenanceActor = { cookie: `immich_maintenance_token=${cookie}` };
      },
    );
    entered = true;
    await waitMaintenance(true);
    runningMode = 'maintenance';
    await request('maintenance-ping', 'GET', '/api/server/ping', 200, null, undefined, (body) =>
      assert.deepEqual(body, { res: 'pong' }),
    );
    await request('maintenance-version', 'GET', '/api/server/version', 200, null, undefined, (body) =>
      assert.equal(body.major, 3),
    );
    await request('maintenance-config', 'GET', '/api/server/config', 200);
    await request(
      'maintenance-status',
      'GET',
      '/api/admin/maintenance/status',
      200,
      maintenanceActor,
      undefined,
      (body) => assert.equal(body.active, true),
    );
    await request(
      'maintenance-detect-install',
      'GET',
      '/api/admin/maintenance/detect-install',
      200,
      maintenanceActor,
      undefined,
      (body) => assert(Array.isArray(body.storage)),
    );
    await request('maintenance-login-missing', 'POST', '/api/admin/maintenance/login', 401, null, {});
    await request('maintenance-login-invalid', 'POST', '/api/admin/maintenance/login', 401, null, { token: 'invalid' });
    await request(
      'maintenance-login-cookie',
      'POST',
      '/api/admin/maintenance/login',
      201,
      maintenanceActor,
      {},
      // 维护 JWT 使用实际登录账号名称，不能依赖首次建栈时的固定夹具名字。
      (body) => assert.equal(body.username, admin.name),
    );
    await request('maintenance-backups-anonymous', 'GET', '/api/admin/database-backups', 401);
    await request('maintenance-normal-token-rejected', 'GET', '/api/admin/database-backups', 401, admin);
    await request(
      'maintenance-backups-authenticated',
      'GET',
      '/api/admin/database-backups',
      200,
      maintenanceActor,
      undefined,
      (body) => assert(Array.isArray(body.backups)),
    );
    const content = `-- ${runId} synthetic backup transport fixture\nSELECT 1;\n`;
    const name = `${runId}.sql`;
    const savedName = `uploaded-${name}`;
    ledger.files.push(`/data/backups/${savedName}`);
    saveLedger();
    const form = new FormData();
    form.set('file', new Blob([content], { type: 'application/sql' }), name);
    await request(
      'maintenance-backup-upload',
      'POST',
      '/api/admin/database-backups/upload',
      201,
      maintenanceActor,
      form,
    );
    await request(
      'maintenance-backup-listed',
      'GET',
      '/api/admin/database-backups',
      200,
      maintenanceActor,
      undefined,
      (body) =>
        assert(
          body.backups.some((item) => item.filename === savedName && item.filesize === Buffer.byteLength(content)),
        ),
    );
    await request(
      'maintenance-backup-download-exact',
      'GET',
      `/api/admin/database-backups/${savedName}`,
      200,
      maintenanceActor,
      undefined,
      (body) => assert.equal(body, content),
    );
    await request('maintenance-backup-delete', 'DELETE', '/api/admin/database-backups', 200, maintenanceActor, {
      backups: [savedName],
    });
    await request(
      'maintenance-backup-removed',
      'GET',
      '/api/admin/database-backups',
      200,
      maintenanceActor,
      undefined,
      (body) => assert(!body.backups.some((item) => item.filename === savedName)),
    );
    await request(
      'maintenance-backup-after-delete',
      'GET',
      `/api/admin/database-backups/${savedName}`,
      404,
      maintenanceActor,
    );
  } finally {
    try {
      if (entered && maintenanceActor) {
        await waitMaintenance(true);
        runningMode = 'maintenance';
        await request('maintenance-exit', 'POST', '/api/admin/maintenance', 201, maintenanceActor, { action: 'end' });
        await waitMaintenance(false);
        runningMode = 'normal';
      }
    } finally {
      execFileSync('docker', ['start', worker], { stdio: 'pipe' });
    }
  }
  await request('maintenance-normal-service-restored', 'GET', '/api/users/me', 200, admin, undefined, (body) =>
    assert.equal(body.id, admin.id),
  );
}

/** @returns 执行只作用于本轮账号资源的清理；失败保留 ledger 并使整轮非零退出。 */
async function cleanup() {
  if (first && ledger.assets.length) {
    await request('cleanup-assets', 'DELETE', '/api/assets', 204, first, { ids: ledger.assets, force: true });
    // 永久删除通过后台任务完成；单次 204 不能代替最终资源消失。
    const deadline = Date.now() + 30000;
    while (true) {
      const found = await request('cleanup-search', 'POST', '/api/search/metadata', 200, first, {});
      if (!found.assets.items.length) break;
      assert(Date.now() < deadline, 'Asset cleanup did not reach terminal state');
      await new Promise((done) => setTimeout(done, 500));
    }
  }
  if (admin)
    for (const id of ledger.users) {
      await request('cleanup-user', 'DELETE', `/api/admin/users/${id}`, 200, admin, { force: true }, (body) => {
        assert.equal(body.id, id);
        assert.equal(body.status, 'removing');
      });
    }
  if (ledger.users.length) {
    for (const id of [...ledger.users, ...ledger.assets]) assert.match(id, /^[a-f\d-]{36}$/);
    const userIds = ledger.users.map((id) => `'${id}'`).join(',');
    const assetIds = ledger.assets.map((id) => `'${id}'`).join(',') || "'00000000-0000-4000-8000-000000000000'";
    // 只读 SQL 是独立清理证据；业务夹具仍全部经公开 API 创建和删除。
    const sql = `BEGIN READ ONLY; SELECT json_build_object('users', (SELECT count(*) FROM "user" WHERE id IN (${userIds})), 'assets', (SELECT count(*) FROM asset WHERE id IN (${assetIds}))); COMMIT;`;
    const deadline = Date.now() + 30000;
    while (true) {
      const output = execFileSync(
        'docker',
        [
          'exec',
          '-i',
          `${identity.project}-database-1`,
          'psql',
          '-XAtq',
          '-v',
          'ON_ERROR_STOP=1',
          '-U',
          'postgres',
          '-d',
          'immich',
        ],
        { input: sql, encoding: 'utf8' },
      );
      const counts = JSON.parse(output.trim());
      writeFileSync(resolve(evidence, 'cleanup-database.json'), JSON.stringify(counts, null, 2));
      if (!counts.users && !counts.assets) break;
      assert(Date.now() < deadline, 'Database cleanup did not reach terminal state');
      await new Promise((done) => setTimeout(done, 500));
    }
    const files = JSON.parse(
      execFileSync(
        'docker',
        [
          'exec',
          `${identity.project}-worker-1`,
          'node',
          '-e',
          'const fs=require("node:fs");process.stdout.write(JSON.stringify(process.argv.slice(1).filter(p=>fs.existsSync(p))));',
          ...ledger.files,
        ],
        { encoding: 'utf8' },
      ),
    );
    writeFileSync(resolve(evidence, 'cleanup-files.json'), JSON.stringify({ remainingOriginalFiles: files }, null, 2));
    assert.deepEqual(files, [], 'Original file remained after deletion');
  }
}

try {
  for (const [name, execute] of Object.entries({
    accounts,
    discovery,
    authentication,
    userAdministration,
    profile,
    sessions,
    configuration,
    media,
    videoMedia,
    largeVideoMedia,
    websocketProtocol,
    backupLocal,
    administratorBoundary,
    anonymousBoundary,
    disabledAuthentication,
    maintenanceLifecycle,
  })) {
    currentSuite = name;
    try {
      await execute();
      console.log(`${name}: passed`);
    } catch (error) {
      failures.push({ suite: name, error: error.message });
      console.error(`${name}: failed - ${error.message}`);
      if (name === 'accounts') break;
    }
  }
} finally {
  currentSuite = 'cleanup';
  try {
    await cleanup();
  } catch (error) {
    failures.push({ suite: 'cleanup', error: error.message });
  }
  // 私有证据目录保留本轮容器日志，不能把 stdout 采集成功误当成 stderr 也已采集。
  for (const role of ['api', 'worker']) {
    const output = spawnSync('docker', ['logs', '--timestamps', `${identity.project}-${role}-1`], {
      encoding: 'utf8',
      maxBuffer: 32 * 1024 * 1024,
    });
    writeFileSync(resolve(evidence, `${role}.stdout.log`), output.stdout || '');
    writeFileSync(resolve(evidence, `${role}.stderr.log`), output.stderr || '');
    if (output.status !== 0) failures.push({ suite: 'log-capture', error: `${role}: log capture failed` });
  }
  const summary = {
    runId,
    apiImage: identity.api,
    inventoryRevision: matrix.baseline,
    finishedAt: new Date().toISOString(),
    requests: records.length,
    passed: records.filter((item) => item.result === 'passed').length,
    failed: records.filter((item) => item.result === 'failed').length,
    failures,
    protocolEvidence,
    partiallyExercisedContracts: new Set(
      records.filter((item) => item.result === 'passed').map((item) => item.contractId),
    ).size,
    fullyAcceptedContracts: 0,
    scope: 'partial executable baseline; unimplemented matrix branches remain open',
    evidence,
  };
  writeFileSync(resolve(evidence, 'summary.json'), JSON.stringify(summary, null, 2));
  saveLedger();
  console.log(JSON.stringify(summary, null, 2));
  if (failures.length) process.exitCode = 1;
}
