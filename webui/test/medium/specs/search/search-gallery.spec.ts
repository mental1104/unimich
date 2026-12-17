import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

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
