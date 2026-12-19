import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const dngOnly of [false, true]) {
  test('smart album renders one matching version, DNG only = ' + dngOnly, async ({ context, page, api, data, app }) => {
    const ruleId = crypto.randomUUID();
    const presets = [
      {
        id: ruleId,
        name: 'Guide',
        conditions: dngOnly
          ? { fileName: { operator: 'endsWith', values: ['.dng'] } }
          : { anyOf: [{ deviceModels: ['Camera'] }, { mediaType: 'video' }] },
      },
    ];
    await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders: [], presets } }));
    await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
    await context.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
    await context.route('**/api/fork/photo-versions/query', (r) => r.fulfill({ json: [] }));
    const assets = ['photo.dng', 'photo.jpg', 'edit.jpg'].map((originalFileName) =>
      factory.asset({ originalFileName, ownerId: data.user.id }),
    );
    data.addAssets(assets);
    const stack = { id: crypto.randomUUID(), primaryAssetId: assets[1].id, assetCount: 3 };
    api.on({
      getForkLocalizedNames: () => ({ json: [] }),
      searchAssets: ({ body }) => {
        expect(body.filter).toBeDefined();
        expect(body).toMatchObject({ forkAlbumBrowse: { order: expect.any(String) } });
        const result = data.searchAssets({});
        const items = (dngOnly ? assets.slice(0, 1) : assets).map((asset) => ({ ...asset, stack }));
        return { json: { ...result, assets: { ...result.assets, items, count: items.length, total: items.length } } };
      },
    });
    await page.goto(Route.savedSearches({ ruleId }));
    const selected = assets[dngOnly ? 0 : 1];
    await expect(app.timeline.thumbnail(selected)).toBeVisible();
    for (const asset of assets) if (asset !== selected) await expect(app.timeline.thumbnail(asset)).toHaveCount(0);
  });
}
