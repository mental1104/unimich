import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const smart of [false, true]) {
  test(smart ? 'smart first photos' : 'ordinary first photos', async ({ page, context, data, api }) => {
    const album = factory.album({ albumName: 'Regular' });
    const assets = Array.from({ length: 40 }, (_, i) =>
      factory.asset({
        ownerId: data.user.id,
        fileCreatedAt: new Date(Date.UTC(2026, i < 24 ? 2 : 1, 12)).toISOString(),
        width: 1200,
        height: 900,
      }),
    );
    data.addAssets(assets);
    data.addAlbums(album).addToAlbum(album.id, assets);
    const preset = {
      id: crypto.randomUUID(),
      name: 'Smart',
      conditions: { city: 'Kyoto' },
      coverAssetId: assets[0].id,
    };
    await context.route('**/api/fork/search-presets/catalog', (r) =>
      r.fulfill({ json: { folders: [], presets: [preset] } }),
    );
    await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
    const { promise, resolve } = Promise.withResolvers<void>();
    const pages: number[] = [];
    api.on({
      getForkLocalizedNames: () => ({ json: [] }),
      searchAssets: async ({ body }) => {
        const result = data.searchAssets({});
        const size = body.size ?? 250;
        const start = ((body.page ?? 1) - 1) * size;
        if (size !== 1) {
          pages.push(size);
          if (start > 0) await promise;
        }
        result.assets.items = assets.slice(start, start + size);
        result.assets.nextPage = start + size < assets.length ? String((body.page ?? 1) + 1) : null;
        return { json: result };
      },
    });
    await page.goto(Route.albums());
    const card = page.getByRole('link', { name: smart ? 'Smart' : 'Regular', exact: true });
    await expect(card).toBeVisible();
    const preferences = page.waitForRequest((r) => r.url().includes('/fork/browse-preferences/album:'));
    await card.hover();
    await preferences;
    await card.click();
    const image = page.locator('[data-thumbnail-focus-container] img').first();
    try {
      await expect(image).toBeVisible();
      await expect.poll(() => image.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBeGreaterThan(0);
      if (smart) expect(pages[0]).toBe(24);
    } finally {
      resolve();
    }
    if (smart) {
      const grid = page
        .locator('.immich-scrollbar')
        .filter({ has: page.locator('#search-content') })
        .last();
      await grid.evaluate((el) => (el.scrollTop = el.scrollHeight));
      await expect.poll(() => pages).toEqual([24, 24]);
      await grid.evaluate((el) => (el.scrollTop = el.scrollHeight));
      await expect(page.locator(`[data-thumbnail-focus-container][data-asset="${assets.at(-1)!.id}"]`)).toBeVisible();
    }
  });
}
