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
