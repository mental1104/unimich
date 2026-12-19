import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AssetTypeEnum } from '@immich/sdk';

test.beforeEach(async ({ api, context }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await context.route('**/api/fork/search-presets/catalog', (route) =>
    route.fulfill({ json: { folders: [], presets: [] } }),
  );
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
});

test('flat view keeps selected group while opening and closing a photo', async ({ page, context, data, app }) => {
  const a = factory.album({ customGroupName: 'North', albumName: 'A' });
  const b = factory.album({ customGroupName: 'North', albumName: 'B' });
  const c = factory.album({ customGroupName: 'South', albumName: 'C' });
  for (const album of [a, b, c]) data.addAlbums(album);
  const photo = factory.asset({ ownerId: data.user.id });
  data.addAssets([photo]);
  const requests: string[][] = [];
  const ratings: (string | undefined)[] = [];
  await context.route('**/api/fork/search/collection', (r) => {
    requests.push(r.request().postDataJSON().albumIds.sort());
    ratings.push(r.request().postDataJSON().albumRatings);
    return r.fulfill({ json: { items: [photo], total: 1, hasNext: false } });
  });
  await page.goto(Route.albums());
  await page.getByRole('button', { name: /^North / }).click();
  await page.getByRole('button', { name: 'album_flat_view' }).click();
  const thumb = page.locator(`[data-thumbnail-focus-container][data-asset="${photo.id}"]`);
  await expect(thumb).toBeVisible();
  expect(requests.at(-1)).toEqual([a.id, b.id].sort());
  const square = page.getByRole('button', { name: 'album_square_thumbnails', exact: true });
  await square.click();
  await expect(square).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(() => thumb.evaluate((el) => el.clientWidth - el.clientHeight)).toBe(0);
  await square.click();
  const group = page.getByRole('group', { name: 'rating', exact: true });
  await expect(group.locator('[aria-pressed=true]')).toHaveCount(4);
  expect(ratings.at(-1)).toBe('5,4,3,0');
  await group.getByText('all', { exact: true }).click();
  await expect.poll(() => ratings.at(-1)).toBeUndefined();
  await group.getByText('reset', { exact: true }).click();
  await expect.poll(() => ratings.at(-1)).toBe('5,4,3,0');
  await group.getByRole('button').nth(5).click();
  await expect.poll(() => ratings.at(-1)).toBe('5,4,3');
  expect(requests.at(-1)).toEqual([a.id, b.id].sort());
  await thumb.click();
  await expect(page).toHaveURL(Route.albums() + '/photos/' + photo.id);
  await app.viewer.waitForAsset(photo);
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(Route.albums() + '?category=default&group=North');
  await expect(thumb).toBeVisible();
  await page.getByRole('button', { name: /^South / }).click();
  await page.getByRole('button', { name: 'album_flat_view' }).click();
  await expect.poll(() => requests.at(-1)).toEqual([c.id]);
});

test('flat photos reshuffle independently of album sorting and keep the current filters', async ({
  page,
  context,
  data,
}) => {
  const album = factory.album();
  data.addAlbums(album);
  const photo = factory.asset({ ownerId: data.user.id });
  data.addAssets([photo]);
  const requests: { shuffleSeed?: number; albumIds: string[]; albumRatings: string }[] = [];
  await context.route('**/api/fork/search/collection', (r) => {
    requests.push(r.request().postDataJSON());
    return r.fulfill({ json: { items: [photo], total: 1, hasNext: false } });
  });
  await page.goto(Route.albums());
  await page.getByRole('button', { name: 'album_flat_view' }).click();
  await expect.poll(() => requests.length).toBe(1);
  expect(requests[0].shuffleSeed).toBeUndefined();
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  await button('newest_first').click();
  await button('oldest_first').click();
  await expect.poll(() => requests.at(-1)).toMatchObject({ oldest: true });
  await expect(button('oldest_first')).toHaveCount(1);
  await button('oldest_first').click();
  await button('shuffle').click();
  await expect.poll(() => requests.at(-1)?.shuffleSeed).toEqual(expect.any(Number));
  const seed = requests.at(-1)?.shuffleSeed;
  await expect(button('shuffle')).toHaveCount(1);
  await button('shuffle').click();
  await button('shuffle').last().click();
  await expect.poll(() => requests.at(-1)?.shuffleSeed).not.toEqual(seed);
  expect(requests.at(-1)).toMatchObject({
    albumIds: [album.id],
    albumRatings: '5,4,3,0',
    shuffleSeed: expect.any(Number),
  });
  await expect(button('shuffle')).toHaveCount(1);
  await button('shuffle').click();
  await button('newest_first').click();
  await expect.poll(() => requests.at(-1)?.shuffleSeed).toBeUndefined();
});

test('pending combines ordinary filters and every text and semantic page', async ({ context, page, data }) => {
  const photo = factory.asset({ ownerId: data.user.id });
  const video = factory.asset({ ownerId: data.user.id, type: AssetTypeEnum.Video });
  data.addAssets([photo, video]);
  const ids = [crypto.randomUUID(), crypto.randomUUID()];
  // 展示偏好不改变待整理排除条件。
  await context.route('**/api/fork/browse-preferences/smart-hidden**', (r) =>
    r.fulfill({ json: { a: 'true', b: 'true' } }),
  );
  await context.route('**/api/fork/search-presets', (r) =>
    r.fulfill({
      json: [
        { id: 'a', conditions: { isFavorite: true } },
        { id: 'b', folderId: 'folder', conditions: { query: { type: 'smart', value: 'test' } } },
      ],
    }),
  );
  await context.route('**/api/fork/search/unified', (r) => {
    const last = !!r.request().postDataJSON().unifiedCursor;
    return r.fulfill({
      json: {
        assets: { items: [{ id: ids[last ? 1 : 0] }], nextCursor: last ? null : 'next' },
        phase: last ? 'semantic' : 'text',
        semanticStatus: 'ready',
      },
    });
  });
  let request;
  await context.route('**/api/fork/search/collection', (r) => {
    request = r.request().postDataJSON();
    return r.fulfill({ json: { items: [photo, video], total: 2, hasNext: false } });
  });
  await page.goto(Route.pendingAlbums());
  await expect(page.locator('[data-thumbnail-focus-container]')).toHaveCount(2);
  expect(request).toMatchObject({
    rules: [{ isFavorite: true }, { filter: { rating: { notIn: [5, 4, 3] } } }],
    excludedIds: ids,
    page: 1,
  });
});

test('pending renders before counting and retries the total without reloading assets', async ({
  context,
  page,
  data,
  logger,
}) => {
  const items = Array.from({ length: 100 }, () => factory.asset({ ownerId: data.user.id }));
  data.addAssets(items);
  await context.route('**/api/fork/search-presets', (route) =>
    route.fulfill({ json: [{ id: 'one', conditions: { isFavorite: true } }] }),
  );
  let counts = 0;
  let firstPages = 0;
  let release!: () => void;
  const pending = new Promise<void>((resolve) => {
    release = resolve;
  });
  await context.route('**/api/fork/search/collection', async (route) => {
    const body = route.request().postDataJSON();
    expect(body.rules).toMatchObject([{ isFavorite: true }, { filter: { rating: { notIn: [5, 4, 3] } } }]);
    if (body.mode === 'count') {
      counts++;
      if (counts === 1) {
        await pending;
        return route.fulfill({ status: 503 });
      }
      return route.fulfill({ json: { total: 123 } });
    }
    expect(body.mode).toBe('page');
    if (body.page === 1) firstPages++;
    return route.fulfill({ json: { items: body.page === 1 ? items : [], hasNext: body.page === 1 } });
  });
  await page.goto(Route.pendingAlbums());
  const photo = page.locator('[data-thumbnail-focus-container]').first();
  try {
    await expect(photo).toBeVisible();
    await expect(page.getByText('pending_count_loading')).toBeVisible();
  } finally {
    release();
  }
  await expect(page.getByText('pending_count_error', { exact: false })).toBeVisible();
  expect(logger.error).toHaveBeenCalledWith(/503/);
  await expect(photo).toBeVisible();
  await page.getByRole('button', { name: 'retry', exact: true }).click();
  await expect(page.getByText('pending_albums_description')).toBeVisible();
  expect(firstPages).toBe(1);
  expect(counts).toBe(2);
});

test('pending rating switches include unrated, all and reset', async ({ page, context }) => {
  await context.route('**/api/fork/search-presets', (route) => route.fulfill({ json: [] }));
  const rules: unknown[] = [];
  await context.route('**/api/fork/search/collection', (route) => {
    const body = route.request().postDataJSON();
    rules.push(body.rules);
    return route.fulfill({ json: { items: [], hasNext: false } });
  });
  await page.goto(Route.pendingAlbums());
  const group = page.getByRole('group', { name: 'rating' });
  const buttons = group.getByRole('button');
  const defaults = [{ filter: { rating: { notIn: [5, 4, 3] } } }];
  await expect.poll(() => rules.at(-1)).toEqual(defaults);
  await expect(group.locator('[aria-pressed=true]')).toHaveCount(4);
  for (const i of [0, 1, 2]) await buttons.nth(i).click();
  await expect.poll(() => rules.at(-1)).toEqual([{ filter: { rating: { ne: null } } }]);
  await buttons.nth(5).click();
  await expect(group.locator('[aria-pressed=true]')).toHaveCount(0);
  await expect.poll(() => rules.at(-1)).toEqual([]);
  await buttons.nth(4).click();
  await expect
    .poll(() => rules.at(-1))
    .toEqual([{ filter: { rating: { notIn: [1] } } }, { filter: { rating: { eq: null } } }]);
  await group.getByText('all', { exact: true }).click();
  await expect.poll(() => rules.at(-1)).toEqual([]);
  await group.getByText('reset', { exact: true }).click();
  await expect.poll(() => rules.at(-1)).toEqual(defaults);
});
