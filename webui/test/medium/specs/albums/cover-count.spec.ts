import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AssetTypeEnum } from '@immich/sdk';

test('cover totals include all ratings and media for regular and smart albums', async ({
  api,
  context,
  data,
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    searchAssetStatistics: ({ body }) => ({
      json: body.type || body.filter?.type ? { total: 2 } : { total: 17 },
    }),
  });
  const cover = factory.asset();
  const mix = factory.album({ albumName: 'Mix' });
  const assets = [cover, factory.asset({ type: AssetTypeEnum.Video })];
  data.addAssets(assets);
  data.addAlbums([mix, factory.album({ albumName: 'Empty', assetCount: 0 })]);
  data.addToAlbum(mix.id, assets);
  const preset = { id: crypto.randomUUID(), name: 'Smart', conditions: { make: 'Camera' }, coverAssetId: cover.id };
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  await context.route('**/api/fork/search/collection', (r) =>
    r.fulfill({ json: { items: [cover], total: 1, hasNext: false } }),
  );
  await context.route('**/api/fork/albums/media', (r) =>
    r.fulfill({
      json: [
        { image: true, video: true },
        { image: true, video: true },
      ],
    }),
  );
  const statistics: (string | undefined)[] = [];
  page.on('request', (request) => {
    if (request.url().endsWith('/api/search/statistics')) statistics.push(request.headers()['x-unimich-album-count']);
  });
  await page.goto(Route.albums());
  const regular = page.getByTestId('album-card');
  const totals = async () => {
    await expect(regular.filter({ hasText: 'Mix' }).getByTestId('album-total')).toHaveText('2');
    await expect(page.getByTestId('smart-album-card').getByTestId('album-total')).toHaveText('17');
  };
  await totals();
  expect(statistics).toEqual(['1']);
  await expect(regular.filter({ hasText: 'Empty' }).getByTestId('album-total')).toHaveText('0');
  await page.getByRole('button', { name: 'album_flat_regular', exact: true }).click();
  await page.getByRole('group', { name: 'rating', exact: true }).getByRole('button').first().click();
  await page.locator('.section-tabs').getByRole('button', { name: 'albums', exact: true }).click();
  await page.getByRole('group', { name: 'media_type' }).getByRole('button', { name: 'videos' }).click();
  await expect(regular).toHaveCount(1);
  await totals();
  expect(statistics.every((value) => value === '1')).toBe(true);
  expect(api.searchAssetStatistics).toHaveBeenCalledWith({ body: { visibility: 'timeline', make: 'Camera' } });
});
