import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { createHash } from 'node:crypto';

const query = encodeURIComponent(JSON.stringify({ originalFileName: 'test' }));
const searchAssetUrl = (asset: { id: string }) => `/search/photos/${asset.id}?query=${query}`;

const setup = () =>
  Array.from({ length: 5 }, (_, index) =>
    factory.asset({ fileCreatedAt: `2025-06-${String(20 - index).padStart(2, '0')}T12:00:00.000Z` }),
  );

test.describe('search gallery viewer', () => {
  /** 照片详情会读取既有离线地名接口；这里提供空辅助数据，继续验证原搜索导航。 */
  test.beforeEach(async ({ api, context, data }) => {
    api.on({ getForkLocalizedNames: () => ({ json: [] }) });
    await context.route('**/api/fork/search/unified', async (route) => {
      if (route.request().method() === 'DELETE') {
        await route.fulfill({ status: 204 });
        return;
      }
      expect(route.request().postDataJSON().query).toBe('test');
      const result = data.searchAssets({ originalFileName: 'test' });
      await route.fulfill({
        json: { ...result, assets: { ...result.assets, nextCursor: null }, phase: 'text', semanticStatus: 'disabled' },
      });
    });
  });
  test('closing two photos returns to the wall without trapping Back', async ({ page, data, app }) => {
    const assets = setup();
    data.addAssets(assets);
    const wall = '/search?query=' + query;
    await page.goto(wall);
    await page
      .locator('[data-asset="' + assets[0].id + '"]')
      .first()
      .click();
    await app.viewer.waitForAsset(assets[0]);
    await app.viewer.nextButton.click();
    await app.viewer.waitForAsset(assets[1]);
    await app.viewer.backButton.click();
    await expect(page).toHaveURL(wall);
    await page.goForward();
    await app.viewer.waitForAsset(assets[0]);
    await page.goForward();
    await app.viewer.waitForAsset(assets[1]);
  });
  test('deleting advances to the next result', async ({ page, data, api, app }) => {
    const assets = setup();
    data.addAssets(assets);
    await page.goto(searchAssetUrl(assets[0]));
    await app.viewer.waitForAsset(assets[0]);

    await app.viewer.moreButton.click();
    await page.getByRole('menuitem', { name: 'delete', exact: true }).click();
    await app.viewer.waitForAsset(assets[1]);
    await app.viewer.moreButton.click();
    await page.getByRole('menuitem', { name: 'delete', exact: true }).click();
    await app.viewer.waitForAsset(assets[2]);

    expect(api.deleteAssets).toHaveBeenCalledWith({ body: { ids: [assets[0].id], force: false } });
    expect(api.deleteAssets).toHaveBeenCalledWith({ body: { ids: [assets[1].id], force: false } });
  });

  test('deleting keeps the position and the last result falls back', async ({ page, data, api, app }) => {
    const assets = setup();
    data.addAssets(assets);
    await page.goto(searchAssetUrl(assets[1]));
    await app.viewer.waitForAsset(assets[1]);

    await app.viewer.previousButton.click();
    await app.viewer.waitForAsset(assets[0]);
    await app.viewer.nextButton.click();
    await app.viewer.waitForAsset(assets[1]);
    await app.viewer.moreButton.click();
    await page.getByRole('menuitem', { name: 'delete', exact: true }).click();
    await app.viewer.waitForAsset(assets[2]);

    await app.viewer.nextButton.click();
    await app.viewer.waitForAsset(assets[3]);
    await app.viewer.nextButton.click();
    await app.viewer.waitForAsset(assets[4]);
    await expect(app.viewer.nextButton).toHaveCount(0);

    await app.viewer.moreButton.click();
    await page.getByRole('menuitem', { name: 'delete', exact: true }).click();
    await app.viewer.waitForAsset(assets[3]);
    await expect(app.viewer.previousButton).toBeVisible();

    expect(api.deleteAssets).toHaveBeenCalledWith({ body: { ids: [assets[1].id], force: false } });
    expect(api.deleteAssets).toHaveBeenCalledWith({ body: { ids: [assets[4].id], force: false } });
  });
});

test('reconnects a cropped descendant outside the search and trashes only that descendant', async ({
  page,
  api,
  data,
  app,
}) => {
  const root = factory.asset({ originalFileName: 'test.jpg' });
  const child = factory.asset({ originalFileName: 'descendant.jpg', width: 4032, height: 2268 });
  const group = factory.stack({ assets: [root, child] });
  data.addStacks(group);
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.route('**/api/fork/search/unified', (r) =>
    r.fulfill({
      json: { ...data.searchAssets({ originalFileName: 'test' }), phase: 'text', semanticStatus: 'disabled' },
    }),
  );
  await page.route('**/api/fork/photo-versions/query', (r) => r.fulfill({ json: [] }));
  await page.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
  await page.route('**/api/fork/photo-edit-advice', (r) => r.fulfill({ json: { enabled: true, projects: [] } }));
  const parent = createHash('sha256')
    .update(group.id + ':' + root.id)
    .digest('hex');
  await page.route('**/api/assets/*/metadata', (r) =>
    r.fulfill({
      json: r.request().url().includes(child.id) ? [{ key: 'fork.version-lineage', value: { parents: [parent] } }] : [],
    }),
  );
  await page.route('**/api/stacks', (r) => r.fulfill({ status: 204 }));
  const requests: unknown[] = [];
  await page.route('**/api/assets', (r) => {
    if (r.request().method() !== 'DELETE') return r.fallback();
    requests.push(r.request().postDataJSON());
    return r.fulfill({ status: 204 });
  });
  await page.goto(searchAssetUrl(root));
  await app.viewer.waitForAsset(root);
  await page.getByTestId('viewer-versions').click();
  const panel = page.getByTestId('version-panel');
  const descendant = panel.getByTitle(child.originalFileName, { exact: true });
  await expect(descendant).toContainText('version_picker.rebased');
  await expect(panel.getByTestId('trash-version')).toHaveCount(0);
  await descendant.click();
  await panel.getByTestId('trash-version').click();
  await expect(panel.getByRole('alert')).toContainText('version_picker.trashHint');
  expect(requests).toHaveLength(0);
  await panel.getByTestId('confirm-detach').click();
  await expect.poll(() => requests).toEqual([{ ids: [child.id], force: false }]);
  await app.viewer.waitForAsset(root);
});

test('version count shows one photo with the full owned stack even when only two versions match', async ({
  page,
  api,
  data,
  app,
}) => {
  const assets = Array.from({ length: 5 }, (_, i) =>
    factory.asset({ ownerId: data.user.id, originalFileName: 'edit-' + i + '.jpg' }),
  );
  const group = factory.stack({ assets });
  data.addStacks(group);
  const stack = { id: group.id, primaryAssetId: assets[0].id, assetCount: assets.length };
  api.on({
    getAssetMetadata: () => ({ json: [] }),
    getForkLocalizedNames: () => ({ json: [] }),
    searchAssets: ({ body }) => {
      expect(body.filter).toMatchObject({ forkVersionCount: { gt: 4 } });
      const result = data.searchAssets({});
      const items = assets.slice(0, 2).map((asset) => ({ ...asset, stack }));
      return { json: { ...result, assets: { ...result.assets, items, total: 2, count: 2 } } };
    },
  });
  await page.route('**/api/fork/photo-versions/query', (r) => r.fulfill({ json: [] }));
  await page.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
  await page.route('**/api/fork/photo-edit-advice', (r) => r.fulfill({ json: { enabled: true, projects: [] } }));
  await page.goto('/search?query=' + encodeURIComponent(JSON.stringify({ filter: { forkVersionCount: { gt: 4 } } })));
  await expect(app.timeline.thumbnail(assets[0])).toBeVisible();
  await expect(app.timeline.thumbnail(assets[1])).toHaveCount(0);
  await app.timeline.thumbnail(assets[0]).click();
  await app.viewer.waitForAsset(assets[0]);
  await expect(page.getByTestId('stack-slideshow')).toContainText('· 5');
  await page.getByTestId('open-versions').click();
  await expect(page.getByTestId('version-panel').getByTitle(assets[4].originalFileName, { exact: true })).toBeVisible();
});
