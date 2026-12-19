import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test('reopening a tag album excludes all three trashed photos', async ({ context, page, api, data, app }) => {
  const ruleId = crypto.randomUUID();
  const tag = crypto.randomUUID();
  const presets = [{ id: ruleId, name: 'Guide', conditions: { tagIds: [tag], mediaType: 'image' } }];
  await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders: [], presets } }));
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
  await context.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
  const assets = Array.from({ length: 3 }, () => factory.asset({ ownerId: data.user.id }));
  data.addAssets(assets);
  let trashed = false;
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    searchAssets: ({ body }) => {
      expect(body.filter).toMatchObject({ tagIds: { any: [tag] }, type: { eq: 'IMAGE' }, trashedAt: { eq: null } });
      const result = data.searchAssets({});
      const items = trashed ? [] : assets;
      return { json: { ...result, assets: { ...result.assets, items, count: items.length, total: items.length } } };
    },
  });
  await page.goto(Route.savedSearches({ ruleId }));
  for (const asset of assets) await expect(app.timeline.thumbnail(asset)).toBeVisible();
  trashed = true;
  await page.reload();
  await expect(page.getByText('no_results', { exact: true })).toBeVisible();
  for (const asset of assets) await expect(app.timeline.thumbnail(asset)).toHaveCount(0);
});
