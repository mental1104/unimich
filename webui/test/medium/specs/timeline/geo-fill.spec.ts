import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test('geo-fill compares nearby photos, confirms a group, undoes and reviews before embedding', async ({
  page,
  api,
  data,
}) => {
  test.setTimeout(60_000);
  await page.addInitScript(() => {
    if (location.protocol.startsWith('http')) {
      localStorage.setItem('map-settings', JSON.stringify({ showAssetPanel: false }));
      localStorage.setItem('immich.scene-stacks', 'false');
    }
  });
  api.on({ getForkLocalizedNames: () => ({ json: [] }), getMapMarkers: () => ({ json: [] }) });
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
