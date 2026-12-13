import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test.beforeEach(async ({ page, api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.addInitScript(() => {
    if (location.protocol.startsWith('http')) localStorage.setItem('immich.scene-stacks', 'false');
  });
});

test('rating outside the active filter reloads the timeline and keeps unrelated selection', async ({
  page,
  app,
  data,
  api,
}) => {
  const [photo, other] = [factory.asset({ ownerId: data.user.id }), factory.asset({ ownerId: data.user.id })];
  data.addAssets([photo, other]);
  await page.goto(Route.photos());
  await app.timeline.thumbnail(other).click({ modifiers: ['ControlOrMeta'] });
  await app.timeline.thumbnail(photo).click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'rate_asset', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByTestId('star').first().click();
  const before = api.getTimeBuckets.calls.length;
  await dialog.getByRole('button', { name: 'confirm', exact: true }).click();
  await expect.poll(() => api.getTimeBuckets.calls.length).toBe(before + 1);
  expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: photo.id }, body: { rating: 1 } });
  expect(api.getTimeBuckets.calls.at(-1)?.params?.ratings).toBe('5,4,3,0');
  await expect(app.timeline.thumbnail(other)).toHaveAttribute('data-selected', 'true');
});

test('bulk unfavorite removes selected photos from favorites', async ({ page, app, data, api }) => {
  const assets = Array.from({ length: 3 }, () => factory.asset({ ownerId: data.user.id, isFavorite: true }));
  data.addAssets(assets);
  await page.goto(Route.favorites());
  for (const photo of assets.slice(0, 2)) await app.timeline.thumbnail(photo).click({ modifiers: ['ControlOrMeta'] });
  await app.timeline.thumbnail(assets[0]).click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'unfavorite', exact: true }).click();
  for (const photo of assets.slice(0, 2)) await expect(app.timeline.thumbnail(photo)).toHaveCount(0);
  await expect(app.timeline.thumbnail(assets[2])).toBeVisible();
  expect(api.updateAssets).toHaveBeenCalledWith({
    body: { ids: assets.slice(0, 2).map((a) => a.id), isFavorite: false },
  });
});

test('favorite search stays open in viewer and updates when closing', async ({ page, app, data, api }) => {
  const photo = factory.asset({ ownerId: data.user.id, isFavorite: true });
  data.addAssets([photo]);
  await page.goto(Route.search({ isFavorite: true }));
  await app.timeline.thumbnail(photo).click();
  await app.viewer.waitForAsset(photo);
  const before = api.searchAssets.calls.length;
  await app.viewer.unfavoriteButton.click();
  await expect(app.viewer.favoriteButton).toBeVisible();
  expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: photo.id }, body: { isFavorite: false } });
  expect(api.searchAssets.calls).toHaveLength(before);
  await page.keyboard.press('Escape');
  await expect.poll(() => api.searchAssets.calls.length).toBe(before + 1);
  await expect(app.timeline.thumbnail(photo)).toHaveCount(0);
});

test('random removes a rejected rating without reshuffling the other photos', async ({ page, app, data, api }) => {
  const photos = Array.from({ length: 3 }, () => factory.asset({ ownerId: data.user.id }));
  data.addAssets(photos);
  api.on({ searchRandom: () => ({ json: photos }) });
  await page.goto(Route.randomPhotos());
  await app.timeline.thumbnail(photos[1]).click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'rate_asset', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByTestId('star').first().click();
  await dialog.getByRole('button', { name: 'confirm', exact: true }).click();
  await expect(app.timeline.thumbnail(photos[1])).toHaveCount(0);
  await expect(app.timeline.thumbnail(photos[0])).toBeVisible();
  await expect(app.timeline.thumbnail(photos[2])).toBeVisible();
  expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: photos[1].id }, body: { rating: 1 } });
  expect(api.searchRandom.calls).toHaveLength(1);
  expect(api.searchRandom).toHaveBeenCalledWith({
    body: {
      type: 'IMAGE',
      visibility: 'timeline',
      size: 60,
      withDeleted: false,
      forkShuffle: { seed: expect.any(Number) },
    },
  });
});

test('pending recalculates saved favorite exclusions after a successful edit', async ({
  context,
  page,
  data,
  app,
  api,
}) => {
  const photo = factory.asset({ ownerId: data.user.id });
  data.addAssets([photo]);
  await context.route('**/api/fork/search-presets', (r) =>
    r.fulfill({ json: [{ id: 'favorites', conditions: { isFavorite: true } }] }),
  );
  const requests: unknown[] = [];
  await context.route('**/api/fork/search/collection', (r) => {
    requests.push(r.request().postDataJSON());
    return r.fulfill({ json: { items: api.updateAsset.calls.length > 0 ? [] : [photo], hasNext: false } });
  });
  await page.goto(Route.pendingAlbums());
  await app.timeline.thumbnail(photo).click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'to_favorite', exact: true }).click();
  await expect.poll(() => requests.length).toBe(2);
  expect(requests[1]).toMatchObject({
    page: 1,
    rules: [{ isFavorite: true }, { filter: { rating: { notIn: [5, 4, 3] } } }],
  });
  expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: photo.id }, body: { isFavorite: true } });
  await expect(app.timeline.thumbnail(photo)).toHaveCount(0);
});

test('detail rating reloads only after leaving the viewer', async ({ page, data, app, api }) => {
  data.setPreferences(factory.preferences({ ratings: { enabled: true } }));
  const photo = factory.asset({ ownerId: data.user.id, exifInfo: { rating: 3 } });
  data.addAssets([photo]);
  await page.goto(Route.photos());
  await app.timeline.thumbnail(photo).click();
  await app.viewer.waitForAsset(photo);
  await app.viewer.infoButton.click();
  const before = api.getTimeBuckets.calls.length;
  await app.viewer.rating.getByTestId('star').first().click();
  await expect.poll(() => api.updateAsset.calls.length).toBe(1);
  expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: photo.id }, body: { rating: 1 } });
  expect(api.getTimeBuckets.calls).toHaveLength(before);
  await app.viewer.infoButton.click();
  await page.keyboard.press('Escape');
  await expect.poll(() => api.getTimeBuckets.calls.length).toBe(before + 1);
});
