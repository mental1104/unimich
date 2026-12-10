/** 在独占隔离栈真实浏览任务页，点击开始/暂停/继续/失败重试，确认失败阻止门禁、恢复后自动启用。
 * 参数：私人隔离状态目录、样本目录、内部 API URL。Docker/browser 由外部 harness 提供，不接触生产。
 */
import fs from 'node:fs';
import assert from 'node:assert/strict';
import { randomBytes, createHash } from 'node:crypto';
import { createRequire } from 'node:module';
import { resolve, basename } from 'node:path';
import { setTimeout } from 'node:timers/promises';
const { chromium, expect } = createRequire(new URL('../../../webui/package.json', import.meta.url))('@playwright/test');
const [state, samples, base] = process.argv.slice(2);
const identity = JSON.parse(fs.readFileSync(resolve(state, 'identity.json')));
assert.equal(identity.project, 'immich-contract-' + createHash('sha256').update(state).digest('hex').slice(0, 10));
assert.equal(new URL(base).hostname, 'api');
const runID = 'content-browser-' + Date.now() + '-' + randomBytes(4).toString('hex');
const output = resolve(state, 'runs', runID); fs.mkdirSync(output, { recursive: true, mode: 0o700 });
fs.chmodSync(output,0o700);
const adminCredentials = JSON.parse(fs.readFileSync(resolve(state, 'admin.json')));
const observations = [], errors = [];
let admin, owner, browser, failure;

/** api 以 token 的身份请求 method/path，body 为 JSON/FormData；只保存状态码，不保存登录或媒体正文。 */
async function api(label, method, path, status, body, token = admin) {
  const form = body instanceof FormData;
  const response = await fetch(base + path, { method, redirect: 'manual', signal: AbortSignal.timeout(30000),
    headers: { ...(token ? { Authorization: 'Bearer ' + token } : {}), ...(body && !form ? { 'Content-Type': 'application/json' } : {}) },
    body: body ? form ? body : JSON.stringify(body) : undefined });
  observations.push({ label, status: response.status, expected: status }); assert.equal(response.status, status, label);
  const bytes = await response.arrayBuffer(); return bytes.byteLength ? JSON.parse(Buffer.from(bytes)) : undefined;
}

/** upload 只上传本测试合成/授权副本；普通账号 token 决定资产所有者，文件不进入测试报告。 */
async function upload(label, token, bytes, name) {
  const data = new FormData(); data.set('assetData', new Blob([bytes]), name);
  data.set('fileCreatedAt', '1970-01-02T00:00:00.000Z'); data.set('fileModifiedAt', '1970-01-02T00:00:00.000Z');
  return api(label, 'POST', '/api/assets', 201, data, token);
}

try {
  admin = (await api('admin-login', 'POST', '/api/auth/login', 201, { email: adminCredentials.email, password: adminCredentials.password }, undefined)).accessToken;
  const initial = await api('initial-progress', 'GET', '/api/admin/fork/content-inventory', 200);
  assert.equal(initial.total, 0); assert.equal(initial.sealed, false);
  await api('initial-pause', 'PUT', '/api/admin/fork/content-inventory', 200, { command: 'pause' });
  const account = { email: runID + '@example.invalid', password: randomBytes(24).toString('hex'), name: 'Content browser fixture', shouldChangePassword: false };
  owner = await api('create-owner', 'POST', '/api/admin/users', 201, account);
  const ownerToken = (await api('owner-login', 'POST', '/api/auth/login', 201, account, undefined)).accessToken;
  const sample = JSON.parse(fs.readFileSync(resolve(samples, 'manifest.json'))).samples.find(item => item.format === 'jpeg');
  assert.equal(basename(sample.file), sample.file);
  await upload('valid-seed', ownerToken, fs.readFileSync(resolve(samples, sample.file)), sample.file);
  const invalid = await upload('invalid-seed', ownerToken, Buffer.from([255, 216, 255, 225, 0, 15, 0]), 'invalid.jpg');
  // 使用隔离浏览器镜像自带的 Chromium；不把宿主浏览器或真实用户会话带入验收。
  const installed = fs.readdirSync('/ms-playwright').find(name => /^chromium-\d+$/.test(name));
  const executablePath = ['chrome-linux64/chrome','chrome-linux/chrome'].map(name=>resolve('/ms-playwright',installed ?? '',name)).find(name=>fs.existsSync(name));
  assert(executablePath,'Owned Chromium executable required');
  browser = await chromium.launch({ executablePath,headless: true, args: ['--no-sandbox'] });
  const context = await browser.newContext({ viewport: { width: 1440, height: 1100 }, locale: 'en-US', serviceWorkers: 'block' });
  const login = await context.request.post(base + '/api/auth/login', { data: { email: adminCredentials.email, password: adminCredentials.password } }); assert.equal(login.status(), 201);
  const page = await context.newPage(); page.on('pageerror', error => errors.push(error.message));
  await page.goto(base + '/admin/queues', { waitUntil: 'domcontentloaded' });
  await expect(page.getByRole('heading', { name: 'Content fingerprint backfill', exact: true })).toBeVisible({ timeout: 30000 });
  const panel = page.getByRole('heading', { name: 'Content fingerprint backfill', exact: true }).locator('..');
  await expect(page.getByText('Global gate requested; waiting for verified coverage', { exact: true })).toBeVisible();
  await panel.getByRole('button', { name: 'Start full backfill', exact: true }).click();
  await expect(panel.getByRole('button', { name: 'Pause', exact: true })).toBeEnabled({ timeout: 15000 });
  // 一次控制请求失败不能永久锁住控件；之后恢复真实网络并重试相同操作。
  await page.route('**/api/admin/fork/content-inventory', async route => {
    if (route.request().method() === 'PUT') await route.fulfill({ status: 503, contentType: 'application/json', body: '{"message":"Synthetic network failure"}' });
    else await route.continue();
  });
  await panel.getByRole('button', { name: 'Pause', exact: true }).click();
  await expect(panel.getByRole('alert')).toBeVisible();
  await expect(panel.getByRole('button', { name: 'Pause', exact: true })).toBeEnabled();
  await page.unroute('**/api/admin/fork/content-inventory');
  await panel.getByRole('button', { name: 'Pause', exact: true }).click();
  await expect(page.getByText('Backfill queue paused', { exact: true })).toBeVisible({ timeout: 15000 });
  await panel.getByRole('button', { name: 'Resume', exact: true }).click();
  await expect(panel.getByRole('button', { name: 'Retry failed task', exact: true })).toBeVisible({ timeout: 60000 });
  const failed = await api('failed-state', 'GET', '/api/admin/fork/content-inventory', 200);
  assert.equal(failed.gateReady, false); assert.equal(failed.failed, 1); assert(failed.failures.some(item => item.assetId === invalid.id));
  await page.screenshot({ path: resolve(output, 'blocked.png'), fullPage: true });
  await api('delete-owned-invalid', 'DELETE', '/api/assets', 204, { ids: [invalid.id], force: true }, ownerToken);
  const end = Date.now() + 60000;
  while ((await api('await-invalid-cleanup', 'GET', '/api/admin/fork/content-inventory', 200)).failed !== 0) { assert(Date.now() < end); await setTimeout(250); }
  await panel.getByRole('button', { name: 'Retry failed task', exact: true }).click();
  await expect(page.getByText('Global deduplication gate is ready', { exact: true })).toBeVisible({ timeout: 60000 });
  const ready = await api('ready-state', 'GET', '/api/admin/fork/content-inventory', 200); assert.equal(ready.sealed, true); assert.equal(ready.pending, 0); assert.equal(ready.ready, 1);
  await page.screenshot({ path: resolve(output, 'ready.png'), fullPage: true });
  assert.equal(errors.length, 0, 'Browser emitted uncaught errors');
} catch (error) { failure = { message: error.message }; }
finally {
  if (owner && admin) {
    try { await api('cleanup-owner', 'DELETE', '/api/admin/users/' + owner.id, 200, { force: true }); }
    catch { failure ??= { message: 'Browser fixture cleanup failed' }; }
  }
  await browser?.close();
  const summary = { kind: 'content_inventory_browser', passed: !failure, requests: observations.length, failure, errors, observations, evidence: output };
  fs.writeFileSync(resolve(output, 'summary.json'), JSON.stringify(summary, null, 2), { mode: 0o600 });
  console.log(JSON.stringify({ ...summary, observations: undefined })); if (failure) process.exitCode = 1;
}
