import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test.beforeEach(async ({ api, context }) => {
  await context.route('**/api/fork/search/collection', (r) =>
    r.fulfill({ json: { items: [], total: 0, hasNext: false } }),
  );
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders: [], presets: [] } }));
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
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
    if (r.request().postDataJSON().mode === 'latestCovers')
      return r.fulfill({ json: { items: [photo], total: 1, hasNext: false } });
    if (r.request().postDataJSON().mode === 'themeCovers') return r.fulfill({ json: {} });
    requests.push(r.request().postDataJSON().albumIds);
    return r.fulfill({ json: { items: [photo], total: 1, hasNext: false } });
  });
  await page.goto(Route.explore());
  const main = page.getByRole('main');
  const cards = main.locator('a[href*="?theme="]');
  await expect(cards).toHaveCount(9);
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
  await main.getByRole('link', { name: names[0] }).click();
  const thumb = page.locator(`[data-thumbnail-focus-container][data-asset="${photo.id}"]`);
  await expect(thumb).toBeVisible();
  expect(requests).toEqual([[snapshots[0].id]]);
  await thumb.click();
  await app.viewer.waitForAsset(photo);
  await page.keyboard.press('Escape');
  await expect(thumb).toBeVisible();
  await main.getByRole('link', { name: 'explore', exact: true }).click();
  await expect(cards).toHaveCount(9);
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
    const { mode, page } = r.request().postDataJSON();
    expect(page).toBe(1);
    modes.push(mode);
    return r.fulfill({ json: { items: mode === 'latestCovers' ? [cover] : photos, total: 200, hasNext: false } });
  });
  await page.goto(Route.explore());
  const link = page.getByRole('link', { name: 'explore_latest', exact: true });
  await expect(link.locator('img')).toHaveAttribute('src', new RegExp(cover.id));
  expect(modes).toEqual(['latestCovers']);
  cover = photos[0];
  api.emit('on_upload_success', cover);
  await expect(link.locator('img')).toHaveAttribute('src', new RegExp(cover.id));
  await link.click();
  const first = page.locator('[data-thumbnail-focus-container]').first();
  await expect(first).toHaveAttribute('data-asset', cover.id);
  expect(modes.at(-1)).toBe('latestPhotos');
  await first.click();
  await app.viewer.waitForAsset(cover);
  await page.keyboard.press('Escape');
  await expect(first).toHaveAttribute('data-asset', cover.id);
  expect(modes.filter((mode) => mode === 'latestPhotos')).toHaveLength(1);
});

test('theme covers rotate independently inside their snapshot and pause on hover or reduced motion', async ({
  page,
  context,
  api,
  data,
}) => {
  const photos = Array.from({ length: 3 }, () => factory.asset({ ownerId: data.user.id }));
  data.addAssets(photos);
  const albums = ['城市夜色', '人像照片'].map((albumName) =>
    factory.album({
      albumName,
      customGroupName: '内容主题',
      description: '2026-11-22 按画面主题自动归类。本次快照不会自动更新。',
      albumThumbnailAssetId: photos[0].id,
      assetCount: 200,
    }),
  );
  data.addAlbums(albums);
  await context.route('**/api/fork/search/collection', (r) =>
    r.fulfill({
      json: r.request().postDataJSON().mode === 'themeCovers' ? {} : { items: [], total: 0, hasNext: false },
    }),
  );
  api.on({
    searchRandom: ({ body }) => ({
      json: [photos[0], photos[body.filter?.albumIds?.any?.[0] === albums[0].id ? 1 : 2]],
    }),
  });
  await page.clock.install();
  await page.goto(Route.explore());
  const cards = page.getByRole('main').locator('a[href*="?theme="]');
  const visible = (index: number) => cards.nth(index).locator('img:not([aria-hidden=true])');
  await expect(visible(0)).toHaveAttribute('src', new RegExp(photos[0].id));
  expect(api.searchRandom.calls).toHaveLength(0);
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await expect
    .poll(() =>
      cards
        .locator('img')
        .evaluateAll((imgs) => imgs.filter((img) => (img as HTMLImageElement).naturalWidth > 0).length),
    )
    .toBe(4);
  await cards.first().hover();
  await page.clock.fastForward(7000);
  await expect(visible(0)).toHaveAttribute('src', new RegExp(photos[0].id));
  await expect(visible(1)).toHaveAttribute('src', new RegExp(photos[2].id));
  await page.mouse.move(0, 0);
  await page.clock.fastForward(14_500);
  await expect(visible(0)).toHaveAttribute('src', new RegExp(photos[1].id));
  expect(api.searchRandom.calls).toHaveLength(2);
  for (const album of albums) {
    expect(api.searchRandom).toHaveBeenCalledWith({
      body: {
        size: 12,
        filter: {
          albumIds: { any: [album.id] },
          type: { eq: 'IMAGE' },
          visibility: { eq: 'timeline' },
          trashedAt: { eq: null },
        },
      },
    });
  }
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await expect(visible(0)).toHaveAttribute('src', new RegExp(photos[0].id));
});
