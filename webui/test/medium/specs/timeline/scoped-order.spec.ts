import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const scope of ['person', 'album'])
  test(scope + ' order persists, keeps filters and reshuffles only on request', async ({ page, data, api, app }) => {
    const person = factory.person({ name: 'Ari' });
    const album = factory.album({ albumName: 'Day' });
    const photo = factory.asset({ ownerId: data.user.id, fileCreatedAt: '2024-01-01T10:00:00.000Z' });
    const second = factory.asset({ ownerId: data.user.id, fileCreatedAt: '2025-05-01T10:00:00.000Z' });
    data.addPeople(person).addAssets([photo, second]).addAlbums(album).addToAlbum(album.id, [photo, second]);
    api.on({
      getForkLocalizedNames: () => ({ json: [] }),
      getPerson: () => ({ json: person }),
      getPersonStatistics: () => ({ json: { assets: 2 } }),
    });
    const requests: URLSearchParams[] = [];
    await page.route('**/api/fork/timeline/bucket?*', (r) => {
      requests.push(new URL(r.request().url()).searchParams);
      const batch = data.timeBucket(photo.fileCreatedAt);
      const other = data.timeBucket(second.fileCreatedAt);
      for (const key of Object.keys(batch) as (keyof typeof batch)[]) {
        const rows = batch[key];
        const later = other[key];
        if (Array.isArray(rows) && Array.isArray(later)) rows.push(...(later as never[]));
      }
      return r.fulfill({ json: batch });
    });
    await page.goto(scope === 'person' ? Route.viewPerson(person) : Route.viewAlbum({ id: album.id }));
    const sort = page.getByRole('combobox', { name: 'display_order' });
    await sort.selectOption('oldest');
    await expect.poll(() => api.getTimeBuckets.calls.at(-1)?.params?.order).toBe('asc');
    await sort.selectOption('random');
    await expect.poll(() => requests.length).toBe(1);
    expect(requests[0].get(scope + 'Id')).toBe(scope === 'person' ? person.id : album.id);
    expect(requests[0].get(scope === 'person' ? 'ratings' : 'albumRatings')).toBe('5,4,3,0');
    await expect(app.timeline.thumbnail(photo)).toBeVisible();
    await expect(app.timeline.thumbnail(second)).toBeVisible();
    await app.timeline.thumbnail(photo).click();
    await app.viewer.waitForAsset(photo);
    await app.viewer.backButton.click();
    await expect(app.timeline.thumbnail(second)).toBeVisible();
    expect(requests).toHaveLength(1);
    await page.getByRole('button', { name: 'shuffle_photos' }).click();
    await expect.poll(() => requests.length).toBe(2);
    await page.reload();
    await expect(sort).toHaveValue('random');
    await expect(app.timeline.thumbnail(photo)).toBeVisible();
    await sort.selectOption('latest');
    await expect.poll(() => api.getTimeBuckets.calls.at(-1)?.params?.order).toBe('desc');
  });
