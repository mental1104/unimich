import { MediaType } from '#lib/constants.ts';
import type { SearchPresetCatalog } from '#lib/queries/search-preset.query.ts';
import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { test as base, expect } from '#test/medium/fixtures.ts';
import { mkdir } from 'node:fs/promises';

/** 中文截图使用独立worker上下文，不把语言脚本带入其他搜索回归用例。 */
const test = base.extend({
  workerContext: [
    async ({ browser }, use, info) => {
      const context = await browser.newContext({
        baseURL: info.project.use.baseURL,
        locale: 'zh-CN',
        timezoneId: 'UTC',
        serviceWorkers: 'block',
        reducedMotion: 'reduce',
      });
      await context.addInitScript(() => {
        if (location.protocol.startsWith('http')) localStorage.setItem('lang', 'zh-Hans');
      });
      await use(context);
      await context.close();
    },
    { scope: 'worker' },
  ],
});

/** 桩出既有场景分组和地名依赖，不改变待测搜索查询。 */

test.beforeEach(async ({ context, api }) => {
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await context.route('**/api/fork/scene-stacks/query', (route) => route.fulfill({ json: { groups: [] } }));
});

/** 完整布局验证左栏展开、规则照片直达、编辑持久化与单张照片返回；仅使用合成资料。 */
test('opens rules from the sidebar as photos and reveals conditions only in the editor', async ({
  page,
  context,
  api,
  data,
  app,
}) => {
  const folderId = '44444444-4444-4444-8444-444444444444';
  const firstId = '11111111-1111-4111-8111-111111111111';
  const secondId = '33333333-3333-4333-8333-333333333333';
  const catalog: SearchPresetCatalog = {
    folders: [{ id: folderId, name: '旅行与生活' }],
    presets: [
      {
        id: firstId,
        name: '旅行中收藏的照片',
        folderId,
        conditions: { mediaType: MediaType.Image, isFavorite: true, city: 'Kyoto' },
      },
      {
        id: '22222222-2222-4222-8222-222222222222',
        name: '京都 · 风景记录',
        folderId,
        conditions: { city: 'Kyoto', mediaType: MediaType.Image },
      },
      {
        id: secondId,
        name: '高感光度照片',
        folderId: null,
        conditions: { mediaType: MediaType.Image, exifConditions: [{ field: 'iso', operator: 'gte', value: 1600 }] },
      },
    ],
  };
  const assets = Array.from({ length: 160 }, (_, index) =>
    factory.asset({ ownerId: data.user.id, isFavorite: index < 80, originalFileName: `Sample-${index + 1}.jpg` }),
  );
  data.addAssets(assets);
  api.on({
    searchAssets: ({ body }) => {
      const result = data.searchAssets({});
      const items = assets.slice(body.city === 'Kyoto' ? 0 : 80, body.city === 'Kyoto' ? 80 : 160);
      return { json: { ...result, assets: { ...result.assets, items, total: items.length, count: items.length } } };
    },
  });
  await context.route('**/api/fork/search-presets/**', async (route) => {
    if (route.request().method() === 'GET') {
      await route.fulfill({ json: catalog });
      return;
    }
    const id = new URL(route.request().url()).pathname.split('/').at(-1);
    expect(route.request().method()).toBe('PATCH');
    const body = route.request().postDataJSON();
    catalog.presets = catalog.presets.map((preset) => (preset.id === id ? { ...preset, ...body } : preset));
    await route.fulfill({ json: catalog.presets.find((preset) => preset.id === id) });
  });
  await page.setViewportSize({ width: 1440, height: 960 });
  await page.goto(Route.photos());
  await page.getByRole('button', { name: '展开或收起相册分组', exact: true }).click();
  await expect(page).toHaveURL(Route.photos());
  await page.getByRole('button', { name: '展开或收起文件夹: 旅行与生活', exact: true }).click();
  await page.getByTestId('album-directory').getByRole('link', { name: '旅行中收藏的照片', exact: true }).click();
  await expect(page).toHaveURL(Route.savedSearches({ ruleId: firstId, folderId }));
  await expect(app.timeline.thumbnail(assets[0])).toBeVisible();
  await expect
    .poll(async () => app.timeline.thumbnail(assets[0]).evaluate((element) => element.getBoundingClientRect().height))
    .toBeLessThanOrEqual(235.5);
  await expect(page.locator('#search-chips')).toHaveCount(0);
  await expect(page.getByText('同时满足以下条件', { exact: true })).toHaveCount(0);
  expect(api.searchAssets).toHaveBeenCalledWith({
    body: expect.objectContaining({ city: 'Kyoto', isFavorite: true, type: 'IMAGE' }),
  });
  const square = page.getByRole('button', { name: '正方形', exact: true });
  await square.click();
  await expect(square).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(() => app.timeline.thumbnail(assets[0]).evaluate((el) => el.clientWidth - el.clientHeight)).toBe(0);
  await square.click();
  // 大于一屏的结果必须能在内部滚动容器中继续呈现，切换规则时回到顶部。
  const scroller = page.locator('main > .immich-scrollbar');
  await scroller.evaluate((element) => {
    element.scrollTop = element.scrollHeight;
  });
  await expect(app.timeline.thumbnail(assets[79])).toBeVisible();
  await scroller.evaluate((element) => {
    element.scrollTop = 0;
  });
  await expect(app.timeline.thumbnail(assets[0])).toBeVisible();
  const output = process.env.SAVED_SEARCH_PREVIEW_DIR;
  if (output) {
    await mkdir(output, { recursive: true });
    await page.screenshot({ path: `${output}/saved-searches-desktop.png`, fullPage: true });
  }

  // 切换规则只替换右侧照片，原规则条件不混入下一次请求。
  await page.getByRole('button', { name: '展开或收起文件夹: 未分组' }).click();
  await page.getByRole('link', { name: '高感光度照片', exact: true }).click();
  await expect(app.timeline.thumbnail(assets[80])).toBeVisible();
  await expect(app.timeline.thumbnail(assets[0])).toHaveCount(0);
  expect(api.searchAssets).toHaveBeenCalledWith({
    body: expect.objectContaining({ filter: expect.objectContaining({ iso: { gte: 1600 } }) }),
  });
  await page.getByTestId('album-directory').getByRole('link', { name: '旅行中收藏的照片', exact: true }).click();
  await expect(app.timeline.thumbnail(assets[0])).toBeVisible();
  await app.timeline.thumbnail(assets[0]).click();
  await app.viewer.waitForAsset(assets[0]);
  await page.goBack();
  await expect(page).toHaveURL(Route.savedSearches({ ruleId: firstId, folderId }));
  await expect(app.timeline.thumbnail(assets[0])).toBeVisible();

  await page.getByRole('button', { name: '编辑', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByText('城市 · Kyoto', { exact: true })).toBeVisible();
  if (output) await page.screenshot({ path: `${output}/saved-searches-editor.png`, fullPage: true });
  await dialog.getByRole('textbox').nth(0).fill('旅途精选');
  await dialog.getByRole('combobox', { name: '所属文件夹' }).selectOption('');
  await dialog.getByRole('button', { name: '保存', exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByTestId('album-directory').getByRole('link', { name: '旅途精选', exact: true })).toBeVisible();
  await page.reload();
  await expect(app.timeline.thumbnail(assets[0])).toBeVisible();
  await expect(page.locator('#search-chips')).toHaveCount(0);
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.getByRole('button', { name: '编辑', exact: true })).toBeVisible();
  await expect
    .poll(async () => app.timeline.thumbnail(assets[0]).evaluate((element) => element.getBoundingClientRect().height))
    .toBeLessThanOrEqual(100.5);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  if (output) await page.screenshot({ path: `${output}/saved-searches-mobile.png`, fullPage: true });
});

/** 第一条规则响应迟到，也不能覆盖第二条规则的照片或混入结果集合。 */
test('keeps the selected rules photos when the previous request is cancelled', async ({
  page,
  context,
  api,
  data,
  app,
}) => {
  const firstId = '11111111-1111-4111-8111-111111111111';
  const secondId = '22222222-2222-4222-8222-222222222222';
  const first = factory.asset({ ownerId: data.user.id });
  const second = factory.asset({ ownerId: data.user.id });
  data.addAssets([first, second]);
  const catalog: SearchPresetCatalog = {
    folders: [],
    presets: [
      { id: firstId, name: 'Slow rule', conditions: { city: 'Kyoto' } },
      { id: secondId, name: 'Current rule', conditions: { city: 'Osaka' } },
    ],
  };
  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  api.on({
    searchAssets: async ({ body }) => {
      if (body.city === 'Kyoto') await gate;
      const result = data.searchAssets({});
      const items = [body.city === 'Kyoto' ? first : second];
      return { json: { ...result, assets: { ...result.assets, items, count: 1, total: 1 } } };
    },
  });
  await context.route('**/api/fork/search-presets/catalog', (route) => route.fulfill({ json: catalog }));
  try {
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto(Route.savedSearches({ ruleId: firstId }));
    await expect.poll(() => api.searchAssets.calls.length).toBe(1);
    const cancelled = page.waitForEvent(
      'requestfailed',
      (request) => request.url().includes('/api/search/metadata') && request.postDataJSON()?.city === 'Kyoto',
    );
    await page.getByRole('link', { name: 'Current rule', exact: true }).click();
    await expect(app.timeline.thumbnail(second)).toBeVisible();
    await cancelled;
    release();
    await page.evaluate(
      () => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))),
    );
    await expect(app.timeline.thumbnail(first)).toHaveCount(0);
    await expect(app.timeline.thumbnail(second)).toBeVisible();
    expect(api.searchAssets).toHaveBeenCalledWith({ body: expect.objectContaining({ city: 'Osaka' }) });
    expect(api.searchAssets).toHaveBeenCalledWith({ body: expect.objectContaining({ city: 'Kyoto' }) });
  } finally {
    release();
  }
});

/** 在真实浏览器拖动规则，验证组内顺序、空组、移回未分组、刷新及保存失败时不显示假成功。 */
test('drags rules between ordered positions and folders without changing conditions', async ({
  page,
  context,
  logger,
}) => {
  const first = '11111111-1111-4111-8111-111111111111';
  const second = '22222222-2222-4222-8222-222222222222';
  const third = '33333333-3333-4333-8333-333333333333';
  const folderA = '44444444-4444-4444-8444-444444444444';
  const folderB = '55555555-5555-4555-8555-555555555555';
  const catalog: SearchPresetCatalog = {
    folders: [
      { id: folderA, name: '测试相机' },
      { id: folderB, name: '空文件夹' },
    ],
    presets: [first, second, third].map((id, index) => ({
      id,
      name: `拖拽规则${index + 1}`,
      folderId: folderA,
      conditions: { model: `Synthetic camera ${index}` },
    })),
  };
  const original = structuredClone(catalog.presets);
  const moves: Array<{ id: string; folderId: string | null; beforeId: string | null }> = [];
  let fail = false;
  await context.route('**/api/fork/search-presets/**', async (route) => {
    if (route.request().method() === 'GET') return route.fulfill({ json: catalog });
    expect(route.request().method()).toBe('PATCH');
    const id = new URL(route.request().url()).pathname.split('/').at(-2)!;
    const body = route.request().postDataJSON();
    expect(Object.keys(body).sort()).toEqual(['beforeId', 'folderId']);
    moves.push({ id, ...body });
    if (fail) return route.fulfill({ status: 500, json: { message: 'Synthetic save failure' } });
    const rule = catalog.presets.find((rule) => rule.id === id)!;
    catalog.presets = catalog.presets.filter((rule) => rule.id !== id);
    rule.folderId = body.folderId;
    const index =
      body.beforeId === null ? catalog.presets.length : catalog.presets.findIndex((rule) => rule.id === body.beforeId);
    catalog.presets.splice(index, 0, rule);
    await route.fulfill({ status: 204 });
  });
  await page.setViewportSize({ width: 1440, height: 960 });
  await page.goto(Route.photos());
  await page.getByRole('button', { name: '展开或收起相册分组', exact: true }).click();
  await page.getByRole('button', { name: '展开或收起文件夹: 测试相机', exact: true }).click();
  const tree = page.locator('#saved-search-rule-tree');
  const links = tree.locator('a[href*="ruleId="]');
  const one = tree.getByRole('link', { name: '拖拽规则1', exact: true });
  const two = tree.getByRole('link', { name: '拖拽规则2', exact: true });
  const three = tree.getByRole('link', { name: '拖拽规则3', exact: true });
  await three.dragTo(one, { targetPosition: { x: 20, y: 3 } });
  await expect(links).toHaveText(['拖拽规则3', '拖拽规则1', '拖拽规则2']);
  expect(moves.at(-1)).toEqual({ id: third, folderId: folderA, beforeId: first });
  await one.dragTo(page.getByRole('link', { name: '空文件夹', exact: true }));
  await expect(one).toHaveCount(0);
  await page.getByRole('button', { name: '展开或收起文件夹: 空文件夹', exact: true }).click();
  await expect(one).toBeVisible();
  expect(moves.at(-1)).toEqual({ id: first, folderId: folderB, beforeId: null });
  // “未分组”仅在拖动期间出现，需要先启动鼠标拖动再定位落点。
  await one.hover();
  await page.mouse.down();
  await page.mouse.move(100, 350, { steps: 8 });
  await tree.getByRole('button', { name: '未分组', exact: true }).hover();
  await page.mouse.up();
  await expect.poll(() => catalog.presets.find((rule) => rule.id === first)?.folderId).toBeNull();
  await expect(one).toBeVisible();
  await page.reload();
  await page.getByRole('button', { name: '展开或收起相册分组', exact: true }).click();
  await page.getByRole('button', { name: '展开或收起文件夹: 测试相机', exact: true }).click();
  await page.getByRole('button', { name: '展开或收起文件夹: 未分组' }).click();
  await expect(one).toBeVisible();
  await expect(links).toHaveText(['拖拽规则3', '拖拽规则2', '拖拽规则1']);
  fail = true;
  await two.dragTo(three, { targetPosition: { x: 20, y: 3 } });
  await expect(tree).toHaveAttribute('aria-busy', 'false');
  await expect(links).toHaveText(['拖拽规则3', '拖拽规则2', '拖拽规则1']);
  for (const rule of catalog.presets)
    expect(rule.conditions).toEqual(original.find((item) => item.id === rule.id)?.conditions);
  await expect(page).toHaveURL(Route.photos());
  expect(logger.error).toHaveBeenCalledWith(/500/);
});

test('edits sidebar rules and renames folders in place without navigating', async ({ page, context }) => {
  const folderId = '44444444-4444-4444-8444-444444444444';
  const id = '11111111-1111-4111-8111-111111111111';
  const folder = { id: folderId, name: '旅行' };
  const preset = { id, folderId, name: '城市照片', conditions: { city: 'Kyoto', isFavorite: true } };
  let writes = 0;
  await context.route('**/api/fork/search-presets/**', async (route) => {
    const request = route.request();
    if (request.method() === 'GET') {
      await route.fulfill({ json: { folders: [folder], presets: [preset] } });
      return;
    }
    expect(request.method()).toBe('PATCH');
    writes++;
    if (request.url().endsWith('/folders/' + folderId)) {
      expect(request.postDataJSON()).toEqual({ name: '假期' });
      folder.name = '假期';
      await route.fulfill({ status: 204 });
      return;
    }
    expect(request.url()).toMatch(new RegExp('/' + id + '$'));
    const body = request.postDataJSON();
    Object.assign(preset, { name: body.name, conditions: body.conditions, folderId: body.folderId });
    await route.fulfill({ json: preset });
  });
  await page.setViewportSize({ width: 1440, height: 960 });
  await page.goto(Route.photos());
  const tree = page.locator('#saved-search-rule-tree');
  if (!(await tree.isVisible())) await page.getByRole('button', { name: '展开或收起相册分组' }).click();
  await tree.getByRole('link', { name: '旅行', exact: true }).click({ button: 'right' });
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('textbox')).toHaveValue('旅行');
  await dialog.getByRole('textbox').fill('假期');
  await dialog.getByRole('button', { name: '保存', exact: true }).click();
  await tree.getByRole('button', { name: '展开或收起文件夹: 假期' }).click();
  const link = tree.getByRole('link', { name: '城市照片' });
  await link.click({ button: 'right' });
  await dialog.getByRole('button', { name: '编辑: 城市 · Kyoto' }).click();
  const value = dialog.getByRole('textbox', { name: '条件值' });
  await expect(value).toHaveValue('Kyoto');
  await value.fill('Osaka');
  await dialog.getByRole('button', { name: '完成', exact: true }).click();
  await expect(dialog.getByText('城市 · Osaka', { exact: true })).toBeVisible();
  await dialog.getByRole('button', { name: '保存', exact: true }).click();
  await expect(dialog).toHaveCount(0);
  expect(preset).toEqual({ id, folderId, name: '城市照片', conditions: { city: 'Osaka', isFavorite: true } });
  await link.click({ button: 'right' });
  await dialog.getByRole('button', { name: '编辑: 城市 · Osaka' }).click();
  await value.fill('Tokyo');
  await page.keyboard.press('Escape');
  await expect(dialog).toHaveCount(0);
  expect(writes).toBe(2);
  await expect(page).toHaveURL(Route.photos());
});

test('searches one nested directory across sidebar and album page', async ({ page, context, data }, info) => {
  await page.setViewportSize({ width: 1440, height: 1050 });
  const folder = { id: crypto.randomUUID(), name: 'Nintendo Switch 游戏截图合集' };
  const travel = { id: crypto.randomUUID(), name: '旅行' };
  const asset = factory.asset({ ownerId: data.user.id });
  data.addAssets(asset);
  data.addAlbums([
    factory.album({ albumName: '山谷清晨', customGroupName: '雪山', description: '霞光' }),
    factory.album({ albumName: '旅程存档', customGroupName: folder.name }),
    factory.album({ albumName: '日常记录', customGroupName: null }),
  ]);
  await context.route('**/api/fork/album-categories', (r) =>
    r.fulfill({ json: { categories: [travel], groups: [{ groupName: '雪山', categoryId: travel.id }] } }),
  );
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({
      json: {
        folders: [folder],
        presets: [
          {
            id: crypto.randomUUID(),
            name: '游戏精选',
            folderId: folder.id,
            coverAssetId: asset.id,
            conditions: { isFavorite: true },
          },
        ],
      },
    }),
  );
  await page.goto(Route.albums());
  const tree = page.locator('#saved-search-rule-tree');
  if (!(await tree.isVisible())) await page.getByRole('button', { name: '展开或收起相册分组' }).click();
  const search = tree.getByRole('searchbox');
  await expect(tree.getByRole('link', { name: '旅行', exact: true })).toHaveAttribute(
    'href',
    Route.albumCategory(travel.id),
  );
  await expect(tree.getByRole('link', { name: '未分组', exact: true })).toBeVisible();
  await tree.getByRole('button', { name: '展开或收起文件夹: ' + folder.name }).click();
  await expect(tree.getByRole('link', { name: '旅程存档' })).toBeVisible();
  await expect(tree.getByRole('link', { name: '游戏精选' })).toBeVisible();
  await expect(tree.getByRole('link', { name: folder.name })).toHaveCount(1);
  await expect(tree.getByRole('link', { name: folder.name }).locator('span').last()).toHaveCSS('white-space', 'normal');
  await page.getByTestId('sidebar-parent').screenshot({ path: info.outputPath('sidebar.png') });
  await page.getByRole('navigation', { name: '相册分区' }).getByRole('button', { name: '旅行', exact: true }).click();
  await search.fill('霞光');
  const main = page.getByPlaceholder('搜索相簿、描述或分组');
  await expect(main).toHaveValue('霞光');
  await expect(tree.getByRole('link', { name: '山谷清晨' })).toBeVisible();
  await expect(page.getByTestId('album-card')).toHaveCount(1);
  await expect(tree.getByRole('link', { name: folder.name })).toHaveCount(0);
  await page
    .getByRole('navigation', { name: '相册分区' })
    .getByRole('button', { name: '默认分区', exact: true })
    .click();
  await main.fill('游戏精选');
  await expect(search).toHaveValue('游戏精选');
  await expect(tree.getByRole('link', { name: '游戏精选' })).toBeVisible();
  await expect(tree.getByRole('link', { name: '旅程存档' })).toHaveCount(0);
  await expect(page.getByTestId('smart-album-card')).toHaveCount(1);
  await search.clear();
  await expect(tree.getByRole('link', { name: '旅程存档' })).toBeVisible();
});

test('smart albums combine saved conditions with per-album browse filters', async ({ page, api, context, data }) => {
  const id = crypto.randomUUID();
  const preset = { id, name: '相机', folderId: null, conditions: { city: 'Kyoto' } };
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  const requests: unknown[] = [];
  api.on({
    searchAssets: ({ body }) => {
      requests.push(body);
      return { json: data.searchAssets({}) };
    },
  });
  await page.goto(Route.savedSearches({ ruleId: id }));
  const bar = page.getByRole('region', { name: '相簿内筛选' });
  const favorites = bar.getByRole('button', { name: '我收藏的' });
  await expect(favorites).toBeVisible();
  await expect(bar.getByText(/点赞/)).toHaveCount(0);
  await favorites.click();
  await bar.getByRole('button', { name: '视频', exact: true }).click();
  const verify = async () =>
    expect
      .poll(() => requests.at(-1))
      .toMatchObject({ city: 'Kyoto', forkAlbumBrowse: { favorites: true, media: 'VIDEO', ratings: '5,4,3,0' } });
  await verify();
  const order = bar.getByRole('combobox');
  await order.selectOption('oldest');
  await expect.poll(() => requests.at(-1)).toMatchObject({ forkAlbumBrowse: { order: 'oldest' } });
  await order.selectOption('random');
  await expect
    .poll(() => requests.at(-1))
    .toMatchObject({ forkAlbumBrowse: { order: 'random', shuffleSeed: expect.any(Number) } });
  await page.reload();
  await expect(order).toHaveValue('random');
  await expect(favorites).toHaveAttribute('aria-pressed', 'true');
  await verify();
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(favorites).toBeInViewport();
  await favorites.click();
  await expect
    .poll(() => requests.at(-1))
    .toMatchObject({ city: 'Kyoto', forkAlbumBrowse: { favorites: false, media: 'VIDEO' } });
});

for (const [mediaCategory, flag] of [
  ['iphone-screenshot', 'forkIphoneScreenshot'],
  ['ipad-screenshot', 'forkIpadScreenshot'],
] as const) {
  test(`opens ${mediaCategory} with all ratings and retains its device filter`, async ({
    page,
    api,
    context,
    data,
  }) => {
    const id = crypto.randomUUID();
    const preset = {
      id,
      name: mediaCategory,
      folderId: null,
      conditions: { mediaCategory, mediaType: MediaType.Image },
    };
    await context.route('**/api/fork/search-presets/catalog', (r) =>
      r.fulfill({ json: { folders: [], presets: [preset] } }),
    );
    const requests: unknown[] = [];
    api.on({
      searchAssets: ({ body }) => {
        requests.push(body);
        return { json: data.searchAssets({}) };
      },
    });
    await page.goto(Route.savedSearches({ ruleId: id }));
    const filter = { type: { eq: 'IMAGE' }, [flag]: { eq: true } };
    await expect.poll(() => requests.at(-1)).toMatchObject({ filter });
    expect(requests.at(-1)).not.toHaveProperty('forkAlbumBrowse.ratings');
    await page.getByRole('region', { name: '相簿内筛选' }).getByRole('button', { name: '我收藏的' }).click();
    await expect.poll(() => requests.at(-1)).toMatchObject({ filter, forkAlbumBrowse: { favorites: true } });
  });
}

test('edits and re-adds the screenshot dimensions without losing other conditions', async ({
  page,
  context,
  api,
  data,
}) => {
  const id = crypto.randomUUID();
  const preset = {
    id,
    name: 'iPad截图',
    folderId: null,
    conditions: { mediaType: MediaType.Image, mediaCategory: 'ipad-screenshot', isFavorite: true },
  };
  let saved;
  await context.route('**/api/fork/search-presets/**', async (route) => {
    if (route.request().method() === 'GET') return route.fulfill({ json: { folders: [], presets: [preset] } });
    saved = route.request().postDataJSON();
    await route.fulfill({ json: { ...preset, ...saved } });
  });
  api.on({ searchAssets: () => ({ json: data.searchAssets({}) }) });
  await page.goto(Route.savedSearches({ ruleId: id }));
  await page.getByRole('button', { name: '编辑', exact: true }).click();
  const dialog = page.getByRole('dialog');
  const field = dialog.getByRole('combobox', { name: '筛选条件' });
  await dialog.getByRole('button', { name: /编辑: 像素尺寸/ }).click();
  await expect(field).toHaveValue('pixelSizes');
  const widths = dialog.getByRole('textbox', { name: '宽度' });
  const heights = dialog.getByRole('textbox', { name: '高度' });
  await expect(widths).toHaveCount(10);
  await expect(widths.first()).toHaveValue('768');
  await expect(heights.first()).toHaveValue('1024');
  await widths.first().fill('888');
  await dialog.getByRole('button', { name: '完成', exact: true }).click();
  await expect(dialog.getByText(/像素尺寸 · 888 × 1024/)).toBeVisible();
  await dialog.getByRole('button', { name: /移除条件: 像素尺寸/ }).click();
  await field.selectOption('pixelSizes');
  await widths.first().fill('1234');
  await heights.first().fill('2345');
  await dialog.getByRole('checkbox', { name: '横竖互换' }).check();
  await dialog.getByRole('button', { name: '添加条件' }).click();
  await dialog.getByRole('button', { name: '保存', exact: true }).click();
  await expect(dialog).toHaveCount(0);
  expect(saved).toMatchObject({
    conditions: { mediaType: MediaType.Image, pixelSizes: ['1234x2345:rotate'], isFavorite: true },
  });
  expect(saved).not.toHaveProperty('conditions.mediaCategory');
});

test('random smart album reads only the current server page until scrolling', async ({
  page,
  context,
  data,
  api,
  app,
}) => {
  const id = crypto.randomUUID();
  const preset = { id, name: '风景', folderId: null, conditions: { query: { type: 'smart', value: 'landscape' } } };
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  const photos = Array.from({ length: 137 }, () => factory.asset({ ownerId: data.user.id, width: 600, height: 400 }));
  data.addAssets(photos);
  const cursors: string[] = [];
  const seeds = new Set<number>();
  await context.route('**/api/fork/search/unified', (r) => {
    if (r.request().method() === 'DELETE') return r.fulfill({ status: 204 });
    const { unifiedCursor: cursor, forkAlbumBrowse: browse, size } = r.request().postDataJSON();
    const random = browse?.order === 'random';
    if (random) {
      expect(size).toBe(60);
      seeds.add(browse.shuffleSeed);
      cursors.push(cursor ?? 'first');
    }
    const start = cursor === 'two' ? 60 : cursor === 'three' ? 120 : 0;
    return r.fulfill({
      json: {
        albums: { items: [] },
        assets: {
          items: random ? photos.slice(start, start + 60) : [],
          nextCursor: random && start < 120 ? (start ? 'three' : 'two') : null,
        },
        phase: 'semantic',
        semanticStatus: 'ready',
      },
    });
  });
  await page.goto(Route.savedSearches({ ruleId: id }));
  await page.getByRole('region', { name: '相簿内筛选' }).getByRole('combobox').selectOption('random');
  await expect(app.timeline.thumbnail(photos[0])).toBeInViewport();
  expect(cursors).toEqual(['first']);
  for (const count of [2, 3]) {
    await expect
      .poll(async () => {
        await page.locator('#search-content').evaluate((el) => {
          const grid = el.closest('.immich-scrollbar')!;
          grid.scrollTop = grid.scrollHeight;
        });
        return cursors.length;
      })
      .toBe(count);
  }
  expect(cursors).toEqual(['first', 'two', 'three']);
  expect(seeds.size).toBe(1);
  expect(api.searchAssets.calls).toHaveLength(0);
});

test('structured image smart album uses the unified server shuffle', async ({ page, context, api, data, app }) => {
  const id = crypto.randomUUID();
  const queryAssetId = crypto.randomUUID();
  data.userConfig.machineLearning.enabled = true;
  data.userConfig.machineLearning.clip.enabled = true;
  const conditions = { queryAssetId, exifConditions: [{ field: 'iso', operator: 'gte', value: 1600 }] };
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [{ id, name: '高感', folderId: null, conditions }] } }),
  );
  const photos = [factory.asset({ ownerId: data.user.id }), factory.asset({ ownerId: data.user.id })];
  data.addAssets(photos);
  const cursors: string[] = [];
  await context.route('**/api/fork/search/unified', (r) => {
    if (r.request().method() === 'DELETE') return r.fulfill({ status: 204 });
    const body = r.request().postDataJSON();
    expect(body).toMatchObject({
      queryAssetId,
      filter: { iso: { gte: 1600 } },
      size: 60,
      forkAlbumBrowse: { order: 'random' },
    });
    cursors.push(body.unifiedCursor ?? 'start');
    return r.fulfill({
      json: {
        albums: { items: [] },
        phase: 'semantic',
        semanticStatus: body.unifiedCursor ? 'ready' : 'pending',
        assets: { items: body.unifiedCursor ? photos : [], nextCursor: body.unifiedCursor ? null : 'pending' },
      },
    });
  });
  api.on({ searchSmart: () => ({ json: data.searchAssets({}) }) });
  await page.goto(Route.savedSearches({ ruleId: id }));
  await page.getByRole('region', { name: '相簿内筛选' }).getByRole('combobox').selectOption('random');
  await expect.poll(() => cursors).toEqual(['start', 'pending']);
  expect(api.searchSmart).toHaveBeenCalled();
  expect(api.searchAssets.calls).toHaveLength(0);
  await expect(app.timeline.thumbnail(photos[0])).toBeVisible();
  await expect(app.timeline.thumbnail(photos[1])).toBeVisible();
});

test('saves a continuous travel interval and GPS circle', async ({ page, context, api, data }) => {
  const id = crypto.randomUUID();
  const preset = { id, name: '景区', folderId: null, conditions: { takenAfter: '2026-10-07T06:30:00+08:00' } };
  let saved;
  await context.route('**/api/fork/search-presets/**', async (route) => {
    if (route.request().method() === 'GET') return route.fulfill({ json: { folders: [], presets: [preset] } });
    saved = route.request().postDataJSON();
    await route.fulfill({ json: { ...preset, ...saved } });
  });
  api.on({ searchAssets: () => ({ json: data.searchAssets({}) }) });
  await page.goto(Route.savedSearches({ ruleId: id }));
  await page.getByRole('button', { name: '编辑', exact: true }).click();
  const dialog = page.getByRole('dialog');
  const field = dialog.getByRole('combobox', { name: '筛选条件' });
  await dialog.getByRole('button', { name: /编辑: .*06:30:00/ }).click();
  await expect(dialog.locator('input[type=time]')).toHaveValue('06:30:00');
  await dialog.getByRole('button', { name: '完成', exact: true }).click();
  await field.selectOption('takenBefore');
  await dialog.locator('input[type=date]').fill('2026-10-07');
  await dialog.locator('input[type=time]').fill('10:20:35');
  await dialog.getByRole('button', { name: '添加条件' }).click();
  await field.selectOption('geo');
  const fields = dialog.getByRole('spinbutton');
  for (const [i, v] of ['30.1', '118.2', '5000'].entries()) await fields.nth(i).fill(v);
  await dialog.getByRole('button', { name: '添加条件' }).click();
  await dialog.getByRole('button', { name: '保存', exact: true }).click();
  await expect(dialog).toHaveCount(0);
  expect(saved).toMatchObject({
    conditions: {
      takenAfter: '2026-10-07T06:30:00+08:00',
      takenBefore: '2026-10-07T10:20:35+00:00',
      geo: [30.1, 118.2, 5000],
    },
  });
});

test('opens membership settings for a smart album and reuses the linked album', async ({
  page,
  context,
  api,
  data,
}) => {
  const id = crypto.randomUUID();
  const album = factory.album({ albumName: '景区' });
  data.addAlbums(album);
  let calls = 0;
  await context.route('**/api/fork/search-presets/**', async (route) => {
    if (
      route.request().method() === 'POST' &&
      route
        .request()
        .url()
        .endsWith('/' + id + '/share')
    ) {
      calls++;
      return route.fulfill({ json: { albumId: album.id } });
    }
    return route.fulfill({
      json: {
        folders: [],
        presets: [
          { id, name: '景区', conditions: { geo: [30, 118, 500] }, sharedAlbumId: calls ? album.id : undefined },
        ],
      },
    });
  });
  api.on({ searchAssets: () => ({ json: data.searchAssets({}) }) });
  await page.goto(Route.savedSearches({ ruleId: id }));
  await page
    .getByRole('button', { name: '分享', exact: true })
    .or(page.getByRole('button', { name: '共享', exact: true }))
    .first()
    .click();
  await expect(page.getByRole('dialog').getByText(/仅共享本人时间线/)).toBeVisible();
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: '管理共享', exact: true }).click();
  await expect(page.getByRole('dialog').getByText(/仅共享本人时间线/)).toBeVisible();
  expect(calls).toBe(1);
});

test('sharing replaces linked albums with active smart rules and keeps incoming albums', async ({
  page,
  context,
  data,
}) => {
  await page.setViewportSize({ width: 1440, height: 960 });
  const id = crypto.randomUUID();
  const mirror = factory.album({ albumName: '旧入口', shared: true });
  const incoming = factory.album({ albumName: '好友分享', shared: true });
  const privateAlbum = factory.album({ albumName: '已取消共享', shared: false });
  data.addAlbums([mirror, incoming, privateAlbum]);
  await context.route('**/api/partners*', (r) => r.fulfill({ json: [] }));
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({
      json: {
        folders: [],
        presets: [
          { id, name: '旅行精选', conditions: { isFavorite: true }, sharedAlbumId: mirror.id },
          {
            id: crypto.randomUUID(),
            name: '私人精选',
            conditions: { isFavorite: true },
            sharedAlbumId: privateAlbum.id,
          },
        ],
      },
    }),
  );
  await page.goto(Route.sharing());
  const smart = page.getByTestId('smart-album-card');
  await expect(smart).toHaveCount(1);
  await expect(smart).toContainText('旅行精选');
  await expect(page.getByTestId('album-card')).toHaveCount(1);
  await expect(page.getByTestId('album-card')).toContainText('好友分享');
  await smart.getByRole('link').first().click();
  await expect(page).toHaveURL(new RegExp(id));

  await page.evaluate(() => {
    localStorage.setItem(
      'album-view-settings',
      JSON.stringify({
        view: 'Cover',
        filter: 'Shared',
        groupBy: 'None',
        sortBy: 'Title',
        sortOrder: 'asc',
        collapsedGroups: {},
      }),
    );
  });
  await page.goto(Route.albums());
  await expect(smart).toHaveCount(1);
  await expect(smart).toContainText('旅行精选');
  await expect(page.getByTestId('album-card')).toHaveCount(1);
  await expect(page.getByTestId('album-card')).toContainText('好友分享');
  const sidebar = page.getByTestId('album-directory');
  if (!(await sidebar.isVisible())) await page.getByRole('button', { name: '展开或收起相册分组' }).click();
  const link = sidebar.getByRole('link', { name: '旅行精选', exact: true });
  if (!(await link.isVisible())) await sidebar.getByRole('button', { name: '展开或收起文件夹: 未分组' }).click();
  await expect(link).toHaveAttribute('href', new RegExp(id));
  await expect(sidebar.getByText(/旧入口|私人精选/)).toHaveCount(0);
});

test('pairs capture intervals with GPS circles and directories across OR groups', async ({
  page,
  context,
  api,
  data,
}) => {
  await page.setViewportSize({ width: 1280, height: 960 });
  const id = crypto.randomUUID();
  const first = {
    takenAfter: '2026-01-01',
    takenBefore: '2026-01-01',
    geo: [30, 118, 500],
    directory: { path: '/a', recursive: false },
  };
  const preset = { id, name: '两次旅行', folderId: null, conditions: first };
  let saved;
  await context.route('**/api/fork/search-presets/**', async (route) => {
    if (route.request().method() === 'GET') return route.fulfill({ json: { folders: [], presets: [preset] } });
    saved = route.request().postDataJSON();
    Object.assign(preset, saved);
    await route.fulfill({ json: preset });
  });
  api.on({ searchAssets: () => ({ json: data.searchAssets({}) }) });
  await page.goto(Route.savedSearches({ ruleId: id }));
  const edit = page.getByRole('button', { name: '编辑', exact: true });
  await edit.click();
  const d = page.getByRole('dialog');
  await d.getByRole('button', { name: '添加「或」条件组' }).click();
  await d.getByRole('button', { name: '保存', exact: true }).click();
  await expect(d.getByRole('alert')).toBeVisible();
  const select = d.locator('#search-rule-field');
  const add = d.getByRole('button', { name: '添加条件' });
  for (const field of ['takenAfter', 'takenBefore']) {
    await select.selectOption(field);
    await d.locator('input[type=date]').fill('2026-02-01');
    await d.locator('input[type=time]').fill(field === 'takenAfter' ? '10:30:23' : '11:45:09');
    await add.click();
  }
  await select.selectOption('geo');
  for (const [i, v] of ['31', '119', '800'].entries()) await d.getByRole('spinbutton').nth(i).fill(v);
  await add.click();
  await select.selectOption('directory');
  await d.locator('form input[type=text]').fill('/b');
  await add.click();
  await d.getByRole('button', { name: '公共条件', exact: true }).click();
  await select.selectOption('isFavorite');
  await add.click();
  await d.getByRole('button', { name: '保存', exact: true }).click();
  await expect(d).toHaveCount(0);
  expect(saved).toMatchObject({
    conditions: {
      isFavorite: true,
      anyOf: [
        first,
        {
          takenAfter: '2026-02-01T10:30:23+00:00',
          takenBefore: '2026-02-01T11:45:09+00:00',
          geo: [31, 119, 800],
          directory: { path: '/b', recursive: true },
        },
      ],
    },
  });
  await edit.click();
  await d.getByRole('button', { name: '条件组 2', exact: true }).click();
  await expect(d.getByRole('button', { name: /编辑: .*11:45:09/ })).toBeVisible();
  await d.getByRole('button', { name: '删除当前组' }).click();
  await expect(d.getByRole('button', { name: '条件组 2', exact: true })).toHaveCount(0);
});

test('pins a smart cover from the card and replaces it only when it leaves the saved rule', async ({
  page,
  context,
  api,
  data,
  app,
}) => {
  const id = '11111111-1111-4111-8111-111111111111';
  const first = factory.asset({ ownerId: data.user.id });
  const second = factory.asset({ ownerId: data.user.id });
  data.addAssets([first, second]);
  let members = [first, second];
  const writes: (string | null)[] = [];
  const preset = { id, name: '封面检查', conditions: { city: 'Kyoto' }, coverAssetId: first.id as string | null };
  await context.route('**/api/fork/search-presets/catalog', (route) =>
    route.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  await context.route('**/api/fork/search-presets/*/cover', (route) => {
    expect(route.request().method()).toBe('PATCH');
    preset.coverAssetId = route.request().postDataJSON().assetId;
    writes.push(preset.coverAssetId);
    return route.fulfill({ status: 204 });
  });
  let checks = 0;
  let draws = 0;
  api.on({
    searchAssets: ({ body }) => {
      const result = data.searchAssets({});
      if (body.size === 1) {
        expect(body.city).toBe('Kyoto');
        if (body.id) checks++;
        else {
          expect(body).toMatchObject({ forkAlbumBrowse: { order: 'random', shuffleSeed: expect.any(Number) } });
          draws++;
        }
      }
      const items = members.filter((a) => !body.id || a.id === body.id).slice(0, body.size);
      return { json: { ...result, assets: { ...result.assets, items, total: items.length, count: items.length } } };
    },
  });
  await page.addInitScript(() => {
    if (location.protocol.startsWith('http')) localStorage.removeItem('album-view-settings');
  });
  await page.goto(Route.albums());
  const card = page.getByTestId('smart-album-card');
  await expect.poll(() => checks).toBeGreaterThan(0);
  expect(writes).toEqual([]);
  await card.getByRole('link').click({ button: 'right' });
  await page.getByText('选择封面', { exact: true }).click();
  await expect(page.getByText(/点击一张匹配的照片/)).toBeVisible();
  await app.timeline.thumbnail(second).click();
  await expect.poll(() => writes).toEqual([second.id]);
  await expect(page.getByText(/点击一张匹配的照片/)).toHaveCount(0);
  const before = checks;
  await page.goto(Route.albums());
  await expect.poll(() => checks).toBeGreaterThan(before);
  expect(draws).toBe(0);
  members = [first];
  await page.reload();
  await expect.poll(() => writes).toEqual([second.id, first.id]);
  expect(draws).toBe(1);
  members = [];
  await page.reload();
  await expect.poll(() => writes).toEqual([second.id, first.id, null]);
  await expect(card.getByRole('link')).toBeVisible();
});

test('keeps a newer cover from another window and never replaces one on a failed check', async ({
  page,
  context,
  logger,
  data,
}) => {
  const id = '44444444-4444-4444-8444-444444444444';
  const [first, second, third] = Array.from({ length: 3 }, () => factory.asset({ ownerId: data.user.id }));
  data.addAssets([first, second, third]);
  const preset = {
    id,
    name: '并发检查',
    conditions: { exifConditions: [{ field: 'iso', operator: 'gte', value: 1600 }] },
    coverAssetId: first.id,
  };
  let writes = 0;
  let failed = true;
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  await context.route('**/api/fork/search-presets/*/cover', (r) => {
    writes++;
    return r.fulfill({ status: 204 });
  });
  await context.route('**/api/search/metadata*', (r) => {
    const body = r.request().postDataJSON();
    if (failed) return r.fulfill({ status: 503 });
    const checked = body.filter.id?.eq;
    if (!checked) preset.coverAssetId = third.id;
    const items = checked === first.id ? [] : [checked ? third : second];
    const result = data.searchAssets({});
    return r.fulfill({ json: { ...result, assets: { ...result.assets, items } } });
  });
  await page.addInitScript(() => {
    if (location.protocol.startsWith('http')) localStorage.removeItem('album-view-settings');
  });
  await page.goto(Route.albums());
  const card = page.getByTestId('smart-album-card');
  await expect(card.getByRole('button', { name: '重试' })).toBeVisible();
  expect(logger.error).toHaveBeenCalledWith(/503/);
  expect(writes).toBe(0);
  failed = false;
  await card.getByRole('button', { name: '重试' }).click();
  await expect(card.locator('img')).toHaveAttribute('src', new RegExp(third.id));
  expect(writes).toBe(0);
});

test('saves the first random cover on the server and supports right click and single selection in a linked smart album', async ({
  page,
  app,
  context,
  data,
  api,
}, info) => {
  const id = '22222222-2222-4222-8222-222222222222';
  const [first, second] = Array.from({ length: 2 }, () => factory.asset({ ownerId: data.user.id }));
  data.addAssets([first, second]);
  const preset = {
    id,
    name: '乐园',
    sharedAlbumId: '55555555-5555-4555-8555-555555555555',
    conditions: { geo: [30, 118, 500], takenAfter: '2026-01-01', takenBefore: '2026-02-01' },
    coverAssetId: null as string | null,
  };
  const writes: string[] = [];
  let draws = 0;
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  await context.route('**/api/fork/search-presets/*/cover', (r) => {
    expect(r.request().url()).toContain('/' + id + '/cover');
    expect(r.request().method()).toBe('PATCH');
    const { assetId } = r.request().postDataJSON();
    writes.push(assetId);
    preset.coverAssetId = assetId;
    return r.fulfill({ status: 204 });
  });
  api.on({
    searchAssets: ({ body }) => {
      if (body.size === 1 && !body.filter?.id) draws++;
      const items = [first, second].filter((a) => !body.filter?.id || body.filter.id.eq === a.id).slice(0, body.size);
      const result = data.searchAssets({});
      return { json: { ...result, assets: { ...result.assets, items, total: items.length, count: items.length } } };
    },
  });
  await page.addInitScript(() => {
    if (location.protocol.startsWith('http')) localStorage.removeItem('album-view-settings');
  });
  await page.goto(Route.albums());
  await expect.poll(() => writes).toEqual([first.id]);
  const card = page.getByTestId('smart-album-card');
  await expect(card.locator('img')).toHaveAttribute('src', new RegExp(first.id));
  await page.reload();
  await expect(card.locator('img')).toHaveAttribute('src', new RegExp(first.id));
  expect(draws).toBe(1);
  await card.getByRole('link').click();
  await app.timeline.thumbnail(second).click({ button: 'right' });
  await expect(page.getByText('设为相册封面', { exact: true })).toBeVisible();
  await page.screenshot({ path: info.outputPath('menu.png'), animations: 'disabled' });
  await page.getByText('设为相册封面', { exact: true }).click();
  await expect.poll(() => writes).toEqual([first.id, second.id]);
  await app.timeline.select(first);
  const action = page.getByRole('button', { name: '设为相册封面', exact: true });
  await expect(action).toBeVisible();
  await action.click({ trial: true, timeout: 3000 });
  await page.getByText('封面已更新', { exact: true }).waitFor({ state: 'hidden', timeout: 9000 });
  await page.screenshot({ path: info.outputPath('selection.png'), animations: 'disabled' });
  await action.click({ timeout: 3000 });
  await expect.poll(() => writes).toEqual([first.id, second.id, first.id]);
  await expect(action).toHaveCount(0);
});
