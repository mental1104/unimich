import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test.beforeEach(async ({ api, context, data }) => {
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
  api.on({ getForkLocalizedNames: () => ({ json: [] }), searchAssets: () => ({ json: data.searchAssets({}) }) });
  await context.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
});
test('ordinary album scope survives a new query and reload and can be removed', async ({ page, context, data }) => {
  const album = factory.album({ albumName: 'Autumn' });
  const asset = factory.asset({ ownerId: data.user.id });
  data.addAssets(asset);
  data.addAlbums(album).addToAlbum(album.id, [asset]);
  await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders: [], presets: [] } }));
  await context.route('**/api/fork/search/unified', (r) =>
    r.fulfill({ json: { assets: { items: [] }, albums: { items: [] }, phase: 'text', semanticStatus: 'disabled' } }),
  );
  await context.addInitScript(
    ({ user, id }) => {
      if (location.protocol.startsWith('http')) {
        const prefix = 'immich.browse.' + user + '.album:' + id + '.';
        localStorage.setItem(prefix + 'media', 'IMAGE');
        localStorage.setItem(prefix + 'ratings', '5,4');
        localStorage.setItem(prefix + 'albumFilter', 'favorite');
      }
    },
    { user: data.user.id, id: album.id },
  );
  await page.goto(Route.viewAlbum(album));
  const badge = page.getByRole('search').getByRole('button', { name: 'search_remove_scope' });
  await expect(badge).toContainText('Autumn');
  const input = page.locator('#main-search-bar:visible');
  for (const text of ['sunset', 'leaves']) {
    await input.fill(text);
    const request = page.waitForRequest('**/api/fork/search/unified');
    await input.press('Enter');
    const requestBody = await request;
    expect(requestBody.postDataJSON()).toMatchObject({
      query: text,
      forkAlbumBrowse: { media: 'IMAGE', ratings: '5,4', favorites: true },
      filter: { albumIds: { any: [album.id] } },
    });
  }
  await page.reload();
  await expect(badge).toContainText('Autumn');
  await expect(input).toHaveValue('leaves');
  const globalRequest = page.waitForRequest('**/api/fork/search/unified');
  await badge.click();
  const globalRequestBody = await globalRequest;
  expect(globalRequestBody.postDataJSON().forkAlbumBrowse).toBeUndefined();
  expect(globalRequestBody.postDataJSON().filter?.albumIds).toBeUndefined();
  await expect(badge).toHaveCount(0);
  await page.goBack();
  await expect(badge).toContainText('Autumn');
});
test('smart album preserves its original conditions independently of further filters', async ({ page, context }) => {
  const preset = { id: crypto.randomUUID(), name: 'Japan', conditions: { city: 'Kyoto' } };
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  await context.route('**/api/fork/search/unified', (r) =>
    r.fulfill({ json: { assets: { items: [] }, albums: { items: [] }, phase: 'text', semanticStatus: 'disabled' } }),
  );
  await page.goto(Route.savedSearches({ ruleId: preset.id }));
  await expect(page.getByRole('search').getByRole('button', { name: 'search_remove_scope' })).toContainText('Japan');
  const input = page.locator('#main-search-bar:visible');
  await input.fill('temple');
  const request = page.waitForRequest('**/api/fork/search/unified');
  await input.press('Enter');
  const requestBody = await request;
  expect(requestBody.postDataJSON()).toMatchObject({ query: 'temple', filter: { city: { eq: 'Kyoto' } } });
  const conflict = page.waitForRequest('**/api/fork/search/unified');
  await page.goto(Route.search({ query: 'temple', city: 'Tokyo' }, 'rule:' + preset.id));
  const conflictBody = await conflict;
  expect(conflictBody.postDataJSON().filter).toMatchObject({
    city: { eq: 'Kyoto' },
    or: [{ city: { eq: 'Tokyo' } }],
  });
});

test('intersects two text searches across pages before displaying assets', async ({ page, context, data }) => {
  const preset = { id: crypto.randomUUID(), name: 'Trees', conditions: { query: { value: 'trees', type: 'smart' } } };
  const outside = factory.asset({ ownerId: data.user.id }),
    inside = factory.asset({ ownerId: data.user.id });
  data.addAssets([outside, inside]);
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  await context.route('**/api/fork/search/unified', (r) => {
    const { query, unifiedCursor } = r.request().postDataJSON();
    const items = unifiedCursor ? [inside] : query === 'trees' ? [] : [outside];
    return r.fulfill({
      json: {
        assets: { items, nextCursor: unifiedCursor ? null : 'next' },
        albums: { items: [] },
        phase: 'text',
        semanticStatus: 'disabled',
      },
    });
  });
  await page.goto(Route.search({ query: 'green' }, 'rule:' + preset.id));
  await expect(page.locator(`[data-thumbnail-focus-container][data-asset="${inside.id}"]`)).toBeVisible();
  await expect(page.locator(`[data-thumbnail-focus-container][data-asset="${outside.id}"]`)).toHaveCount(0);
});

test('keeps every saved filename prefix when adding metadata filters', async ({ page, context, api }) => {
  const preset = {
    id: crypto.randomUUID(),
    name: 'Games',
    conditions: { fileName: { operator: 'startsWith', values: ['GameA', 'GameB'] } },
  };
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  const request = page.waitForRequest('**/api/search/metadata');
  await page.goto(Route.search({ filter: { iso: { gte: 800 } } }, 'rule:' + preset.id));
  const sent = await request;
  expect(sent.postDataJSON().filter.or).toEqual(
    ['GameA', 'GameB'].map((startsWith) => ({ originalFileName: { startsWith }, iso: { gte: 800 } })),
  );
  expect(api.searchAssets).toHaveBeenCalled();
});
