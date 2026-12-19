import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

/** 关闭自动区域面板；真实地图组件使用夹具空底图与可控坐标，不依赖外部瓦片。 */
test.beforeEach(async ({ page, api }) => {
  test.setTimeout(60_000);
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.addInitScript(() => {
    if (location.protocol.startsWith('http')) {
      localStorage.setItem('immich.scene-stacks', 'false');
      localStorage.setItem('map-settings', JSON.stringify({ showAssetPanel: false }));
    }
  });
});

/** 点选深圳的小聚合点后，面板展开、浏览器resize和平移不能把另一个地点或全库照片加入选择。 */
test('cluster selection remains pinned across panel layout and map movement', async ({ page, data, api, app }) => {
  const assets = [
    factory.asset({
      ownerId: data.user.id,
      width: 800,
      height: 600,
      fileCreatedAt: '2026-05-01T12:00:00.000Z',
      exifInfo: { latitude: 22.54, longitude: 114.06 },
    }),
    factory.asset({
      ownerId: data.user.id,
      width: 800,
      height: 600,
      fileCreatedAt: '2026-05-01T12:00:00.000Z',
      exifInfo: { latitude: 22.5401, longitude: 114.0601 },
    }),
    factory.asset({
      ownerId: data.user.id,
      width: 800,
      height: 600,
      fileCreatedAt: '2026-05-01T12:00:00.000Z',
      exifInfo: { latitude: 22.54, longitude: 114.068 },
    }),
    factory.asset({
      ownerId: data.user.id,
      width: 800,
      height: 600,
      fileCreatedAt: '2026-05-01T12:00:00.000Z',
      exifInfo: { latitude: 30.66, longitude: 104.06 },
    }),
  ];
  data.addAssets(assets);
  api.on({
    getMapMarkers: () => ({
      json: assets.map((asset) => ({
        id: asset.id,
        city: null,
        state: null,
        country: null,
        lat: asset.exifInfo!.latitude!,
        lon: asset.exifInfo!.longitude!,
      })),
    }),
  });
  await page.goto(Route.map({ zoom: 14, lat: 22.54, lng: 114.06 }));
  await page.locator('.maplibregl-marker').getByText('2', { exact: true }).click();
  for (const asset of assets.slice(0, 2)) await expect(app.timeline.thumbnail(asset)).toBeVisible();
  await page.setViewportSize({ width: 1320, height: 900 });
  const canvas = page.locator('.maplibregl-canvas');
  const box = (await canvas.boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width / 2 - 100, box.y + box.height / 2, { steps: 12 });
  await page.mouse.up();
  await expect(page.locator('[data-thumbnail-focus-container][data-asset]')).toHaveCount(2);
  for (const asset of assets.slice(2)) await expect(app.timeline.thumbnail(asset)).toHaveCount(0);
  const sort = page.getByRole('combobox', { name: 'display_order' });
  await sort.selectOption('oldest');
  await expect.poll(() => api.getTimeBuckets.calls.at(-1)?.params?.order).toBe('asc');
  await page.route('**/api/fork/timeline/bucket?*', (r) =>
    r.fulfill({ json: data.timeBucket(assets[0].fileCreatedAt) }),
  );
  const selected = page.waitForRequest((r) => r.url().includes('timeBucket=random'));
  await sort.selectOption('random');
  const request = await selected;
  expect(request.postDataJSON().selectedIds.sort()).toEqual(
    assets
      .slice(0, 2)
      .map((a) => a.id)
      .sort(),
  );
  expect(new URL(request.url()).searchParams.has('bbox')).toBe(true);
  await expect(page.getByText('shuffle', { exact: true }).filter({ visible: true }).first()).toBeVisible();
  for (const asset of assets.slice(0, 2)) await expect(app.timeline.thumbnail(asset)).toBeVisible();
  for (const asset of assets.slice(2)) await expect(app.timeline.thumbnail(asset)).toHaveCount(0);
  expect(api.getTimeBuckets.calls.length).toBeGreaterThan(0);
  for (const call of api.getTimeBuckets.calls) {
    const [west, south, east, north] = call.params!.bbox!.split(',').map(Number);
    expect(east - west).toBeLessThan(0.001);
    expect(north - south).toBeLessThan(0.001);
  }
});

/** 显式区域浏览仍随地图大小变化更新，修复不能让原有查看视口照片功能失效。 */
test('explicit viewport selection continues following the map', async ({ page, data, api, app }) => {
  const assets = [
    factory.asset({
      ownerId: data.user.id,
      width: 800,
      height: 600,
      fileCreatedAt: '2026-05-01T12:00:00.000Z',
      exifInfo: { latitude: 22.54, longitude: 114.06 },
    }),
    factory.asset({
      ownerId: data.user.id,
      width: 800,
      height: 600,
      fileCreatedAt: '2026-05-01T12:00:00.000Z',
      exifInfo: { latitude: 22.5401, longitude: 114.0601 },
    }),
    factory.asset({
      ownerId: data.user.id,
      width: 800,
      height: 600,
      fileCreatedAt: '2026-05-01T12:00:00.000Z',
      exifInfo: { latitude: 22.54, longitude: 114.068 },
    }),
  ];
  data.addAssets(assets);
  api.on({
    getMapMarkers: () => ({
      json: assets.map((asset) => ({
        id: asset.id,
        city: null,
        state: null,
        country: null,
        lat: asset.exifInfo!.latitude!,
        lon: asset.exifInfo!.longitude!,
      })),
    }),
  });
  await page.goto(Route.map({ zoom: 14, lat: 22.54, lng: 114.06 }));
  await page.locator('.maplibregl-marker').getByText('2', { exact: true }).waitFor();
  await page.getByRole('button', { name: 'show_photos_in_area', exact: true }).click();
  for (const asset of assets) await expect(app.timeline.thumbnail(asset)).toBeVisible();
  const before = api.getTimeBuckets.calls.length;
  await page.setViewportSize({ width: 1250, height: 900 });
  await expect.poll(() => api.getTimeBuckets.calls.length).toBeGreaterThan(before);
});

test('opens in city mode and switches to photos, count and density without fetching more markers', async ({
  page,
  data,
  api,
}) => {
  await page.setViewportSize({ width: 1440, height: 960 });
  const assets = Array.from({ length: 3 }, () => factory.asset({ ownerId: data.user.id }));
  data.addAssets(assets);
  api.on({
    getMapMarkers: () => ({
      json: assets.map(({ id }, index) => ({
        id,
        lat: 31.2,
        lon: index === 2 ? 118.2 : 121.4,
        city: null,
        state: null,
        country: null,
      })),
    }),
  });
  await page.goto(Route.map());
  const map = page.locator('.photo-map');
  await expect(map.getByRole('button', { name: 'city', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('checkbox', { name: 'map_city_show_small' })).toBeVisible();
  await expect(page.getByTestId('city-summary').locator('[data-city]')).toHaveCount(0);
  await map.getByRole('button', { name: 'photos', exact: true }).click();
  const pins = map.locator('.maplibregl-marker');
  const cluster = pins.filter({ hasText: '2' });
  await expect(pins).toHaveCount(2);
  await expect(cluster.locator('img')).toHaveAttribute('src', new RegExp(assets[0].id + '/thumbnail.*size=thumbnail'));
  await expect(pins.locator('img')).toHaveCount(2);
  const counts = map.getByRole('button', { name: 'map_count_mode' });
  await counts.click();
  await expect(counts).toHaveAttribute('aria-pressed', 'true');
  await expect(pins.locator('img')).toHaveCount(0);
  await expect(cluster).toBeVisible();
  await map.getByRole('button', { name: 'map_heat_mode' }).click();
  await expect(map.getByText('map_density_low', { exact: false })).toBeVisible();
  await expect(pins).toHaveCount(0);
  await map.getByRole('button', { name: 'photos', exact: true }).click();
  await expect(cluster.locator('img')).toBeVisible();
  expect(api.getMapMarkers.calls).toHaveLength(1);
  await counts.click();
  await page.getByRole('group', { name: 'rating' }).getByText('5★').click();
  await expect.poll(() => api.getMapMarkers.calls.length).toBe(2);
  await expect(counts).toHaveAttribute('aria-pressed', 'true');
  await page.getByRole('group', { name: 'rating' }).getByText('5★').click();
  await expect.poll(() => api.getMapMarkers.calls.length).toBe(3);
});

test('uses compact counts at world scale and restores photos when fitting a small region', async ({
  page,
  data,
  api,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const asset = factory.asset({ ownerId: data.user.id });
  data.addAssets(asset);
  api.on({
    getMapMarkers: () => ({
      json: [{ id: asset.id, lat: 30, lon: 110, city: 'Test City', state: null, country: 'Test Country' }],
    }),
  });
  await page.goto(Route.map({ zoom: 2, lat: 30, lng: 110 }));
  await expect(page.locator('.photo-map').getByRole('button', { name: 'photos', exact: true })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
  const pin = page.locator('.maplibregl-marker');
  await expect(pin.getByText('1', { exact: true })).toBeVisible();
  await expect(pin.locator('img')).toHaveCount(0);
  await page.getByRole('button', { name: 'map_fit_photos' }).click();
  await expect(pin.locator('img')).toBeVisible();
  await expect(pin).toBeInViewport();
  await pin.hover();
  await expect(pin.locator('.place-label')).toContainText('Test City');
  await expect(pin.locator('.place-label')).toBeVisible();
  await page.getByRole('button', { name: 'map_heat_mode' }).click();
  await expect(page.getByText('map_density_low', { exact: false })).toBeVisible();
  await expect(pin.locator('img')).toBeVisible();
});

test('rating changes keep an open map panel and replace empty results with photos', async ({
  page,
  data,
  api,
  app,
}) => {
  const asset = factory.asset({
    ownerId: data.user.id,
    exifInfo: { latitude: 22.54, longitude: 114.06, rating: 5 },
  });
  data.addAssets(asset);
  const marker = { id: asset.id, lat: 22.54, lon: 114.06, city: null, state: null, country: null };
  api.on({ getMapMarkers: ({ params }) => ({ json: params?.ratings?.includes('5') ? [marker] : [] }) });
  await page.goto(Route.map({ zoom: 14, lat: 22.54, lng: 114.06 }));
  await page.locator('.maplibregl-marker').first().waitFor();
  await page.getByRole('button', { name: 'show_photos_in_area', exact: true }).click();
  await expect(app.timeline.thumbnail(asset)).toBeVisible();
  const star = page.getByRole('group', { name: 'rating' }).getByText('5★');
  const empty = page.locator('aside').getByText('map_no_results', { exact: true });
  await star.click();
  await expect(empty).toBeVisible();
  await expect(app.timeline.thumbnail(asset)).toHaveCount(0);
  await star.click();
  await expect(app.timeline.thumbnail(asset)).toBeVisible();
  await expect(empty).toHaveCount(0);
});
