import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test('custom order moves albums in both directions and survives reload and filters', async ({
  page,
  context,
  api,
  data,
}) => {
  // 让起点和落点同时可见，避免沿用上一用例的窄视口导致拖动中滚屏。
  await page.setViewportSize({ width: 1440, height: 1100 });
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const [a, b, c] = ['One', 'Two', 'Three'].map((albumName, index) =>
    factory.album({ albumName, customGroupName: index === 1 ? 'Other' : 'Travel' }),
  );
  data.addAlbums([a, b, c]);
  const preset = { id: crypto.randomUUID(), name: 'Smart', conditions: { make: 'Camera' } };
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  await page.goto(Route.albums());
  const sort = page.getByRole('button', { name: /^sort_(recent|custom)$/ });
  await sort.click();
  await page.getByRole('button', { name: 'sort_custom', exact: true }).click();
  const cards = page.locator('[data-order-id]');
  const ids = () => cards.evaluateAll((nodes) => nodes.map((node) => (node as HTMLElement).dataset.orderId));
  await expect(cards).toHaveCount(4);
  const initial = await ids();
  await page.locator('button[data-album-group="Travel"]').click();
  await expect(cards).toHaveCount(2);
  const [one, two] = await ids();
  await cards.first().dragTo(cards.last());
  await expect.poll(ids).toEqual([two, one]);
  await page.getByRole('button', { name: /album_all_groups/ }).click();
  await expect.poll(ids).toEqual(initial.map((id) => (id === one ? two : id === two ? one : id)));
  const [first, second, third, smart] = await ids();
  await cards.first().dragTo(cards.last());
  await expect.poll(ids).toEqual([second, third, smart, first]);
  await page.reload();
  await expect.poll(ids).toEqual([second, third, smart, first]);
  await cards.nth(2).dragTo(cards.first());
  await expect.poll(ids).toEqual([smart, second, third, first]);
  await page.locator('button[data-album-group="Travel"]').click();
  await expect(cards).toHaveCount(2);
  const [left, right] = await ids();
  await cards.last().dragTo(cards.first());
  await expect.poll(ids).toEqual([right, left]);
  await page.getByRole('button', { name: /album_all_groups/ }).click();
  await expect
    .poll(ids)
    .toEqual([smart, second, third, first].map((id) => (id === left ? right : id === right ? left : id)));
  await page.getByRole('button', { name: 'list', exact: true }).click();
  await expect(cards.first()).toHaveJSProperty('tagName', 'TR');
  const [x, y, z, w] = await ids();
  await cards.first().dragTo(cards.nth(1));
  await expect.poll(ids).toEqual([y, x, z, w]);
  await page.getByRole('button', { name: 'covers', exact: true }).click();
  await sort.click();
  await page.getByRole('button', { name: 'sort_title', exact: true }).click();
  await expect(cards).toHaveCount(4);
  await expect(page.getByRole('button', { name: 'sort_custom', exact: true })).toHaveCount(0);
  await page.getByRole('button', { name: 'sort_title', exact: true }).click();
  await page.getByRole('button', { name: 'sort_custom', exact: true }).click();
  await expect.poll(ids).toEqual([y, x, z, w]);
});

test('sorts regular and smart albums together and keeps missing dates last', async ({ page, context, api, data }) => {
  const date = '2025-01-01T00:00:00Z';
  const newer = '2026-01-01T00:00:00Z';
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    searchAssetStatistics: () => ({ json: { total: 8 } }),
    searchAssets: ({ body }) => {
      const result = data.searchAssets({});
      const order = (body as { forkAlbumBrowse?: { order?: string } }).forkAlbumBrowse?.order;
      result.assets.items = [factory.asset({ fileCreatedAt: order === 'oldest' ? '2024-01-01T00:00:00Z' : newer })];
      return { json: result };
    },
  });
  data.addAlbums([
    factory.album({
      albumName: 'Bravo',
      assetCount: 4,
      startDate: date,
      endDate: date,
      createdAt: date,
      updatedAt: date,
    }),
  ]);
  const preset = {
    id: crypto.randomUUID(),
    name: 'Alpha',
    conditions: { make: 'Camera' },
    updatedAt: newer,
    coverAssetId: crypto.randomUUID(),
  };
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  await page.goto(Route.albums());
  const cards = page.locator('[data-testid="album-card"],[data-testid="smart-album-card"]');
  await expect(cards).toHaveCount(2);
  const sort = page.getByRole('button').filter({ hasText: 'media_ai_catalog.sort' });
  await expect(sort).toContainText('media_ai_catalog.sort');
  if (await page.getByRole('button', { name: 'sort_custom', exact: true }).isVisible()) {
    await sort.click();
    await page.getByRole('button', { name: 'sort_recent', exact: true }).click();
  }
  await expect(cards.first()).toContainText('Alpha');
  for (const [key, first] of [
    ['items', 'Alpha'],
    ['items', 'Bravo'],
    ['modified', 'Alpha'],
    ['created', 'Bravo'],
    ['created', 'Bravo'],
    ['title', 'Alpha'],
    ['oldest', 'Bravo'],
    ['oldest', 'Alpha'],
    ['recent', 'Alpha'],
  ]) {
    await sort.click();
    await page
      .getByRole('button', { name: 'sort_' + key, exact: true })
      .last()
      .click();
    await expect(cards.first()).toContainText(first);
  }
  expect(api.searchAssetStatistics).toHaveBeenCalledWith({ body: { visibility: 'timeline', make: 'Camera' } });
});

test('dragging in the default partition switches automatic sorting to the visible custom order', async ({
  page,
  context,
  api,
  data,
}) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  data.addAlbums(['Zulu', 'Alpha'].map((albumName) => factory.album({ albumName })));
  const preset = { id: crypto.randomUUID(), name: 'Middle', conditions: { make: 'Camera' } };
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  await page.goto(Route.albums());
  await page.getByRole('button', { name: /^sort_(recent|custom)$/ }).click();
  await page.getByRole('button', { name: 'sort_title', exact: true }).click();
  const cards = page.locator('[data-group-album-id]');
  const names = () =>
    cards.evaluateAll((nodes) =>
      nodes.map((n) => ['Alpha', 'Middle', 'Zulu'].find((name) => n.textContent?.includes(name))),
    );
  await expect.poll(names).toEqual(['Alpha', 'Middle', 'Zulu']);
  await cards.nth(1).dragTo(cards.first());
  await expect.poll(names).toEqual(['Middle', 'Alpha', 'Zulu']);
  await expect(page.getByRole('button', { name: 'sort_custom', exact: true })).toBeVisible();
  await page.reload();
  await expect.poll(names).toEqual(['Middle', 'Alpha', 'Zulu']);
  await page.getByRole('button', { name: 'sort_custom', exact: true }).click();
  await page.getByRole('button', { name: 'sort_recent', exact: true }).click();
});
