import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AssetVisibility } from '@immich/sdk';

test.beforeEach(async ({ api, context }) => {
  await context.route('**/api/fork/search/collection', (r) =>
    r.fulfill({ json: { items: [], total: 0, hasNext: false } }),
  );
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders: [], presets: [] } }));
  const preset = { id: crypto.randomUUID(), name: 'Smart', conditions: { city: 'Kyoto' } };
  const timelineExclusions = [crypto.randomUUID(), 'smart:' + preset.id];
  await context.route('**/api/fork/search-presets', (r) => r.fulfill({ json: [preset] }));
  await context.route('**/api/fork/album-categories', (r) =>
    r.fulfill({
      json: { categories: [], groups: [], timelineExclusions },
    }),
  );
});

test('explore opens only curated snapshots, returns from the viewer and keeps personal albums separate', async ({
  page,
  context,
  data,
  app,
}) => {
  const photo = factory.asset({ ownerId: data.user.id });
  data.addAssets([photo]);
  const names = [
    '山川与雪山',
    '江河湖海',
    '城市夜色',
    '建筑与古迹',
    '花草植物',
    '动物与飞鸟',
    '人像照片',
    '美食与餐桌',
  ];
  const snapshots = names.map((albumName) =>
    factory.album({
      albumName,
      customGroupName: '内容主题',
      description: '2026-11-22 按画面主题自动归类。本次快照不会自动更新。',
      assetCount: 200,
      albumThumbnailAssetId: photo.id,
    }),
  );
  const personal = factory.album({ albumName: names[0], customGroupName: '内容主题' });
  data.addAlbums([...snapshots, personal]);
  const requests: string[][] = [];
  await context.route('**/api/fork/search/collection', (r) => {
    const body = r.request().postDataJSON();
    expect(body).not.toHaveProperty('forkExclusions');
    if (body.mode === 'coverIds')
      return r.fulfill({
        json: body.albumIds
          ? Object.fromEntries(snapshots.map((album) => [album.id, [photo.id]]))
          : { latest: [photo.id] },
      });
    requests.push(r.request().postDataJSON().albumIds);
    return r.fulfill({ json: { items: [photo], total: 1, hasNext: false } });
  });
  await page.goto(Route.explore());
  const main = page.getByRole('main');
  const cards = main.locator('a[href*="/explore/photos/"]');
  await expect(cards).toHaveCount(9);
  for (const name of ['人像照片', '山川与雪山']) {
    await expect(main.getByRole('link', { name, exact: true })).toHaveCount(1);
  }
  await expect(main.getByTestId('review-subjects')).toHaveCount(0);
  await expect(main.locator('a[href^="' + Route.photography() + '"]')).toHaveCount(0);
  await expect(main.getByText('composition_review.title', { exact: true })).toHaveCount(0);
  await expect(main.getByText('media_categories')).toHaveCount(0);
  await expect(main.getByText('resolution')).toHaveCount(0);
  expect(requests).toHaveLength(0);
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(cards.last()).toBeVisible();
  expect(await main.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
  await page.setViewportSize({ width: 1440, height: 960 });
  const hero = await cards.first().boundingBox();
  const tile = await cards.nth(1).boundingBox();
  expect(hero!.width).toBeGreaterThan(tile!.width * 1.9);
  expect(hero!.height).toBeGreaterThan(tile!.height * 1.9);
  await main.getByRole('link', { name: names[0], exact: true }).click();
  await app.viewer.waitForAsset(photo);
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(Route.explore(names[0]));
  const thumb = page.locator(`[data-thumbnail-focus-container][data-asset="${photo.id}"]`);
  await expect(thumb).toBeVisible();
  expect(requests).toEqual([[snapshots[0].id]]);
  await thumb.click();
  await app.viewer.waitForAsset(photo);
  await page.keyboard.press('Escape');
  await expect(thumb).toBeVisible();
  await main.getByRole('link', { name: 'explore', exact: true }).click();
  await expect(cards).toHaveCount(9);
  await page.setViewportSize({ width: 390, height: 844 });
  await main.getByRole('link', { name: names[0] + ' · view_all' }).click();
  await expect(thumb).toBeVisible();
  await expect(page).toHaveURL(Route.explore(names[0]));
  await page.setViewportSize({ width: 1440, height: 960 });
  await page.goto(Route.albums());
  await expect(main.getByRole('link', { name: names[0], exact: true })).toHaveAttribute(
    'href',
    Route.viewAlbum(personal),
  );
  await expect(main.getByRole('link', { name: names[1], exact: true })).toHaveCount(0);
});

test('empty accounts do not see placeholder themes', async ({ page }) => {
  await page.goto(Route.explore());
  await expect(page.getByRole('main').getByText('nothing_here_yet')).toBeVisible();
});

test('latest cover follows upload events and opens the latest batch in ingestion order', async ({
  page,
  context,
  data,
  api,
  app,
}) => {
  const photos = Array.from({ length: 200 }, () => factory.asset({ ownerId: data.user.id }));
  data.addAssets(photos);
  let cover = photos[1];
  const modes: string[] = [];
  await context.route('**/api/fork/search/collection', (r) => {
    const body = r.request().postDataJSON();
    expect(body).not.toHaveProperty('forkExclusions');
    const { mode, page } = body;
    expect(page).toBe(1);
    modes.push(mode);
    return r.fulfill({
      json: mode === 'coverIds' ? { latest: [cover.id] } : { items: photos, total: 200, hasNext: false },
    });
  });
  await page.goto(Route.explore());
  const link = page.getByRole('link', { name: 'explore_latest', exact: true });
  await expect(link.locator('img')).toHaveAttribute('src', new RegExp(cover.id));
  expect(modes).toEqual(['coverIds']);
  cover = photos[0];
  api.emit('on_upload_success', cover);
  await expect(link.locator('img')).toHaveAttribute('src', new RegExp(cover.id));
  await link.click();
  await app.viewer.waitForAsset(cover);
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(Route.explore('latest'));
  const first = page.locator('[data-thumbnail-focus-container]').first();
  await expect(first).toHaveAttribute('data-asset', cover.id);
  expect(modes.at(-1)).toBe('latestPhotos');
  await first.click();
  await app.viewer.waitForAsset(cover);
  await page.keyboard.press('Escape');
  await expect(first).toHaveAttribute('data-asset', cover.id);
  expect(modes.filter((mode) => mode === 'latestPhotos')).toHaveLength(1);
});

test('theme covers exhaust the pool, pause independently and only preload one image', async ({
  page,
  context,
  data,
}) => {
  const photos = Array.from({ length: 12 }, () => factory.asset({ ownerId: data.user.id }));
  data.addAssets(photos);
  const albums = ['城市夜色', '人像照片'].map((albumName) =>
    factory.album({
      albumName,
      customGroupName: '内容主题',
      description: '2026-11-22 按画面主题自动归类。本次快照不会自动更新。',
      albumThumbnailAssetId: photos[0].id,
      assetCount: 6,
    }),
  );
  data.addAlbums(albums);
  const pools = albums.map((_, index) => photos.slice(index * 6, index * 6 + 6).map((p) => p.id));
  const requests = new Set<string>();
  page.on('request', (request) => {
    for (const photo of photos) if (request.url().includes(photo.id)) requests.add(photo.id);
  });
  await context.route('**/api/fork/search/collection', (r) => {
    const body = r.request().postDataJSON();
    expect(body.mode).toBe('coverIds');
    return r.fulfill({
      json: body.albumIds ? Object.fromEntries(albums.map((album, i) => [album.id, pools[i]])) : { latest: [] },
    });
  });
  await page.clock.install();
  await page.goto(Route.explore());
  const cards = page.getByRole('main').locator('a[href*="/explore/photos/"]');
  const src = async (i: number) => cards.nth(i).locator('img').last().getAttribute('src');
  await expect(cards.locator('img')).toHaveCount(2);
  await expect.poll(() => requests.size).toBe(2);
  const initial = await src(0);
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await expect.poll(() => requests.size).toBe(4);
  await cards.first().hover();
  const seen = new Set([await src(1)]);
  for (let i = 1; i < 6; i++) {
    await page.clock.fastForward(14_500);
    await page.clock.fastForward(1000);
    await expect.poll(() => src(1).then((value) => !seen.has(value))).toBe(true);
    seen.add(await src(1));
    if (i < 5) await expect.poll(() => requests.size).toBe(4 + i);
  }
  expect(await src(0)).toBe(initial);
  for (const id of pools[1]) expect([...seen].some((url) => url?.includes(id))).toBe(true);
  await page.evaluate(() => {
    const motion = matchMedia('(prefers-reduced-motion: reduce)');
    document.body.dataset.motion = 'pending';
    motion.addEventListener('change', () => (document.body.dataset.motion = 'changed'), { once: true });
  });
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await expect(page.locator('body')).toHaveAttribute('data-motion', 'changed');
  const last = await src(1);
  await page.clock.fastForward(20_000);
  expect(await src(1)).toBe(last);
  const displayed = pools[1].find((id) => last?.includes(id));
  expect(displayed).toBeDefined();
  await expect(cards.nth(1)).toHaveAttribute('href', Route.explore(albums[1].albumName, displayed));
});

/** 列表尚未返回时即可打开封面。已滚出最新批次的照片归档后，不影响当前批次。 */
test('opens the cover before the grid resolves and safely archives a photo outside the batch', async ({
  page,
  context,
  data,
  api,
  app,
}) => {
  const cover = factory.asset({ ownerId: data.user.id });
  const other = factory.asset({ ownerId: data.user.id });
  data.addAssets([cover, other]);
  const grid = Promise.withResolvers<void>();
  await context.route('**/api/fork/search/collection', async (route) => {
    if (route.request().postDataJSON().mode === 'coverIds') {
      return route.fulfill({ json: { latest: [cover.id] } });
    }
    await grid.promise;
    return route.fulfill({ json: { items: [other], total: 1, hasNext: false } });
  });
  await page.goto(Route.explore());
  await page.getByRole('link', { name: 'explore_latest', exact: true }).click();
  try {
    await app.viewer.waitForAsset(cover);
  } finally {
    grid.resolve();
  }
  await expect(page.locator('#search-content')).toContainText('collection_count');
  await app.viewer.archive();
  expect(api.updateAsset).toHaveBeenCalledWith({
    params: { id: cover.id },
    body: { visibility: AssetVisibility.Archive },
  });
  await expect(page).toHaveURL(Route.explore('latest'));
  await expect(app.timeline.thumbnail(other)).toBeVisible();
});
