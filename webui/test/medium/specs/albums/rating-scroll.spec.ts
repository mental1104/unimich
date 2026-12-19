import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const smart of [false, true]) {
  test(`${smart ? 'smart' : 'ordinary'} album keeps the scroll position after rating a photo out of the filter`, async ({
    page,
    context,
    data,
    api,
  }) => {
    await page.setViewportSize({ width: 1440, height: 1000 });
    const album = factory.album({ albumName: 'Trip' });
    const preset = { id: crypto.randomUUID(), name: 'Trip', conditions: { city: 'Kyoto' } };
    const assets = Array.from({ length: 300 }, () =>
      factory.asset({ ownerId: data.user.id, fileCreatedAt: '2026-01-01T12:00:00Z', width: 1200, height: 900 }),
    );
    data.addAssets(assets);
    data.addAlbums(album).addToAlbum(album.id, assets);
    await context.route('**/api/fork/search-presets/catalog', (r) =>
      r.fulfill({ json: { folders: [], presets: [preset] } }),
    );
    await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
    await page.addInitScript(() => {
      if (location.protocol.startsWith('http')) localStorage.setItem('immich.scene-stacks', 'false');
    });
    api.on({
      getForkLocalizedNames: () => ({ json: [] }),
      searchAssets: ({ body }) => {
        const result = data.searchAssets({});
        const visible = assets.filter((a) => data.getAsset(a.id)?.exifInfo?.rating !== 1);
        const start = ((body.page ?? 1) - 1) * 150;
        result.assets.items = visible.slice(start, start + 150);
        result.assets.nextPage = start + 150 < visible.length ? '2' : null;
        return { json: result };
      },
    });
    await page.goto(smart ? Route.savedSearches({ ruleId: preset.id }) : Route.viewAlbum(album));
    const photos = page.locator('[data-thumbnail-focus-container]');
    await expect(photos.first()).toBeVisible();
    const grid = smart
      ? page
          .locator('.immich-scrollbar')
          .filter({ has: page.locator('#search-content') })
          .last()
      : page.locator('#asset-grid');
    await grid.evaluate((el) => (el.scrollTop = el.scrollHeight / 2));
    const target = photos.filter({ visible: true });
    const middle = () =>
      target.evaluateAll(
        (nodes) =>
          (nodes as HTMLElement[]).find((el) => {
            const r = el.getBoundingClientRect();
            return r.top > 400 && r.top < 700;
          })?.dataset.asset,
      );
    await expect.poll(middle).toBeTruthy();
    const id = (await middle())!;
    const photo = page.locator(`[data-thumbnail-focus-container][data-asset="${id}"]`);

    const offset = () => grid.evaluate((el) => el.scrollTop);
    const before = await offset();
    expect(before).toBeGreaterThan(1000);
    const rate = async (rating: number) => {
      await photo.click({ button: 'right' });
      await page.getByRole('menuitem', { name: 'rate_asset', exact: true }).hover();
      await page
        .getByRole('menu', { name: 'rate_asset', exact: true })
        .getByRole('menuitem')
        .nth(5 - rating)
        .click();
      expect(api.updateAsset).toHaveBeenCalledWith({ params: { id }, body: { rating } });
      await expect.poll(() => data.getAsset(id)?.exifInfo?.rating).toBe(rating);
    };
    await rate(5);
    await expect(photo).toBeInViewport();
    expect(await offset()).toBe(before);
    await rate(1);
    await expect(photo).toHaveCount(0);
    await expect.poll(middle).toBeTruthy();
    await expect.poll(offset, { timeout: 2000 }).toBeCloseTo(before, 0);
    if (smart) {
      await expect.poll(() => api.searchAssets.calls.length).toBe(2);
      await grid.evaluate((el) => (el.scrollTop = el.scrollHeight));
      await expect(page.locator(`[data-thumbnail-focus-container][data-asset="${assets[150].id}"]`)).toBeVisible();
      await expect.poll(() => api.searchAssets.calls.at(-1)?.body).toMatchObject({ page: 2 });
    }
  });
}
