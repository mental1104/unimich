import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AssetVisibility } from '@immich/sdk';

test.beforeEach(async ({ api, context }) => {
  await context.route('**/api/fork/search/explore', (r) => r.fulfill({ json: { themes: {} } }));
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

test('explore opens dynamic themes, splits mountains from snow and keeps personal albums separate', async ({
  page,
  context,
  data,
  app,
}) => {
  const photo = factory.asset({ ownerId: data.user.id });
  data.addAssets([photo]);
  const names = {
    all: 'explore_all_photos',
    night: '城市夜色',
    portrait: '人像照片',
    mountains: '山川',
    snow: '雪山',
    water: '江河湖海',
    plants: '花草植物',
    animals: '动物与飞鸟',
    architecture: '建筑与古迹',
    food: '美食与餐桌',
  };
  const personal = factory.album({ albumName: names.snow, customGroupName: '内容主题' });
  const legacy = factory.album({
    albumName: '山川与雪山',
    customGroupName: '内容主题',
    description: '2026-11-22 按画面主题自动归类。本次快照不会自动更新。',
    assetCount: 200,
    albumThumbnailAssetId: photo.id,
  });
  data.addAlbums([legacy, personal]);
  const requests: { theme: string; anchor?: string; seed: number }[] = [];
  await context.route('**/api/fork/search/explore', (r) => {
    const body = r.request().postDataJSON();
    expect(body).not.toHaveProperty('forkExclusions');
    expect(body).not.toHaveProperty('albumIds');
    expect(body.seed).toEqual(expect.any(Number));
    if (body.mode === 'covers') {
      const themes = Object.fromEntries(Object.keys(names).map((key) => [key, { total: 1, ids: [photo.id] }]));
      return r.fulfill({ json: { themes } });
    }
    expect(body.mode).toBe('page');
    requests.push(body);
    return r.fulfill({ json: { items: [photo], total: 1, hasNext: false } });
  });
  await page.goto(Route.explore());
  const main = page.getByRole('main');
  const cards = main.locator('a[href*="/explore/photos/"]');
  await expect(cards).toHaveCount(10);
  for (const name of Object.values(names)) {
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
  await main.getByRole('link', { name: names.snow, exact: true }).click();
  await app.viewer.waitForAsset(photo);
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(Route.explore(names.snow));
  const thumb = page.locator(`[data-thumbnail-focus-container][data-asset="${photo.id}"]`);
  await expect(thumb).toBeVisible();
  expect(requests).toEqual([expect.objectContaining({ theme: 'snow', anchor: photo.id })]);
  await thumb.click();
  await app.viewer.waitForAsset(photo);
  await page.keyboard.press('Escape');
  await expect(thumb).toBeVisible();
  await main.getByRole('link', { name: 'explore', exact: true }).click();
  await expect(cards).toHaveCount(10);
  await page.setViewportSize({ width: 390, height: 844 });
  await main.getByRole('link', { name: names.mountains + ' · view_all' }).click();
  await expect(thumb).toBeVisible();
  await expect(page).toHaveURL(Route.explore(names.mountains));
  expect(requests.at(-1)?.theme).toBe('mountains');
  expect(requests.at(-1)?.anchor).toBeUndefined();
  await page.setViewportSize({ width: 1440, height: 960 });
  await page.goto(Route.albums());
  await expect(main.getByRole('link', { name: names.snow, exact: true })).toHaveAttribute(
    'href',
    Route.viewAlbum(personal),
  );
  await expect(main.getByRole('link', { name: legacy.albumName, exact: true })).toHaveCount(0);
});

test('empty accounts do not see placeholder themes', async ({ page }) => {
  await page.goto(Route.explore());
  await expect(page.getByRole('main').getByText('nothing_here_yet')).toBeVisible();
});

test('all photos follows uploads, anchors the open cover and paginates beyond 200 with a fixed seed', async ({
  page,
  context,
  data,
  api,
  app,
}) => {
  const photos = Array.from({ length: 237 }, () => factory.asset({ ownerId: data.user.id, width: 600, height: 400 }));
  data.addAssets(photos);
  let cover = photos[1];
  const pages: { seed: number; anchor: string; after?: string }[] = [];
  await context.route('**/api/fork/search/explore', (r) => {
    const body = r.request().postDataJSON();
    expect(body).not.toHaveProperty('forkExclusions');
    if (body.mode === 'covers')
      return r.fulfill({ json: { themes: { all: { ids: [cover.id], total: photos.length } } } });
    expect(body.mode).toBe('page');
    expect(body.theme).toBe('all');
    pages.push(body);
    const start = body.after ? photos.findIndex((item) => item.id === body.after) + 1 : 0;
    const items = photos.slice(start, start + 100);
    const hasNext = start + items.length < photos.length;
    return r.fulfill({ json: { items, total: photos.length, hasNext, next: hasNext ? items.at(-1)?.id : undefined } });
  });
  await page.goto(Route.explore());
  const link = page.getByRole('link', { name: 'explore_all_photos', exact: true });
  await expect(link.locator('img')).toHaveAttribute('src', new RegExp(cover.id));
  expect(pages).toHaveLength(0);
  cover = photos[0];
  api.emit('on_upload_success', cover);
  await expect(link.locator('img')).toHaveAttribute('src', new RegExp(cover.id));
  await link.click();
  await app.viewer.waitForAsset(cover);
  await expect.poll(() => pages.length).toBe(1);
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(Route.explore('all'));
  await expect(app.timeline.thumbnail(cover)).toBeVisible();
  const grid = page.locator('main .immich-scrollbar').first();
  for (const length of [2, 3]) {
    await expect
      .poll(async () => {
        await grid.evaluate((el) => (el.scrollTop = el.scrollHeight));
        return pages.length;
      })
      .toBe(length);
  }
  const last = photos.at(-1)!;
  await expect
    .poll(async () => {
      await grid.evaluate((el) => (el.scrollTop = el.scrollHeight));
      return app.timeline.thumbnail(last).isVisible();
    })
    .toBe(true);
  await expect(app.timeline.thumbnail(last)).toBeInViewport();
  await app.timeline.thumbnail(last).click();
  await app.viewer.waitForAsset(last);
  await page.keyboard.press('Escape');
  await expect(app.timeline.thumbnail(last)).toBeVisible();
  expect(pages[0].seed).toEqual(expect.any(Number));
  expect(pages.map((p) => p.seed)).toEqual(Array.from({ length: 3 }, () => pages[0].seed));
  expect(pages.map((p) => p.anchor)).toEqual([cover.id, cover.id, cover.id]);
  expect(pages.map((p) => p.after)).toEqual([undefined, photos[99].id, photos[199].id]);
});

test('theme covers exhaust the pool, pause independently and only preload one image', async ({
  page,
  context,
  data,
}) => {
  const photos = Array.from({ length: 12 }, () => factory.asset({ ownerId: data.user.id }));
  data.addAssets(photos);
  const themes = ['night', 'portrait'];
  const pools = themes.map((_, index) => photos.slice(index * 6, index * 6 + 6).map((p) => p.id));
  const requests = new Set<string>();
  page.on('request', (request) => {
    for (const photo of photos) if (request.url().includes(photo.id)) requests.add(photo.id);
  });
  await context.route('**/api/fork/search/explore', (r) => {
    const body = r.request().postDataJSON();
    expect(body.mode).toBe('covers');
    return r.fulfill({
      json: { themes: Object.fromEntries(themes.map((key, i) => [key, { total: pools[i].length, ids: pools[i] }])) },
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
  await expect(cards.nth(1)).toHaveAttribute('href', Route.explore('人像照片', displayed));
});

/** 列表尚未返回时即可打开封面。已移出当前集合的照片归档后，不影响当前批次。 */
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
  await context.route('**/api/fork/search/explore', async (route) => {
    if (route.request().postDataJSON().mode === 'covers') {
      return route.fulfill({ json: { themes: { all: { ids: [cover.id], total: 1 } } } });
    }
    await grid.promise;
    return route.fulfill({ json: { items: [other], total: 1, hasNext: false } });
  });
  await page.goto(Route.explore());
  await page.getByRole('link', { name: 'explore_all_photos', exact: true }).click();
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
  await expect(page).toHaveURL(Route.explore('all'));
  await expect(app.timeline.thumbnail(other)).toBeVisible();
});

test('legacy themes preserve the selected asset while switching to the full random collection', async ({
  context,
  page,
  data,
  app,
}) => {
  const photos = Array.from({ length: 3 }, () => factory.asset({ ownerId: data.user.id }));
  data.addAssets(photos);
  const visits: { theme: string; anchor?: string; after?: string }[] = [];
  await context.route('**/api/fork/search/explore', (route) => {
    const body = route.request().postDataJSON();
    expect(body.mode).toBe('page');
    visits.push(body);
    if (body.theme === 'mountains') return route.fulfill({ json: { items: photos, total: 3, hasNext: false } });
    return route.fulfill({
      json: body.after
        ? { items: [photos[2]], hasNext: false, total: 3 }
        : { items: photos.slice(0, 2), total: 3, hasNext: true, next: photos[1].id },
    });
  });
  await page.goto(Route.explore('latest', photos[0].id));
  await app.viewer.waitForAsset(photos[0]);
  await expect(page).toHaveURL(Route.explore('all', photos[0].id));
  await expect.poll(() => visits.length).toBe(2);
  expect(visits[0]).toMatchObject({ theme: 'all', anchor: photos[0].id });
  expect(visits[1]).toEqual({ ...visits[0], after: photos[1].id });
  for (const photo of photos.slice(1)) {
    await page.keyboard.press('ArrowRight');
    await app.viewer.waitForAsset(photo);
  }
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(Route.explore('all'));
  await page.goto(Route.explore('山川与雪山'));
  await expect(page).toHaveURL(Route.explore('山川'));
  await expect(app.timeline.thumbnail(photos[0])).toBeVisible();
  expect(visits.at(-1)?.theme).toBe('mountains');
});

test('keeps all photos available while themes recover and starts a new shuffle on reentry', async ({
  page,
  context,
  data,
  app,
}) => {
  const photo = factory.asset({ ownerId: data.user.id });
  data.addAssets([photo]);
  const seeds: number[] = [];
  let unavailable = true;
  await context.route('**/api/fork/search/explore', (route) => {
    const body = route.request().postDataJSON();
    if (body.mode === 'covers') {
      const all = { ids: [photo.id], total: 413 };
      return route.fulfill({
        json: { themes: unavailable ? { all } : { all, snow: all }, themesUnavailable: unavailable },
      });
    }
    seeds.push(body.seed);
    return route.fulfill({ json: { items: [photo], total: 1, hasNext: false } });
  });
  await page.goto(Route.explore());
  const main = page.getByRole('main');
  await expect(main.getByRole('alert')).toContainText('explore_themes_unavailable');
  await expect(main.getByRole('link', { name: 'explore_all_photos', exact: true })).toBeVisible();
  unavailable = false;
  await main.getByRole('button', { name: 'retry' }).click();
  await expect(main.getByRole('alert')).toHaveCount(0);
  for (let i = 0; i < 2; i++) {
    await main.getByRole('link', { name: '雪山 · view_all' }).click();
    await expect(app.timeline.thumbnail(photo)).toBeVisible();
    await main.getByRole('link', { name: 'explore', exact: true }).click();
  }
  expect(seeds).toHaveLength(2);
  expect(seeds[0]).not.toBe(seeds[1]);
});
