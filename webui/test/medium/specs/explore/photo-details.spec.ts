import type { FramingEntry } from '#lib/queries/framing.query.ts';
import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test.beforeEach(async ({ api, context, data }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  data.setPreferences(factory.preferences({ ratings: { enabled: true } }));
  await context.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
  await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders: [], presets: [] } }));
  await context.route('**/api/fork/search-presets', (r) => r.fulfill({ json: [] }));
  await context.route('**/api/fork/album-categories', (r) =>
    r.fulfill({ json: { categories: [], groups: [], timelineExclusions: [] } }),
  );
});

test.afterEach(async ({ page }) => {
  await page.evaluate(() => localStorage.removeItem('asset-viewer-state'));
});

test('ranked Explore photos open the standard details and rating controls and return to the same ranking', async ({
  page,
  data,
  context,
  app,
  api,
}) => {
  const asset = factory.asset({
    ownerId: data.user.id,
    width: 1000,
    height: 1000,
    exifInfo: { fNumber: 2.8, exposureTime: '1/500', iso: 200, rating: 3 },
  });
  data.addAssets(asset);
  data.addAlbums([
    factory.album({
      albumName: '人像照片',
      customGroupName: '内容主题',
      description: '2026-11-22 按画面主题自动归类。本次快照不会自动更新。',
      assetCount: 1,
    }),
  ]);
  const entry: FramingEntry = {
    id: asset.id,
    version: 'sample-1',
    portrait: 0.9,
    snow: 0,
    analysis: { width: 1000, height: 1000, points: [{ kind: 'person', x: 0.4, y: 0.5, confidence: 0.9 }] },
  };
  await context.route('**/api/fork/search/collection', (r) =>
    r.fulfill({ json: { items: [asset], hasNext: false, total: 1 } }),
  );
  await context.route('**/api/fork/search/explore', (r) =>
    r.fulfill({
      json:
        r.request().postDataJSON().mode === 'ids'
          ? { ids: [asset.id], total: 1 }
          : { items: [asset], hasNext: false, total: 1 },
    }),
  );
  await context.route('**/api/fork/framing/**', (r) =>
    r.fulfill({ json: r.request().url().endsWith('/batch') ? { items: [entry] } : entry }),
  );
  await page.goto(Route.themeSearch('人像照片'));
  const rule = page.getByRole('combobox', { name: 'portrait_sort.title' });
  await rule.selectOption('center');
  await page.getByTestId('portrait-direction').click();
  const direction = await page.getByTestId('portrait-direction').innerText();
  const card = page.locator('[data-portrait="' + asset.id + '"]');
  await card.click();
  await page.getByTestId('composition-details').click();
  await app.viewer.waitForAsset(asset);
  await expect(page.getByTestId('composition-review')).toHaveCount(0);
  await expect(app.viewer.detailPanel).toBeVisible();
  await expect(app.viewer.favoriteButton).toBeVisible();
  await expect(app.viewer.moreButton).toBeVisible();
  await expect(app.viewer.rating.getByRole('radio', { checked: true })).toHaveValue('3');
  await app.viewer.rating.getByTestId('star').nth(3).click();
  await expect
    .poll(() => api.updateAsset.calls.at(-1))
    .toEqual({
      params: { id: asset.id },
      body: { rating: 4 },
    });
  expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: asset.id }, body: { rating: 4 } });
  await expect(app.viewer.rating.getByRole('radio', { checked: true })).toHaveValue('4');
  await app.viewer.backButton.click();
  await expect(rule).toHaveValue('center');
  await expect(page.getByTestId('portrait-direction')).toHaveText(direction);
  await expect(card).toBeVisible();
});

test('details from a review inside the standard viewer reuse its existing information panel', async ({
  page,
  data,
  context,
  app,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const asset = factory.asset({ exifInfo: { fNumber: 4, exposureTime: '1/250', rating: 2 } });
  data.addAssets(asset);
  await context.route('**/api/fork/framing/' + asset.id, (r) =>
    r.fulfill({ json: { id: asset.id, version: 'sample-2', portrait: 0, snow: 0 } }),
  );
  await page.goto(Route.viewAsset({ id: asset.id }));
  await app.viewer.waitForAsset(asset);
  const url = page.url();
  await page.getByRole('button', { name: 'composition_review.title', exact: true }).click();
  await page.getByTestId('composition-details').click();
  await expect(page.getByTestId('composition-review')).toHaveCount(0);
  await expect(app.viewer.detailPanel).toBeVisible();
  await expect(app.viewer.rating.getByRole('radio', { checked: true })).toHaveValue('2');
  expect(page.url()).toBe(url);
  await expect(page.getByTestId('asset-viewer-navbar-actions')).toHaveCount(1);
});
