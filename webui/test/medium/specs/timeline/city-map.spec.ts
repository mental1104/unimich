import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { Mock } from '#test/medium/mocks/mock.ts';
import { AssetTypeEnum } from '@immich/sdk';
import type { Route as RequestRoute } from '@playwright/test';

test.beforeEach(async ({ api, page }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.setViewportSize({ width: 1440, height: 960 });
});

test('lights all of Shenzhen across districts, excludes other cities and selects only members', async ({
  page,
  data,
  api,
  app,
}) => {
  const coords = [
    [114.06, 22.54],
    [113.92, 22.52],
    [114.24, 22.72],
    [113.31, 23.13],
    [114.16, 22.28],
    [139.69, 35.68],
  ];
  const assets = coords.map(([longitude, latitude]) =>
    factory.asset({
      ownerId: data.user.id,
      width: 800,
      height: 600,
      fileCreatedAt: '2026-05-01T12:00:00.000Z',
      exifInfo: { latitude, longitude },
    }),
  );
  data.addAssets(assets);
  api.on({
    getMapMarkers: () => ({
      json: assets.map((asset, i) => ({
        id: asset.id,
        city: i === 1 ? 'Nanshan' : null,
        state: null,
        country: null,
        lon: coords[i][0],
        lat: coords[i][1],
      })),
    }),
  });
  await page.goto(Route.map({ zoom: 9, lat: 22.54, lng: 114.06 }));
  const map = page.locator('.photo-map');
  await map.getByRole('button', { name: 'city', exact: true }).click();
  const summary = page.getByTestId('city-summary');
  const minimum = summary.getByRole('combobox', { name: 'map_city_minimum' });
  await expect(minimum).toHaveValue('10');
  await expect(summary.locator('button[data-city]')).toHaveCount(0);
  await minimum.selectOption('1');
  await expect(summary.locator('button[data-city]')).toHaveCount(3);
  await expect(summary.locator('[data-city="440300"] b')).toHaveText('3');
  await expect(summary.locator('[data-city="440100"] b')).toHaveText('1');
  await expect(summary).toContainText('map_city_unmatched');
  await expect(map.locator('.maplibregl-marker img')).toHaveCount(0);
  const canvas = map.locator('canvas').first();
  await expect(map.locator('.city-label').filter({ hasText: 'Shenzhen' })).toBeVisible();
  const box = (await canvas.boundingBox())!;
  await expect(async () => {
    await canvas.click({ position: { x: box.width / 2, y: box.height / 2 } });
    await expect(page.locator('aside strong').filter({ hasText: 'Shenzhen' })).toBeVisible({ timeout: 1000 });
  }).toPass({ timeout: 8000 });
  for (const asset of assets.slice(0, 3)) await expect(app.timeline.thumbnail(asset)).toBeVisible();
  for (const asset of assets.slice(3)) await expect(app.timeline.thumbnail(asset)).toHaveCount(0);
  await map.getByRole('button', { name: 'map_count_mode' }).click();
  await expect(summary).toHaveCount(0);
  await expect(map.locator('.maplibregl-marker').first()).toBeAttached();
});

test('keeps the full city count independently of zoom and handles a failed boundary load', async ({ page, api }) => {
  test.setTimeout(60_000);
  const markers = Array.from({ length: 30_000 }, (_, i) => ({
    id: crypto.randomUUID(),
    lat: i % 2 ? 22.54 : 22.72,
    lon: i % 2 ? 114.06 : 114.24,
    city: null,
    country: null,
    state: null,
  }));
  api.on({ getMapMarkers: () => ({ json: markers }) });
  await page.route('**/map-data/china-cities.json', (route) => route.fulfill({ json: null }), { times: 1 });
  await page.goto(Route.map({ zoom: 14, lat: 22.54, lng: 114.06 }));
  const map = page.locator('.photo-map');
  await map.getByRole('button', { name: 'city', exact: true }).click();
  await map.getByRole('button', { name: 'retry' }).click();
  const row = page.getByTestId('city-summary').locator('[data-city="440300"]');
  await expect(row.locator('b')).toHaveText('30,000');
  await row.click();
  await expect(map.locator('.city-label strong')).toHaveText('30,000');
  await expect(page.getByTestId('city-summary').locator('button.total')).toHaveAttribute('aria-expanded', 'false');
  expect(api.getMapMarkers.calls).toHaveLength(1);
});

test('city layer includes ten photos and videos combined and can reveal nine without reloading markers', async ({
  page,
  api,
  data,
}) => {
  const assets = Array.from({ length: 19 }, (_, i) =>
    factory.asset({
      ownerId: data.user.id,
      type: i % 2 ? AssetTypeEnum.Video : AssetTypeEnum.Image,
    }),
  );
  data.addAssets(assets);
  api.on({
    getMapMarkers: () => ({
      json: assets.map(({ id }, i) => ({
        id,
        lat: i < 9 ? 22.54 : 23.13,
        lon: i < 9 ? 114.06 : 113.31,
        city: null,
        state: null,
        country: null,
      })),
    }),
  });
  await page.goto(Route.map({ zoom: 9, lat: 22.54, lng: 114.06 }));
  const map = page.locator('.photo-map');
  await map.getByRole('button', { name: 'city', exact: true }).click();
  const summary = page.getByTestId('city-summary');
  const minimum = summary.getByRole('combobox', { name: 'map_city_minimum' });
  const shenzhen = map.locator('.city-label').filter({ hasText: 'Shenzhen' });
  await expect(summary.locator('[data-city="440100"] b')).toHaveText('10');
  await expect(summary.locator('[data-city="440300"]')).toHaveCount(0);
  await expect(shenzhen).toHaveCount(0);
  await expect(summary.locator('.scale div').first()).toHaveText('10+');
  await minimum.selectOption('1');
  await expect(summary.locator('[data-city="440300"] b')).toHaveText('9');
  await expect(shenzhen).toBeVisible();
  await expect(summary.locator('.scale div').first()).toHaveText('1+');
  await minimum.selectOption('10');
  await expect(shenzhen).toHaveCount(0);
  await expect(summary.locator('[data-city]')).toHaveCount(1);
  expect(api.getMapMarkers.calls).toHaveLength(1);
});

test('city minimum remembers the last choice across modes and page loads', async ({ page, api }) => {
  const points = [
    [114.06, 22.54, 19],
    [113.31, 23.13, 20],
    [121.4, 31.2, 50],
    [114.16, 22.28, 100],
  ];
  const markers = points.flatMap(([lon, lat, count]) =>
    Array.from({ length: count }, () => ({
      id: crypto.randomUUID(),
      lat,
      lon,
      city: null,
      state: null,
      country: null,
    })),
  );
  api.on({ getMapMarkers: () => ({ json: markers }) });
  await page.goto(Route.map());
  const summary = page.getByTestId('city-summary');
  const minimum = summary.getByRole('combobox', { name: 'map_city_minimum' });
  const rows = summary.locator('[data-city] b');
  await expect(minimum).toHaveValue('10');
  await expect(rows).toHaveText(['100', '50', '20', '19']);
  await minimum.selectOption('20');
  await expect(rows).toHaveText(['100', '50', '20']);
  await minimum.selectOption('100');
  await expect(rows).toHaveText(['100']);
  await expect(summary.locator('.scale div').filter({ hasText: /^100\+$/ })).toHaveCount(1);
  await minimum.selectOption('50');
  await expect(rows).toHaveText(['100', '50']);
  expect(api.getMapMarkers.calls).toHaveLength(1);
  const map = page.locator('.photo-map');
  await map.getByRole('button', { name: 'photos', exact: true }).click();
  await expect(summary).toHaveCount(0);
  await map.getByRole('button', { name: 'city', exact: true }).click();
  await expect(minimum).toHaveValue('50');
  await page.goto(Route.map());
  await expect(minimum).toHaveValue('50');
  await expect(rows).toHaveText(['100', '50']);
  await minimum.selectOption('1');
  await page.goto(Route.map());
  await expect(minimum).toHaveValue('1');
  await expect(rows).toHaveCount(4);
});

test('syncs city minimum across browsers without syncing ratings', async ({ page, api, data, browser, baseURL }) => {
  const key = 'immich.browse.' + data.user.id + '.map.';
  const writes: { initial: boolean; body: Record<string, string> }[] = [];
  let saved: Record<string, string> = {};
  const endpoint = '**/api/fork/browse-preferences/map?*';
  const respond = (route: RequestRoute) => {
    const request = route.request();
    const query = new URL(request.url()).searchParams;
    expect(query.get('userId')).toBe(data.user.id);
    if (request.method() === 'GET') return route.fulfill({ json: saved });
    const initial = query.get('initial') === 'true';
    const body = request.postDataJSON();
    writes.push({ initial, body });
    if (!initial || !saved.cityMinimum) saved = { ...saved, ...body };
    return route.fulfill({ status: 204 });
  };
  api.on({ getMapMarkers: () => ({ json: [] }) });
  await page.route(endpoint, respond);
  await page.goto(Route.map());
  await page.getByRole('combobox', { name: 'map_city_minimum' }).waitFor();
  await page.evaluate((prefix) => {
    localStorage.setItem(prefix + 'cityMinimum', '20');
    localStorage.setItem(prefix + 'ratings', '5');
  }, key);
  const selector = { name: 'map_city_minimum' };
  await page.goto(Route.map());
  const first = page.getByRole('combobox', selector);
  await expect(first).toHaveValue('20');
  await expect.poll(() => writes).toEqual([{ initial: true, body: { cityMinimum: '20' } }]);
  await first.selectOption('50');
  await expect.poll(() => saved.cityMinimum).toBe('50');
  const context = await browser.newContext({
    baseURL,
    viewport: { width: 1440, height: 960 },
    serviceWorkers: 'block',
  });
  try {
    await context.addInitScript(() => {
      if (location.protocol.startsWith('http')) localStorage.setItem('lang', 'dev');
    });
    const secondPage = await context.newPage();
    const mock = new Mock(context);
    const teardown = await mock.setup({ page: secondPage, baseURL });
    mock.api.on({ getForkLocalizedNames: () => ({ json: [] }), getMapMarkers: () => ({ json: [] }) });
    await secondPage.route(endpoint, respond);
    await secondPage.goto(Route.map());
    const second = secondPage.getByRole('combobox', selector);
    await expect(second).toHaveValue('50');
    await second.selectOption('100');
    await expect.poll(() => saved.cityMinimum).toBe('100');
    await teardown({ passed: true });
  } finally {
    await context.close();
  }
  await page.goto(Route.map());
  await expect(first).toHaveValue('100');
  expect(api.getMapMarkers.calls.at(-1)?.params?.ratings).toBe('5');
  await page.getByRole('group', { name: 'rating' }).getByText('all', { exact: true }).click();
  await expect.poll(() => api.getMapMarkers.calls.at(-1)?.params?.ratings).toBe('5,4,3,2,1,0');
  await page.unroute(endpoint, respond);
  expect(writes).toEqual([
    { initial: true, body: { cityMinimum: '20' } },
    { initial: false, body: { cityMinimum: '50' } },
    { initial: false, body: { cityMinimum: '100' } },
  ]);
});
