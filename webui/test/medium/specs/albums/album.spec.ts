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

test('cancelling the asset picker keeps the new album', async ({ page, data, api, app }) => {
  data.addTimeline({ years: 1 });
  await page.goto(Route.albums());

  await app.albums.createAlbumButton.click();
  await page.waitForURL(/\/albums\/[0-9a-f-]+/);
  expect(api.createAlbum).toHaveBeenCalled();

  await app.album.selectPhotosButton.click();
  await app.timeline.selectionBar.closeButton.click();

  await page.reload();
  await expect(app.album.selectPhotosButton).toBeVisible();
  expect(api.deleteAlbum).not.toHaveBeenCalled();
});

test('removing an asset updates the summary and closes the gap in the timeline', async ({ page, data, api, app }) => {
  // Keep both date groups in view so automatic scrolling does not change viewport coordinates.
  await page.setViewportSize({ width: 1440, height: 1100 });
  const [first, second] = [
    factory.asset({ fileCreatedAt: '2026-06-20T12:00:00.000Z' }),
    factory.asset({ fileCreatedAt: '2026-06-10T12:00:00.000Z' }),
  ];
  data.addAssets([first, second]);
  const album = factory.album();
  data.addAlbums(album).addToAlbum(album.id, [first, second]);
  await page.goto(Route.viewAlbum({ id: album.id }));
  await expect(app.album.summary).toContainText('Jun 10 – 20, 2026');
  const firstPosition = await app.timeline.position(first);

  await app.timeline.select(first);
  await app.timeline.selectionBar.removeFromAlbum();

  await expect(app.timeline.thumbnail(first)).toHaveCount(0);
  await expect.poll(() => app.timeline.position(second)).toEqual(firstPosition);
  await expect(app.album.summary).toContainText('Jun 10, 2026');
  expect(api.removeAssetFromAlbum).toHaveBeenCalledWith({ params: { id: album.id }, body: { ids: [first.id] } });
});

test('map stays open after viewing an asset from a marker and going back', async ({ page, data, app }) => {
  const asset = factory.asset({
    exifInfo: { latitude: 38.97, longitude: -109.71, city: 'Thompson Springs', country: 'United States' },
  });
  data.addAssets(asset);
  const album = factory.album({ albumName: 'Map Test Album' });
  data.addAlbums(album).addToAlbum(album.id, [asset]);
  await page.goto(Route.viewAlbum({ id: album.id }));

  await app.album.mapButton.click();
  await expect(app.album.mapDialog).toBeVisible();
  await app.album.mapMarkers.first().click({ force: true });

  await expect(app.viewer.root).toBeVisible();
  await app.viewer.backButton.click();

  await expect(app.viewer.root).not.toBeVisible();
  await expect(app.album.mapDialog).toBeVisible();
});

test('album ratings filter both monthly totals and files and can be reset', async ({ page, data, app }) => {
  const asset = factory.asset();
  const album = factory.album({ albumName: 'Summer' });
  data.addAssets([asset]).addAlbums(album).addToAlbum(album.id, [asset]);
  const queries = new Map<string, URLSearchParams>();
  page.on('request', (request) => {
    const url = new URL(request.url());
    if (url.pathname.startsWith('/api/timeline/') && url.searchParams.get('albumId') === album.id) {
      queries.set(url.pathname, url.searchParams);
    }
  });
  await page.goto(Route.viewAlbum({ id: album.id }));
  await expect(app.timeline.thumbnail(asset)).toBeVisible();
  const group = page.getByRole('group', { name: 'rating', exact: true });
  await expect(group.locator('[aria-pressed=true]')).toHaveCount(4);
  const check = async (value: string | null) => {
    for (const path of ['/api/timeline/buckets', '/api/timeline/bucket']) {
      await expect.poll(() => queries.get(path)?.get('albumRatings')).toBe(value);
    }
  };
  await check('5,4,3,0');
  await group.getByRole('button').nth(3).click();
  await check('5,4,3,0,2');
  await group.getByText('all', { exact: true }).click();
  await check(null);
  await group.getByText('reset', { exact: true }).click();
  await check('5,4,3,0');
});

test('regular albums ignore old likes and persist personal favorites', async ({ page, data }) => {
  const album = factory.album();
  const asset = factory.asset({ ownerId: data.user.id, isFavorite: true });
  data.addAssets([asset]).addAlbums(album).addToAlbum(album.id, [asset]);
  await page.addInitScript((key) => {
    if (location.protocol.startsWith('http') && !localStorage.getItem(key)) localStorage.setItem(key, 'mine');
  }, `immich.browse.${data.user.id}.album:${album.id}.albumFilter`);
  const queries: URLSearchParams[] = [];
  page.on('request', (request) => {
    const url = new URL(request.url());
    if (url.pathname === '/api/timeline/buckets' && url.searchParams.get('albumId') === album.id)
      queries.push(url.searchParams);
  });
  await page.goto(Route.viewAlbum(album));
  const bar = page.getByRole('region', { name: 'album_asset_filters' });
  await expect(bar.getByText(/album_filter_.*likes/)).toHaveCount(0);
  const favorites = bar.getByRole('button', { name: 'album_filter_favorites' });
  await expect(favorites).toHaveAttribute('aria-pressed', 'false');
  await favorites.click();
  await expect.poll(() => queries.at(-1)?.get('isFavorite')).toBe('true');
  expect(queries.at(-1)?.get('userId')).toBe(data.user.id);
  await page.reload();
  await expect(favorites).toHaveAttribute('aria-pressed', 'true');
  await favorites.click();
  await expect.poll(() => queries.at(-1)?.has('isFavorite')).toBe(false);
  expect(queries.some((query) => query.has('albumLike'))).toBe(false);
});

test('switches album thumbnails to a uniform square grid and remembers the layout', async ({
  page,
  data,
  app,
}, info) => {
  const assets = Array.from({ length: 13 }, (_, i) =>
    factory.asset({
      width: i % 2 ? 800 : 1600,
      height: i % 2 ? 1600 : 800,
      ownerId: data.user.id,
      fileCreatedAt: '2026-06-20T12:00:00.000Z',
    }),
  );
  data.addAssets(assets);
  const album = factory.album();
  data.addAlbums(album).addToAlbum(album.id, assets);
  await page.goto(Route.viewAlbum({ id: album.id }));
  const toggle = page.getByRole('button', { name: 'album_square_thumbnails' });
  await expect(toggle).toHaveAttribute('aria-pressed', 'false');
  const geometry = () => app.timeline.thumbnail(assets[0]).evaluate((el) => [el.clientWidth, el.clientHeight]);
  await expect(app.timeline.thumbnail(assets[0])).toBeVisible();
  await toggle.click();
  await expect
    .poll(async () => {
      const sizes = await Promise.all(
        assets.map((a) => app.timeline.thumbnail(a).evaluate((el) => [el.clientWidth, el.clientHeight])),
      );
      return new Set(sizes.flat()).size;
    })
    .toBe(1);
  await page.screenshot({ path: info.outputPath('square.png'), animations: 'disabled' });
  await page.reload();
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(async () => new Set(await geometry()).size).toBe(1);
  await toggle.click();
  await expect.poll(async () => new Set(await geometry()).size).toBe(2);
});

test('ordinary album back button stays left of a long title and returns to the same group', async ({ page, data }) => {
  const album = factory.album({ albumName: 'Summer trip '.repeat(12), customGroupName: 'Travel' });
  data.addAlbums(album);
  const scope = '?category=default&group=Travel';
  await page.goto(Route.viewAlbum({ id: album.id }) + scope);
  const back = page.getByRole('button', { name: 'go_back', exact: true });
  const title = page.getByTitle('edit_title');
  for (const width of [1440, 900, 390]) {
    await page.setViewportSize({ width, height: 800 });
    await expect(back).toBeInViewport({ ratio: 1 });
    await expect(title).toBeVisible();
    expect((await title.boundingBox())!.height).toBeLessThanOrEqual(64);
    const buttonBox = (await back.boundingBox())!;
    expect(buttonBox.x + buttonBox.width).toBeLessThanOrEqual((await title.boundingBox())!.x);
  }
  await back.click();
  await expect(page).toHaveURL(Route.albums() + scope);
  await expect(page.getByTestId('album-card')).toHaveCount(1);
});

test('filters regular and smart albums by media and restores empty albums', async ({ page, data, context }) => {
  const photo = factory.asset();
  const video = factory.asset({ type: AssetTypeEnum.Video });
  data.addAssets([photo, video]);
  const [photos, videos, mixed, empty] = ['Stills', 'Clips', 'Both', 'Empty'].map((albumName) =>
    factory.album({ albumName }),
  );
  data.addAlbums([photos, videos, mixed, empty]);
  data.addToAlbum(photos.id, [photo]).addToAlbum(videos.id, [video]).addToAlbum(mixed.id, [photo, video]);
  const smart = { id: crypto.randomUUID(), name: 'Movies', conditions: { mediaType: 'video' }, coverAssetId: video.id };
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [smart] } }),
  );
  let calls = 0;
  await context.route('**/api/search/statistics', (r) => {
    calls++;
    return r.fulfill({ json: { total: 1 } });
  });
  let batches = 0;
  await context.route('**/api/fork/albums/media', (r) => {
    batches++;
    const queries = r.request().postDataJSON();
    expect(queries).toHaveLength(4);
    return r.fulfill({
      json: queries.map(({ filter, type }: { filter?: { albumIds: { any: string[] } }; type?: string }) => {
        const id = filter?.albumIds.any[0];
        return {
          image: id === photos.id || id === mixed.id,
          video: id === videos.id || id === mixed.id || type === 'VIDEO',
        };
      }),
    });
  });
  await page.goto(Route.albums());
  const bar = page.getByRole('group', { name: 'media_type', exact: true });
  const cards = page.locator('[data-group-album-id]');
  await expect(cards).toHaveCount(5);
  await cards.filter({ hasText: 'Movies' }).scrollIntoViewIfNeeded();
  await expect(cards.filter({ hasText: 'Movies' }).getByTestId('album-total')).toHaveText('1');
  expect(calls).toBe(1);
  await bar.getByText('videos', { exact: true }).click();
  await expect(cards).toHaveCount(3);
  await expect(cards.filter({ hasText: 'Clips' })).toHaveCount(1);
  await expect(cards.filter({ hasText: 'Both' })).toHaveCount(1);
  await expect(cards.filter({ hasText: 'Movies' })).toHaveCount(1);
  await bar.getByText('photos', { exact: true }).click();
  await expect(cards).toHaveCount(2);
  await expect(cards.filter({ hasText: 'Stills' })).toHaveCount(1);
  await expect(cards.filter({ hasText: 'Both' })).toHaveCount(1);
  await bar.getByText('all', { exact: true }).click();
  await expect(cards).toHaveCount(5);
  // 媒体筛选不能让保留的卡片再播放拖动排序动画。
  await bar.getByText('videos', { exact: true }).click();
  await expect(cards).toHaveCount(3);
  expect(await cards.evaluateAll((items) => items.flatMap((item) => item.getAnimations()).length)).toBe(0);
  expect(batches).toBe(1);
  expect(calls).toBe(1);
});

test('distinguishes failed media checks from an empty result and retries', async ({ page, data, context, logger }) => {
  const photo = factory.asset();
  const album = factory.album({ albumName: 'Stills' });
  data.addAssets(photo);
  data.addAlbums(album).addToAlbum(album.id, [photo]);
  let failed = true;
  await context.route('**/api/fork/albums/media', (r) =>
    r.fulfill(failed ? { status: 503, json: {} } : { json: [{ image: true, video: false }] }),
  );
  await page.goto(Route.albums());
  await expect(page.getByTestId('album-card')).toHaveCount(1);
  await page.getByRole('group', { name: 'media_type', exact: true }).getByText('videos').click();
  await expect(page.getByText('album_media_failed')).toBeVisible();
  expect(logger.error).toHaveBeenCalledWith(/503/);
  failed = false;
  await page.getByRole('button', { name: 'retry', exact: true }).click();
  await expect(page.getByText('no_results', { exact: true })).toBeVisible();
  await expect(page.getByTestId('album-card')).toHaveCount(0);
});

test('manual album keeps metadata controls behind details', async ({ page, data, api, app }) => {
  await page.setViewportSize({ width: 2560, height: 1000 });
  const photo = factory.asset();
  const album = factory.album({ albumName: 'Summer trip', description: '' });
  data.addAssets(photo).addAlbums(album).addToAlbum(album.id, [photo]);
  await page.goto(Route.viewAlbum({ id: album.id }));
  await expect(app.timeline.thumbnail(photo)).toBeVisible();
  const toggle = page.getByRole('button', { name: 'details', exact: true });
  const tags = page.getByPlaceholder('search_tags');
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await expect(tags).toHaveCount(0);
  await expect(page.getByText('album_filter_result_count')).toHaveCount(0);
  await toggle.click();
  await expect(tags).toBeVisible();
  expect((await tags.boundingBox())!.width).toBeLessThan(500);
  await page.getByPlaceholder('add_a_description').fill('Summer');
  await toggle.click();
  await expect(tags).toHaveCount(0);
  await expect.poll(() => api.updateAlbumInfo).toHaveBeenCalled();
  expect(api.updateAlbumInfo).toHaveBeenCalledWith({ params: { id: album.id }, body: { description: 'Summer' } });
  await page.setViewportSize({ width: 390, height: 844 });
  await toggle.click();
  await expect(tags).toBeInViewport();
  await expect(page.getByPlaceholder('add_a_description')).toHaveValue('Summer');
});

test('keeps a grouped smart album containing one video through all media tabs', async ({ page, data, context }) => {
  const photo = factory.asset();
  data.addAssets(photo);
  const anyOf = [
    { directory: { path: '/games/example', recursive: false }, mediaType: 'video' },
    { directory: { path: '/**/example', recursive: true }, make: 'console', mediaType: 'image' },
    {
      fileName: { operator: 'endsWith', values: ['_s.jpg', '_s.mp4'] },
      directory: { path: '/**/example', recursive: true },
    },
  ];
  const smart = { id: crypto.randomUUID(), name: 'Example', conditions: { anyOf }, coverAssetId: photo.id };
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [smart] } }),
  );
  let calls = 0;
  await context.route('**/api/search/statistics', (r) => r.fulfill({ json: { total: 3 } }));
  await context.route('**/api/fork/albums/media', (r) => {
    const [{ filter }] = r.request().postDataJSON();
    expect(filter.forkGroups.any).toEqual(anyOf);
    expect(filter.type).toBeUndefined();
    calls++;
    return r.fulfill({ json: [{ image: true, video: true }] });
  });
  await page.goto(Route.albums());
  const bar = page.getByRole('group', { name: 'media_type', exact: true });
  const card = page.locator('[data-group-album-id]').filter({ hasText: 'Example' });
  await expect(card.getByTestId('album-total')).toHaveText('3');
  for (const tab of ['videos', 'photos', 'all', 'videos']) {
    await bar.getByText(tab, { exact: true }).click();
    await expect.poll(() => calls).toBe(1);
    await expect(card.getByTestId('album-total')).toHaveText('3');
    await expect(page.getByText('album_media_failed')).toHaveCount(0);
  }
});
