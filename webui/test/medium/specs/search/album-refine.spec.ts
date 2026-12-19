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

test('timeline exclusions combine ordinary and smart albums without filtering album pages', async ({
  page,
  context,
  data,
}) => {
  const album = factory.album({ albumName: 'Winter' });
  const photo = factory.asset({ ownerId: data.user.id });
  data.addAssets(photo).addAlbums(album).addToAlbum(album.id, [photo]);
  const preset = { id: crypto.randomUUID(), name: 'Japan', conditions: { city: 'Kyoto' } };
  const keys = new Set<string>();
  await context.route('**/api/fork/album-categories', (r) =>
    r.fulfill({ json: { categories: [], groups: [], timelineExclusions: [...keys] } }),
  );
  await context.route('**/api/fork/album-categories/timeline-exclusion', (r) => {
    const { key, enabled } = r.request().postDataJSON();
    if (enabled) keys.add(key);
    else keys.delete(key);
    return r.fulfill({ status: 204 });
  });
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  await context.route('**/api/fork/search-presets', (r) => r.fulfill({ json: [preset] }));
  const scopes: unknown[] = [];
  await context.route('**/api/fork/timeline/buckets**', (r) => {
    scopes.push(r.request().postDataJSON());
    return r.fulfill({ json: [] });
  });
  for (const path of [Route.viewAlbum(album), Route.savedSearches({ ruleId: preset.id })]) {
    await page.goto(path);
    await page.getByRole('button', { name: 'album_exclude', exact: true }).click();
    await expect(page.getByRole('button', { name: 'album_excluded', exact: true })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
  }
  expect([...keys]).toEqual([album.id, 'smart:' + preset.id]);
  expect(scopes).toEqual([]);
  const person = crypto.randomUUID();
  await context.route('**/api/fork/browse-preferences/people-timeline?*', (r) =>
    r.fulfill({ json: { [person]: 'true' } }),
  );
  const expected = { albumIds: [album.id], rules: [{ city: 'Kyoto' }, { filter: { personIds: { any: [person] } } }] };
  for (const path of [Route.photos(), Route.videos()]) {
    const count = scopes.length;
    await page.goto(path);
    await expect.poll(() => scopes.length).toBeGreaterThan(count);
    expect(scopes.at(-1)).toMatchObject(expected);
  }
  await context.route('**/api/search/random*', (r) => r.fulfill({ json: [] }));
  const random = page.waitForRequest('**/api/search/random*');
  await page.goto(Route.randomPhotos());
  const request = await random;
  expect(request.postDataJSON().forkExclusions).toMatchObject(expected);
  await page.goto(Route.viewAlbum(album));
  await page.getByRole('button', { name: 'album_excluded', exact: true }).click();
  await expect(page.getByRole('button', { name: 'album_exclude', exact: true })).toHaveAttribute(
    'aria-pressed',
    'false',
  );
  expect([...keys]).toEqual(['smart:' + preset.id]);
});

test('excluded album stays openable and the month request uses the same exclusions as its count', async ({
  api,
  app,
  page,
  context,
  data,
}) => {
  const album = factory.album({ albumName: 'Winter' });
  const hidden = factory.asset({ ownerId: data.user.id });
  const visible = factory.asset({ ownerId: data.user.id });
  const ordinary = factory.album({ albumName: 'Other' });
  data
    .addAssets([hidden, visible])
    .addAlbums([album, ordinary])
    .addToAlbum(album.id, [hidden])
    .addToAlbum(ordinary.id, [visible]);
  const scope = { albumIds: [album.id] };
  await context.route('**/api/fork/album-categories', (r) =>
    r.fulfill({ json: { categories: [], groups: [], timelineExclusions: [album.id] } }),
  );
  await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders: [], presets: [] } }));
  const requests: unknown[] = [];
  await context.route('**/api/fork/timeline/**', (r) => {
    const url = new URL(r.request().url());
    const month = url.searchParams.get('timeBucket');
    requests.push(r.request().postDataJSON());
    const filter = { albumId: ordinary.id };
    return r.fulfill({ json: month ? data.timeBucket(month, filter) : data.timeBuckets(filter) });
  });
  await page.goto(Route.photos());
  await expect(app.timeline.thumbnail(visible)).toBeVisible();
  await expect(app.timeline.thumbnail(hidden)).toHaveCount(0);
  expect(requests).toEqual([scope, scope]);
  await page.goto(Route.viewAlbum(album));
  await expect(app.timeline.thumbnail(hidden)).toBeVisible();
  api.on({ searchRandom: () => ({ json: [] }) });
  await page.goto(Route.randomPhotos());
  await expect.poll(() => api.searchRandom.calls.at(-1)?.body).toMatchObject({ forkExclusions: scope });
  expect(api.searchRandom).toHaveBeenCalledWith({ body: expect.objectContaining({ forkExclusions: scope }) });
});

test('a folder at any depth uses the same path boundary in smart albums and timeline exclusions', async ({
  context,
  page,
  data,
}) => {
  const preset = {
    id: crypto.randomUUID(),
    name: 'Snipaste',
    conditions: { directory: { path: '/**/snipaste', recursive: true } },
  };
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  await context.route('**/api/fork/search-presets', (r) => r.fulfill({ json: [preset] }));
  await context.route('**/api/fork/album-categories', (r) =>
    r.fulfill({ json: { categories: [], groups: [], timelineExclusions: ['smart:' + preset.id] } }),
  );
  await context.route('**/api/fork/timeline/buckets**', (r) => r.fulfill({ json: [] }));
  const photo = factory.asset({ ownerId: data.user.id, exifInfo: { rating: 2 } });
  data.addAssets(photo);
  const album = page.waitForRequest('**/api/search/metadata');
  await page.goto(Route.savedSearches({ ruleId: preset.id }));
  const request = await album;
  const path = { startsWith: '%/snipaste/' };
  expect(request.postDataJSON().filter.originalPath).toEqual(path);
  expect(request.postDataJSON()).not.toHaveProperty('forkAlbumBrowse.ratings');
  await expect(page.locator('[data-thumbnail-focus-container]').first()).toHaveAttribute('data-asset', photo.id);
  expect(request.postDataJSON().filter.visibility).toEqual({ in: ['timeline', 'archive'] });
  const timeline = page.waitForRequest('**/api/fork/timeline/buckets**');
  await page.goto(Route.photos());
  const buckets = await timeline;
  expect(buckets.postDataJSON().rules[0].filter.originalPath).toEqual(path);
});

test('smart albums exclude hidden people in covers, browsing and scoped search without replacing the pinned cover', async ({
  page,
  context,
  api,
  data,
}) => {
  const hidden = crypto.randomUUID();
  const first = factory.asset({ ownerId: data.user.id });
  const second = factory.asset({ ownerId: data.user.id });
  data.addAssets([first, second]);
  const preset = { id: crypto.randomUUID(), name: 'Kyoto', conditions: { city: 'Kyoto' }, coverAssetId: first.id };
  let exclude = true;
  await context.route('**/api/fork/browse-preferences/people-timeline?*', (r) =>
    r.fulfill({ json: { [hidden]: String(exclude) } }),
  );
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  const writes: string[] = [];
  await context.route('**/api/fork/search-presets/*/cover', (r) => {
    writes.push(r.request().method());
    return r.fulfill({ status: 204 });
  });
  const filter = { city: { eq: 'Kyoto' }, personIds: { none: [hidden] } };
  let checked = false,
    drawn = false;
  api.on({
    searchAssets: ({ body }) => {
      if (exclude) expect(body.filter).toMatchObject(filter);
      else expect(body.filter?.personIds).toBeUndefined();
      const result = data.searchAssets({});
      if (body.size === 1) {
        if (body.filter?.id?.eq === first.id) checked = true;
        else drawn = true;
      }
      const items = body.filter?.id?.eq ? [] : [second];
      return { json: { ...result, assets: { ...result.assets, items, total: items.length, count: items.length } } };
    },
  });
  await page.goto(Route.albums());
  await expect.poll(() => checked && drawn).toBe(true);
  await page.goto(Route.savedSearches({ ruleId: preset.id }));
  await expect.poll(() => api.searchAssets.calls.at(-1)?.body).toMatchObject({ page: 1, filter });
  await context.route('**/api/fork/search/unified', (r) =>
    r.fulfill({ json: { assets: { items: [] }, albums: { items: [] }, phase: 'text', semanticStatus: 'disabled' } }),
  );
  const request = page.waitForRequest('**/api/fork/search/unified');
  await page.goto(Route.search({ query: 'temple' }, 'rule:' + preset.id));
  const scopedRequest = await request;
  expect(scopedRequest.postDataJSON()).toMatchObject({ query: 'temple', filter });
  exclude = false;
  await page.goto(Route.savedSearches({ ruleId: preset.id }));
  await expect.poll(() => api.searchAssets.calls.at(-1)?.body).toMatchObject({ city: 'Kyoto', page: 1 });
  expect(writes).toEqual([]);
});
