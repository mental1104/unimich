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
