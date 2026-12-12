import type { SearchPresetCatalog } from '#lib/queries/search-preset.query.ts';
import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { writeFile } from 'node:fs/promises';

for (const width of [1440, 390]) {
  test(`overview and custom cover at ${width}px`, async ({ page, context, data, api, app }, info) => {
    await page.setViewportSize({ width, height: 1000 });
    const assets = [factory.asset({ ownerId: data.user.id }), factory.asset({ ownerId: data.user.id })];
    data.addAssets(assets);
    const catalog: SearchPresetCatalog = {
      folders: [{ id: 'games', name: 'Steam games' }],
      presets: [
        {
          id: 'game',
          name: 'Onimusha',
          folderId: 'games',
          conditions: {
            fileName: { operator: 'startsWith', values: ['2638890_'] },
            directory: { path: '/library/Steam', recursive: true },
          },
        },
        { id: 'empty', name: 'No matches', conditions: { country: 'No matches' } },
      ],
    };
    const writes: unknown[] = [];
    api.on({
      getForkLocalizedNames: () => ({ json: [] }),
      searchAssets: ({ body }) => {
        const result = data.searchAssets({});
        const items = body.country ? [] : body.size === 1 ? [assets[0]] : assets;
        return {
          json: {
            ...result,
            assets: { ...result.assets, items, count: items.length, total: items.length, nextPage: null },
          },
        };
      },
    });
    await context.route('**/api/fork/album-categories', (route) =>
      route.fulfill({ json: { categories: [], groups: [] } }),
    );
    await context.route('**/api/fork/search-presets/**', async (route) => {
      if (route.request().method() === 'GET') return route.fulfill({ json: catalog });
      expect(route.request().url()).toContain('/game/cover');
      const body = route.request().postDataJSON();
      writes.push(body);
      catalog.presets[0].coverAssetId = body.assetId;
      return route.fulfill({ status: 204 });
    });
    await page.goto(Route.savedSearches({ ruleId: 'game' }));
    if (width < 640) await page.getByRole('button', { name: 'main_menu', exact: true }).click();
    await page.getByRole('link', { name: 'saved_searches', exact: true }).click();
    await expect(page).toHaveURL(Route.savedSearches());
    await expect(page.getByRole('heading', { name: 'Steam games', exact: true })).toBeVisible();
    const card = page.locator('article').filter({ has: page.getByRole('heading', { name: 'Onimusha', exact: true }) });
    const details = page.getByRole('button', { name: 'album_show_details' });
    if (await details.isVisible()) await details.click();
    await expect(card).toContainText('2638890_');
    await expect(card.locator('img')).toHaveAttribute('src', new RegExp(assets[0].id));
    const preview = api.searchAssets.calls.find(({ body }) => body.size === 1 && body.filter?.originalPath);
    expect(preview?.body).toMatchObject({ page: 1, size: 1, orderBy: { field: 'fileCreatedAt', direction: 'desc' } });
    expect(preview?.body).not.toHaveProperty('order');
    await writeFile(info.outputPath('preview-request.json'), JSON.stringify(preview?.body));
    await page.screenshot({ path: info.outputPath(`overview-${width}.png`) });
    await card.getByRole('link', { name: 'Onimusha', exact: true }).click();
    await page.getByRole('button', { name: 'saved_searches_select_cover', exact: true }).click();
    await app.timeline.thumbnail(assets[1]).click();
    await expect.poll(() => writes).toEqual([{ assetId: assets[1].id }]);
    await expect(page.getByRole('button', { name: 'saved_searches_auto_cover', exact: true })).toBeVisible();
    await page.goto(Route.savedSearches());
    await page.reload();
    await expect(card.locator('img')).toHaveAttribute('src', new RegExp(assets[1].id));
    await page.screenshot({ path: info.outputPath(`custom-cover-${width}.png`) });
    await card.getByRole('link', { name: 'Onimusha', exact: true }).click();
    await page.getByRole('button', { name: 'saved_searches_auto_cover', exact: true }).click();
    await expect.poll(() => writes).toEqual([{ assetId: assets[1].id }, { assetId: null }]);
    await page.goto(Route.savedSearches());
    await expect(card.locator('img')).toHaveAttribute('src', new RegExp(assets[0].id));
    expect(catalog.presets[0].conditions.fileName?.values).toEqual(['2638890_']);
  });
}
