import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const scope of ['person', 'album', 'photos']) {
  test(scope + ' automatically loads all random pages with a stable cursor', async ({ page, api, data, app }) => {
    const photos = Array.from({ length: 137 }, (_, i) =>
      factory.asset({
        ownerId: data.user.id,
        width: 600,
        height: 400,
        fileCreatedAt: '2025-0' + (1 + Math.floor(i / 60)) + '-01T10:00:00Z',
      }),
    );
    const album = factory.album({ albumName: 'Day' });
    const person = factory.person({ name: 'Ari' });
    data.addPeople(person).addAssets(photos).addAlbums(album).addToAlbum(album.id, photos);
    api.on({
      getForkLocalizedNames: () => ({ json: [] }),
      getPerson: () => ({ json: person }),
      getPersonStatistics: () => ({ json: { assets: photos.length } }),
    });
    const requests: { seed: number; after?: string }[] = [];
    const batches = [0, 60, 120].map((i) => data.timeBucket(photos[i].fileCreatedAt));
    await page.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
    const gallery = scope === 'photos';
    await page.route(gallery ? '**/api/search/random*' : '**/api/fork/timeline/bucket?*', (r) => {
      const position = r.request().postDataJSON().forkShuffle;
      const index = requests.length;
      requests.push(position);
      return r.fulfill({ json: gallery ? photos.slice(60 * index, 60 * (index + 1)) : batches[index] });
    });
    await page.goto(
      gallery ? Route.photos() : scope === 'album' ? Route.viewAlbum({ id: album.id }) : Route.viewPerson(person),
    );
    await page.getByRole('combobox', { name: 'display_order' }).selectOption('random');
    await expect.poll(() => requests.length).toBe(1);
    const first = gallery ? photos[0] : photos.find((a) => a.id === batches[0].id[0])!;
    await expect(app.timeline.thumbnail(first)).toBeVisible();
    const grid = gallery ? page.getByTestId('random-scroll') : page.locator('#asset-grid');
    for (const index of [1, 2]) {
      await expect
        .poll(async () => {
          await grid.evaluate((el) => (el.scrollTop = el.scrollHeight));
          return requests.length;
        })
        .toBe(index + 1);
      const after = gallery ? photos[index * 60 - 1].id : batches[index - 1].id.at(-1);
      expect(requests[index]).toEqual({ seed: requests[0].seed, after });
    }
    const last = gallery ? photos.at(-1)! : photos.find((a) => a.id === batches[2].id.at(-1))!;
    await expect
      .poll(async () => {
        await grid.evaluate((el) => (el.scrollTop = el.scrollHeight));
        return app.timeline.thumbnail(last).isVisible();
      })
      .toBe(true);
    await expect(app.timeline.thumbnail(last)).toBeInViewport();
    await grid.evaluate((el) => (el.scrollTop = 0));
    await expect(app.timeline.thumbnail(first)).toBeVisible();
    expect(requests).toHaveLength(3);
  });
}

test('map traverses the full selection even when earlier pages are filtered out', async ({ page, api, data, app }) => {
  const photo = factory.asset({
    ownerId: data.user.id,
    fileCreatedAt: '2026-05-01T12:00:00Z',
    exifInfo: { latitude: 22.54, longitude: 114.06 },
  });
  data.addAssets([photo]);
  const ids = [photo.id, ...Array.from({ length: 1020 }, () => crypto.randomUUID())];
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    getMapMarkers: () => ({
      json: ids.map((id) => ({ id, city: null, state: null, country: null, lat: 22.54, lon: 114.06 })),
    }),
  });
  await page.addInitScript(
    () =>
      location.protocol.startsWith('http') &&
      localStorage.setItem('map-settings', JSON.stringify({ showAssetPanel: false })),
  );
  const seen: string[] = [];
  await page.route('**/api/fork/timeline/bucket?*', (r) => {
    const selected: string[] = r.request().postDataJSON().selectedIds;
    seen.push(...selected);
    const batch = data.timeBucket(photo.fileCreatedAt);
    return r.fulfill({ json: selected.includes(photo.id) ? batch : { id: [] } });
  });
  await page.goto(Route.map({ zoom: 14, lat: 22.54, lng: 114.06 }));
  await page.locator('.maplibregl-marker').first().waitFor();
  await page.getByRole('button', { name: 'show_photos_in_area', exact: true }).click();
  await page.getByRole('combobox', { name: 'display_order' }).selectOption('random');
  await expect.poll(() => seen.length).toBe(ids.length);
  expect(seen.toSorted()).toEqual(ids.toSorted());
  await expect(app.timeline.thumbnail(photo)).toBeVisible();
});
