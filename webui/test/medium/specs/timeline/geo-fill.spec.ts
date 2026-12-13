import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test.beforeEach(async ({ page, api }) => {
  test.setTimeout(60_000);
  await page.addInitScript(() => {
    if (location.protocol.startsWith('http')) {
      localStorage.setItem('map-settings', JSON.stringify({ showAssetPanel: false }));
      localStorage.setItem('immich.scene-stacks', 'false');
    }
  });
  api.on({ getForkLocalizedNames: () => ({ json: [] }), getMapMarkers: () => ({ json: [] }) });
});

test('geo-fill compares nearby photos, confirms a group, undoes and reviews before embedding', async ({
  page,
  data,
}) => {
  const assets = Array.from({ length: 7 }, () => factory.asset({ ownerId: data.user.id, width: 800, height: 600 }));
  data.addAssets(assets);
  const photo = (index: number, time: string) => ({
    id: assets[index].id,
    takenAt: '2026-12-12T' + time + ':00+08:00',
    localDateTime: '2026-12-12T' + time + ':00',
    camera: 'SONY ILCE-7M4',
    iso: 200,
    fNumber: 5.6,
    fileName: 'DSC000' + index + '.JPG',
  });
  const targets = [photo(0, '16:06'), photo(1, '16:04'), photo(2, '15:26')];
  const earlier = { ...photo(3, '16:02'), latitude: 31.2403, longitude: 121.486 };
  const later = { ...photo(4, '16:10'), latitude: 31.2405, longitude: 121.4861 };
  const distant = { ...photo(5, '15:19'), latitude: 31.2415, longitude: 121.4967 };
  const west = { ...photo(6, '15:32'), latitude: 31.2404, longitude: 121.4861 };
  const confirmed = new Set<string>();
  const commands: string[] = [];
  const windows: string[] = [];
  const batch = '441ac857-75c4-435f-87f4-4249d18758af';
  const embedded: string[] = [];
  await page.route('**/api/fork/geo-fill**', async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const action = url.pathname.split('/').at(-1);
    if (action === 'heat') return route.fulfill({ json: { items: [] } });
    if (action === 'options') return route.fulfill({ json: { years: [2026], cameras: ['SONY ILCE-7M4'] } });
    if (action === 'geo-fill') {
      const mode = url.searchParams.get('mode');
      if (mode === 'references') {
        windows.push(url.searchParams.get('from') + '|' + url.searchParams.get('until'));
        return route.fulfill({
          json: url.searchParams.has('cursor')
            ? { items: [earlier, west, distant] }
            : { items: [later], nextCursor: 'more' },
        });
      }
      return route.fulfill({
        json: {
          items:
            mode === 'missing'
              ? targets.filter((p) => !confirmed.has(p.id))
              : targets
                  .filter((p) => confirmed.has(p.id))
                  .map((p) => ({
                    ...p,
                    latitude: earlier.latitude,
                    longitude: earlier.longitude,
                    batch,
                    embedded: embedded.includes(p.id),
                  })),
        },
      });
    }
    const body = request.postDataJSON();
    commands.push(action!);
    if (action === 'confirm') {
      expect(body).toEqual({
        ids: targets.slice(0, 2).map((p) => p.id),
        latitude: earlier.latitude,
        longitude: earlier.longitude,
      });
      for (const id of body.ids) confirmed.add(id);
      return route.fulfill({ json: { batch } });
    }
    if (action === 'undo') {
      expect(body.batch).toBe(batch);
      for (const id of body.ids) confirmed.delete(id);
    } else {
      expect(action).toBe('embed');
      expect(body).toEqual({ id: targets[0].id, batch });
      embedded.push(body.id);
    }
    await route.fulfill({ status: 204 });
  });
  const item = (key: string) => page.getByTestId('geo-fill-' + key);
  await page.goto(Route.map({ zoom: 14, lat: 31.24, lng: 121.49 }));
  await page.getByRole('button', { name: 'geo_fill', exact: true }).click();
  await expect(item('before')).toContainText('16:02');
  await expect(item('after')).toContainText('16:10');
  expect(windows[0]).toBe('2026-12-10T16:00:00.000Z|2026-12-13T16:00:00.000Z');
  await expect(item('confirm')).toBeEnabled();
  // 不能把当前预览的推荐坐标直接套到另一组照片。
  await page.locator('[data-mark="' + targets[2].id + '"]').click();
  await expect(item('confirm')).toBeDisabled();
  await item('clear').click();
  await expect(item('confirm')).toBeEnabled();
  await item('filters').click();
  await item('offset').fill('9');
  await item('offset').blur();
  await expect(item('confirm')).toBeDisabled();
  await item('before').click();
  await expect(item('confirm')).toBeEnabled();
  await page.locator('[data-photo="' + targets[1].id + '"]').click();
  await expect(item('confirm')).toBeDisabled();
  await item('split').click();
  await expect(item('group')).not.toBeVisible();
  await item('split').click();
  await expect(item('group')).toBeVisible();
  await item('offset').fill('0');
  await item('offset').blur();
  await item('filters').click();
  await expect(item('confirm')).toBeEnabled();
  await item('group').check();
  await item('confirm').click();
  await expect(item('before')).toContainText('15:19');
  await expect(item('confirm')).toBeDisabled();
  await page.setViewportSize({ width: 390, height: 844 });
  const near = page
    .getByTestId('geo-fill')
    .locator('.maplibregl-marker')
    .filter({ hasText: /15:19|15:32/ });
  await expect(near).toHaveCount(2);
  await expect(near.first()).toBeInViewport();
  await expect(near.last()).toBeInViewport();
  await page.getByTestId('geo-fill').locator('.maplibregl-canvas').click();
  await expect(item('confirm')).toBeEnabled();
  await item('after').click();
  await expect(item('confirm')).toBeEnabled();
  await page.setViewportSize({ width: 1320, height: 910 });
  await item('undo').click();
  await expect(item('group')).not.toBeChecked();
  await item('group').check();
  await item('confirm').click();
  await expect(item('undo')).toBeVisible();
  await item('filled').click();
  await page.locator('[data-embed="' + targets[0].id + '"]').check();
  await item('review').click();
  await expect(item('embed')).toBeVisible();
  expect(commands).toEqual(['confirm', 'undo', 'confirm']);
  await item('embed').click();
  await expect.poll(() => embedded.length).toBe(1);
  await page.getByRole('button', { name: 'done', exact: true }).click();
  await expect(page.locator('[data-embed="' + targets[0].id + '"]')).toHaveCount(0);
  await expect(page.locator('[data-embed="' + targets[1].id + '"]')).toBeVisible();
  await page.getByRole('button', { name: 'back', exact: true }).click();
  await expect(page.getByRole('button', { name: 'geo_fill', exact: true })).toBeVisible();
  expect(commands).toEqual(['confirm', 'undo', 'confirm', 'embed']);
});

test('uses a frequent place for only the selected photos across groups, dates and pages', async ({ page, data }) => {
  const assets = Array.from({ length: 6 }, () => factory.asset({ ownerId: data.user.id, width: 800, height: 600 }));
  data.addAssets(assets);
  const photos = assets.slice(0, 4).map(({ id }, i) => ({
    id,
    fileName: 'photo-' + i + '.jpg',
    camera: 'Camera ' + i,
    iso: 320,
    takenAt: '2026-12-0' + (9 - Math.floor(i / 2)) + 'T14:0' + (5 - i) + ':00Z',
    localDateTime: '2026-12-0' + (9 - Math.floor(i / 2)) + 'T14:0' + (5 - i) + ':00',
  }));
  const home = { id: assets[4].id, count: 52, latitude: 31.23875, longitude: 121.49142 };
  const second = { id: assets[5].id, count: 24, latitude: 31.251, longitude: 121.462 };
  const batch = '2d49491b-35d8-4590-8092-071bc4da3eca';
  const actions: unknown[] = [];
  const bounds: string[] = [];
  let saved: string[] = [];
  await page.route('**/api/fork/geo-fill**', async (route) => {
    const request = route.request(),
      url = new URL(request.url()),
      params = url.searchParams;
    const action = url.pathname.split('/').at(-1);
    if (action === 'heat') {
      if (url.search) {
        expect([...params.keys()].sort()).toEqual(['east', 'north', 'south', 'west']);
        bounds.push(url.search);
      }
      return route.fulfill({ json: { items: [home, second] } });
    }
    if (action === 'options') return route.fulfill({ json: { cameras: [], years: [] } });
    if (action === 'geo-fill') {
      if (params.get('mode') === 'references') return route.fulfill({ json: { items: [] } });
      const more = params.has('cursor');
      return route.fulfill({
        json: {
          items: (more ? photos.slice(3) : photos.slice(0, 3)).filter((p) => !saved.includes(p.id)),
          nextCursor: more ? undefined : 'page-2',
        },
      });
    }
    const body = request.postDataJSON();
    actions.push({ action, body });
    if (action === 'confirm') {
      saved = body.ids;
      return route.fulfill({ json: { batch } });
    }
    saved = [];
    return route.fulfill({ status: 204 });
  });
  const item = (key: string) => page.getByTestId('geo-fill-' + key);
  const shot = (i: number) => page.locator('[data-photo="' + photos[i].id + '"]');
  const mark = (i: number) => page.locator('[data-mark="' + photos[i].id + '"]');
  await page.goto(Route.map({ zoom: 14, lat: 31.24, lng: 121.49 }));
  await page.getByRole('button', { name: 'geo_fill', exact: true }).click();
  await expect(item('heat')).toHaveAttribute('aria-pressed', 'true');
  await expect(item('hotspot')).toHaveCount(2);
  await expect.poll(() => bounds.length).toBeGreaterThan(0);
  await expect(item('confirm')).toBeDisabled();
  await item('heat').click();
  await expect(item('hotspot')).toHaveCount(0);
  await item('heat').click();
  await item('hotspot').first().click();
  await expect(item('hotspot').first()).toHaveAttribute('aria-pressed', 'true');
  await mark(1).click();
  await expect(mark(0)).toHaveAttribute('aria-pressed', 'false');
  await shot(2).click();
  await expect(mark(1)).toHaveAttribute('aria-pressed', 'true');
  await expect(item('hotspot').first()).toHaveAttribute('aria-pressed', 'true');
  await item('grid').click();
  await item('day').click();
  await expect(shot(0)).toHaveAttribute('aria-pressed', 'true');
  await expect(shot(1)).toHaveAttribute('aria-pressed', 'true');
  await expect(shot(2)).toHaveAttribute('aria-pressed', 'false');
  await item('day').click();
  await expect(shot(1)).toHaveAttribute('aria-pressed', 'false');
  await item('all').click();
  for (const i of [0, 1, 2]) await expect(shot(i)).toHaveAttribute('aria-pressed', 'true');
  await item('clear').click();
  await expect(item('confirm')).toBeDisabled();
  await shot(0).click();
  await shot(2).click({ modifiers: ['Shift'] });
  await expect(shot(1)).toHaveAttribute('aria-pressed', 'true');
  await shot(0).click();
  await shot(2).click();
  await page.getByRole('button', { name: 'geo_fill_more', exact: true }).click();
  await shot(3).click();
  await expect(shot(1)).toHaveAttribute('aria-pressed', 'true');
  await expect(shot(2)).toHaveAttribute('aria-pressed', 'false');
  await page.setViewportSize({ width: 390, height: 844 });
  await item('hotspot').first().click();
  await expect(item('hotspot').first()).toBeInViewport();
  await item('confirm').click();
  const ids = [photos[1].id, photos[3].id];
  await expect(item('undo')).toBeVisible();
  expect(actions).toEqual([{ action: 'confirm', body: { ids, latitude: home.latitude, longitude: home.longitude } }]);
  await expect(shot(2)).toBeVisible();
  await expect(shot(1)).toHaveCount(0);
  await expect(item('confirm')).toBeDisabled();
  await item('undo').click();
  await expect(shot(1)).toHaveAttribute('aria-pressed', 'false');
  expect(actions[1]).toEqual({ action: 'undo', body: { batch, ids } });
});
