import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { test as base, expect } from '#test/medium/fixtures.ts';

// 使用独立的中文上下文，避免个人地点和语言设置影响其他规格。
const test = base.extend({
  workerContext: [
    async ({ browser }, use, info) => {
      const context = await browser.newContext({
        baseURL: info.project.use.baseURL,
        locale: 'zh-CN',
        timezoneId: 'Asia/Shanghai',
        colorScheme: 'light',
        reducedMotion: 'reduce',
        serviceWorkers: 'block',
        viewport: { width: 1360, height: 960 },
      });
      await context.addInitScript(() => {
        if (location.protocol.startsWith('http')) {
          localStorage.setItem('lang', 'zh-Hans');
          localStorage.setItem('immich.scene-stacks', 'false');
        }
      });
      await use(context);
      await context.close();
    },
    { scope: 'worker' },
  ],
});

test.afterEach(async ({ page, data }) => {
  await page.evaluate((id) => localStorage.removeItem('unimich.places.v1.' + id), data.user.id);
});

// 取公开的五指峰索道上站坐标。底图仅示意两站连线，地标与省县边界仍由应用从 /map-data/ 加载。
const latitude = 24.9893996;
const longitude = 112.9615888;
const localStyle = {
  version: 8,
  sources: {
    cable: {
      type: 'geojson',
      data: {
        type: 'LineString',
        coordinates: [
          [longitude, latitude],
          [112.9765006, 25.0173862],
        ],
      },
    },
  },
  layers: [
    { id: 'forest', type: 'background', paint: { 'background-color': '#d8eadc' } },
    {
      id: 'cable',
      type: 'line',
      source: 'cable',
      paint: { 'line-color': '#81a699', 'line-width': 2, 'line-dasharray': [3, 2] },
    },
  ],
};

// 照片和缩略图共用合成样本，不读取私人图库。
const photo = `<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="900" viewBox="0 0 1200 900">
  <linearGradient id="sky" x2="0" y2="1"><stop stop-color="#7ca0b6"/><stop offset=".62" stop-color="#ffe4bf"/></linearGradient>
  <rect width="1200" height="900" fill="url(#sky)"/><circle cx="745" cy="288" r="68" fill="#fff8da"/>
  <path d="M0 475L220 392 290 404 475 315 657 425 745 388 932 469 1200 357V900H0Z" fill="#8fa5aa"/>
  <path d="M0 487L141 443 308 495 420 461 727 597 849 569 1200 411V900H0Z" fill="#597e87"/>
  <path d="M0 471L139 511 369 628 510 653 674 722 890 786 1200 820V900H0Z" fill="#254e59"/>
  <path d="M0 892L273 813 533 771 654 716 870 682 1098 552 1200 517V900H0Z" fill="#153843"/>
</svg>`;

test('uses offline Chinese names on the photo and map and keeps personal names out of shared links', async ({
  page,
  data,
  api,
  app,
}) => {
  test.setTimeout(60_000);
  const shots = process.env.PLACE_SHOTS;
  const publicName = '莽山五指峰景区附近';
  const region = '湖南省 · 郴州市 · 宜章县';
  const personalName = '我们的集合点';
  const asset = factory.asset({
    ownerId: data.user.id,
    width: 1200,
    height: 900,
    originalFileName: 'IMG_0128.jpg',
    fileCreatedAt: '2026-01-28T08:10:00.000Z',
    exifInfo: { latitude, longitude, city: 'Shaping', state: 'Guangdong', country: 'China', timeZone: 'Asia/Shanghai' },
  });
  const link = factory.sharedLink({ assets: [asset], showMetadata: true });
  data.addSharedLinks(link);
  api.on({
    viewAsset: () => ({ body: photo, contentType: 'image/svg+xml' }),
    getForkLocalizedNames: () => ({ json: [] }),
    getMapMarkers: () => ({ json: data.mapMarkers() }),
  });
  await page.route('https://tiles.immich.cloud/v1/style/*.json', (route) => route.fulfill({ json: localStyle }));
  await page.route('**/api/fork/scene-stacks/query', (route) => route.fulfill({ json: { groups: [] } }));

  const card = page.getByTestId('detail-location');
  const caption = card.getByTestId('detail-location-caption');
  const mapLink = card.getByTestId('detail-location-open');
  const bookmark = card.getByTestId('personal-place');
  const openDetails = async () => {
    await app.viewer.waitForAsset(asset);
    await app.viewer.openDetailPanel();
    await expect(caption).toContainText(region);
    await expect(caption).not.toContainText('Shaping');
  };

  await page.goto(Route.viewAsset(asset));
  await openDetails();
  await expect(caption).toContainText(publicName);
  await expect(mapLink).toHaveAttribute('href', Route.map({ lat: latitude, lng: longitude, zoom: 15 }));
  await expect(card.locator('.maplibregl-marker img')).toBeVisible();
  await card.scrollIntoViewIfNeeded();
  if (shots) await page.screenshot({ path: `${shots}/detail.png`, animations: 'disabled' });

  await mapLink.click();
  const pin = page.locator('.maplibregl-marker').filter({ has: page.locator('.place-label') });
  const label = pin.locator('.place-label');
  await pin.hover();
  await expect(label).toBeVisible();
  await expect(label.locator('span')).toHaveText([publicName, region]);
  if (shots) await page.screenshot({ path: `${shots}/map.png`, animations: 'disabled' });

  await pin.click();
  await openDetails();
  await expect(bookmark).toHaveAccessibleName('命名这个地点');
  await bookmark.click();
  const form = page.getByTestId('personal-place-form');
  await form.getByRole('textbox').fill(personalName);
  await form.getByRole('spinbutton').fill('150');
  await page.getByRole('dialog').getByRole('button', { name: '保存', exact: true }).click();
  await expect(caption).toContainText(personalName);
  await expect(bookmark).toHaveAccessibleName('编辑个人地点');
  expect(api.updateAsset).not.toHaveBeenCalled();

  // 整页导航验证持久化。保留登录态和同一浏览器存储，以覆盖本人查看分享链接的情况。
  await page.goto('about:blank');
  await page.goto(Route.map({ lat: latitude, lng: longitude, zoom: 15 }));
  await pin.hover();
  await expect(label.locator('span')).toHaveText([personalName, region]);

  await page.goto(Route.viewSharedLink(link));
  await openDetails();
  await expect(caption).toContainText(publicName);
  await expect(card).not.toContainText(personalName);
  await expect(bookmark).toHaveCount(0);
  await expect(mapLink).toHaveCount(0);
});

test('selects offline landmarks by alias and searches their GPS radius without filtering by stale city', async ({
  page,
  api,
}) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }), getSearchSuggestions: () => ({ json: ['Shaping'] }) });
  await page.goto(Route.search({ city: 'Shaping' }));
  await page.getByRole('combobox', { name: '查找您的照片' }).click();
  await page.getByRole('button', { name: '地点', exact: true }).click();
  const section = page.getByTestId('search-location-section');
  const input = section.getByRole('combobox');
  await input.fill('莽山');
  const option = section.getByRole('option', { name: /莽山五指峰景区 .*900/ });
  await expect(option).toContainText('湖南省 · 郴州市 · 宜章县');
  const shots = process.env.PLACE_SHOTS;
  if (shots) await page.screenshot({ path: shots + '/search.png', animations: 'disabled' });
  await input.fill('天台寺站');
  await input.press('ArrowDown');
  await input.press('Enter');
  await expect(section.getByTestId('nearby-center')).toContainText('莽山五指峰景区附近');
  await expect(section).not.toContainText('Shaping');
  await page.getByTestId('search-filter-actions').getByRole('button', { name: '搜索', exact: true }).click();
  await expect
    .poll(() => api.searchAssets.calls.map(({ body }) => body.filter))
    .toContainEqual({ forkGeo: { within: [latitude, longitude, 900] }, visibility: { eq: 'timeline' } });
  await expect(page.locator('#search-chips')).toContainText('莽山五指峰景区附近');
});

test('places page can find a private place without putting its name in the search URL', async ({ page, api, data }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }), getAssetsByCity: () => ({ json: [] }) });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(Route.places());
  await page.evaluate(
    ({ userId, point }) => localStorage.setItem('unimich.places.v1.' + userId, JSON.stringify([point])),
    { userId: data.user.id, point: { name: '家', latitude, longitude, radius: 75 } },
  );
  await page.reload();
  await page.getByPlaceholder('按地点查找').filter({ visible: true }).fill('家');
  const link = page.getByTestId('places-nearby').getByRole('link', { name: /家/ });
  await expect(link).toContainText('湖南省 · 郴州市 · 宜章县');
  if (process.env.PLACE_SHOTS)
    await page.screenshot({ path: process.env.PLACE_SHOTS + '/places.png', animations: 'disabled' });
  await link.click();
  await expect(page.locator('#search-chips')).toContainText('家 · 75 m');
  expect(decodeURIComponent(page.url())).not.toContain('家');
  await expect
    .poll(() => api.searchAssets.calls.map(({ body }) => body.filter))
    .toContainEqual({ forkGeo: { within: [latitude, longitude, 75] }, visibility: { eq: 'timeline' } });
});

test('shows the same place for references, hotspots and map picker without rewriting GPS', async ({
  page,
  api,
  data,
}) => {
  await page.setViewportSize({ width: 1360, height: 960 });
  const photos = Array.from({ length: 4 }, () => factory.asset({ ownerId: data.user.id, width: 1200, height: 900 }));
  data.addAssets(photos);
  const sample = (index: number, minute: number) => ({
    id: photos[index].id,
    takenAt: '2026-05-12T11:' + minute + ':00+08:00',
    localDateTime: '2026-05-12T11:' + minute + ':00',
    camera: 'Canon EOS R5',
    iso: 100,
    fNumber: 2.8,
    fileName: 'IMG_012' + index + '.jpg',
  });
  const earlier = { ...sample(0, 15), latitude, longitude };
  const later = { ...sample(1, 19), latitude: latitude + 0.0002, longitude };
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    getMapMarkers: () => ({ json: [] }),
    getForkSearchPlaces: () => ({ json: [] }),
    viewAsset: () => ({ body: photo, contentType: 'image/svg+xml' }),
  });
  await page.route('https://tiles.immich.cloud/v1/style/*.json', (route) => route.fulfill({ json: localStyle }));
  await page.route('**/api/fork/geo-fill**', (route) => {
    const url = new URL(route.request().url());
    expect(route.request().method()).toBe('GET');
    if (url.pathname.endsWith('/heat'))
      return route.fulfill({ json: { items: [{ id: earlier.id, latitude, longitude, count: 86 }] } });
    if (url.pathname.endsWith('/options')) return route.fulfill({ json: { years: [2026], cameras: [earlier.camera] } });
    const items = url.searchParams.get('mode') === 'references' ? [earlier, later] : [sample(2, 17), sample(3, 16)];
    return route.fulfill({ json: { items } });
  });
  await page.goto(Route.map({ zoom: 15, lat: latitude, lng: longitude }));
  await page.getByRole('button', { name: '补位置', exact: true }).click();
  const name = '莽山五指峰景区附近';
  const selected = page.getByTestId('geo-fill-place');
  await expect(page.getByTestId('geo-fill-before')).toContainText(name);
  await expect(page.getByTestId('geo-fill-hotspot')).toContainText(name);
  await page.getByTestId('geo-fill-hotspot').click();
  await expect(selected).toContainText(name);
  await expect(selected).toContainText('湖南省 · 郴州市 · 宜章县');
  const shots = process.env.PLACE_SHOTS;
  if (shots) await page.screenshot({ path: shots + '/fill.png', animations: 'disabled' });
  await page.getByTestId('geo-fill-search').click();
  await page.getByPlaceholder('按地点查找').fill('索道下站');
  await page.getByTestId('location-suggestion').filter({ hasText: '莽山五指峰景区东门索道站' }).click();
  await expect(page.getByTestId('picker-place')).toContainText('莽山五指峰景区东门索道站附近');
  await page.getByRole('dialog').getByRole('button', { name: '确认', exact: true }).click();
  await expect(selected).toContainText('莽山五指峰景区东门索道站附近');
  await expect(selected).toContainText('25.01739');
  expect(api.updateAsset).not.toHaveBeenCalled();
});
