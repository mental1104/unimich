import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AssetTypeEnum } from '@immich/sdk';

test.beforeEach(async ({ api, context }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await context.route('**/api/fork/search-presets/catalog', (route) =>
    route.fulfill({ json: { folders: [], presets: [] } }),
  );
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
});

test('flat view keeps selected group while opening and closing a photo', async ({ page, context, data, app }) => {
  const a = factory.album({ customGroupName: 'North', albumName: 'A' });
  const b = factory.album({ customGroupName: 'North', albumName: 'B' });
  const c = factory.album({ customGroupName: 'South', albumName: 'C' });
  for (const album of [a, b, c]) data.addAlbums(album);
  const photo = factory.asset({ ownerId: data.user.id });
  data.addAssets([photo]);
  const requests: string[][] = [];
  await context.route('**/api/fork/search/collection', (r) => {
    requests.push(r.request().postDataJSON().albumIds.sort());
    return r.fulfill({ json: { items: [photo], total: 1, hasNext: false } });
  });
  await page.goto(Route.albums());
  await page.getByRole('button', { name: /North/ }).click();
  await page.getByRole('button', { name: 'album_flat_view' }).click();
  const thumb = page.locator(`[data-thumbnail-focus-container][data-asset="${photo.id}"]`);
  await expect(thumb).toBeVisible();
  expect(requests.at(-1)).toEqual([a.id, b.id].sort());
  await thumb.click();
  await expect(page).toHaveURL(Route.albums() + '/photos/' + photo.id);
  await app.viewer.waitForAsset(photo);
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(Route.albums());
  await expect(thumb).toBeVisible();
  await page.getByRole('button', { name: /South/ }).click();
  await expect.poll(() => requests.at(-1)).toEqual([c.id]);
});

test('pending combines ordinary filters and every text and semantic page', async ({ context, page, data }) => {
  const photo = factory.asset({ ownerId: data.user.id });
  const video = factory.asset({ ownerId: data.user.id, type: AssetTypeEnum.Video });
  data.addAssets([photo, video]);
  const ids = [crypto.randomUUID(), crypto.randomUUID()];
  await context.route('**/api/fork/search-presets', (r) =>
    r.fulfill({
      json: [
        { id: 'a', conditions: { isFavorite: true } },
        { id: 'b', folderId: 'folder', conditions: { query: { type: 'smart', value: 'test' } } },
      ],
    }),
  );
  await context.route('**/api/fork/search/unified', (r) => {
    const last = !!r.request().postDataJSON().unifiedCursor;
    return r.fulfill({
      json: {
        assets: { items: [{ id: ids[last ? 1 : 0] }], nextCursor: last ? null : 'next' },
        phase: last ? 'semantic' : 'text',
        semanticStatus: 'ready',
      },
    });
  });
  let request;
  await context.route('**/api/fork/search/collection', (r) => {
    request = r.request().postDataJSON();
    return r.fulfill({ json: { items: [photo, video], total: 2, hasNext: false } });
  });
  await page.goto(Route.pendingAlbums());
  await expect(page.locator('[data-thumbnail-focus-container]')).toHaveCount(2);
  expect(request).toMatchObject({ rules: [{ isFavorite: true }], excludedIds: ids, page: 1 });
});
