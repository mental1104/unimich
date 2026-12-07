/** 独立浏览器客户端：stdin接收隔离账号，不写凭据；stdout只返回页面、资源和协议观察。 */
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
let input = '';
for await (const chunk of process.stdin) input += chunk;
const fixture = JSON.parse(input);
const require = createRequire('/deps/.pnpm/@playwright+test@1.63.0/node_modules/@playwright/test/package.json');
const { chromium } = require('playwright');
const browser = await chromium.launch({ executablePath: '/ms-playwright/chromium-1254/chrome-linux64/chrome', args: ['--no-sandbox'] });
try {
  const context = await browser.newContext({ locale: 'en-US' });
  const page = await context.newPage();
  const errors = [], failures = [], resources = [], pages = [];
  const networkFailures = [];
  page.on('pageerror', error => errors.push(error.message));
  // 无HTTP响应的资源失败也要记录，避免只看HTTP状态而漏掉脚本、样式和字体的连接错误。
  page.on('requestfailed', request => {
    const url = new URL(request.url());
    if (url.origin === fixture.base) networkFailures.push({ path: url.pathname, type: request.resourceType(), error: request.failure()?.errorText });
  });
  page.on('response', response => {
    const url = new URL(response.url());
    if (url.origin === fixture.base) {
      resources.push({ path: url.pathname, status: response.status(), type: response.request().resourceType() });
      if (response.status() >= 400) failures.push({ path: url.pathname, status: response.status() });
    }
  });
  await page.goto(fixture.base + '/auth/login?autoLaunch=0');
  await page.getByLabel('Email', { exact: true }).fill(fixture.email);
  await page.getByLabel('Password', { exact: true }).fill(fixture.password);
  await page.getByRole('button', { name: 'Login', exact: true }).click();
  await page.waitForURL('**/photos', { timeout: 30000 });
  await page.waitForLoadState('networkidle');
  assert.match(fixture.albumID, /^[a-f0-9-]{36}$/i);
  for (const pathname of ['/photos', '/albums', '/albums/' + fixture.albumID]) {
    const opened = await page.goto(fixture.base + pathname);
    assert.equal(opened.status(), 200);
    await page.waitForLoadState('networkidle');
    assert.equal(new URL(page.url()).pathname, pathname);
    // 真正刷新同一深链，验证Cookie与页面入口承接，不用直接导航代替reload。
    const reloaded = await page.reload();
    assert.equal(reloaded.status(), 200);
    await page.waitForLoadState('networkidle');
    assert.equal(new URL(page.url()).pathname, pathname);
    assert.match(await page.title(), /Unimich/i);
    pages.push({ path: pathname, title: await page.title(), openedDirectly: true, documentStatus: opened.status(), reloaded: true, reloadStatus: reloaded.status(), refreshed: true });
  }
  assert(resources.some(response => response.type === 'script' && response.status === 200), 'Frontend JavaScript must load');
  assert(resources.some(response => response.path === '/api/auth/login' && response.status === 201), 'Real browser login required');
  assert.deepEqual(errors, [], 'Browser runtime errors');
  assert.deepEqual(failures, [], 'Failed same-origin resources');
  assert.deepEqual(networkFailures, [], 'Failed same-origin network requests');
  assert(resources.some(response => response.type === 'stylesheet' && response.status === 200), 'Frontend CSS must load');
  assert(resources.some(response => response.type === 'font' && response.status === 200), 'Frontend fonts must load');
  console.log(JSON.stringify({ passed: true, browserVersion: browser.version(), pages, resources, errors, failures, networkFailures }));
} finally {
  await browser.close();
}
