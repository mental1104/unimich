import type { SearchPresetCatalog } from '#lib/queries/search-preset.query.ts';
import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { test as base, expect } from '#test/medium/fixtures.ts';

const test = base.extend({
  workerContext: [
    async ({ browser }, use, info) => {
      const context = await browser.newContext({
        baseURL: info.project.use.baseURL,
        locale: 'zh-CN',
        serviceWorkers: 'block',
        reducedMotion: 'reduce',
      });
      await context.addInitScript(() => {
        if (location.protocol.startsWith('http')) localStorage.setItem('lang', 'zh-Hans');
      });
      await use(context);
      await context.close();
    },
    { scope: 'worker' },
  ],
});
for (const [width, theme] of [
  [1440, 'light'],
  [390, 'dark'],
] as const) {
  test(`Chinese overview ${width} ${theme}`, async ({ page, context, data, api }, info) => {
    await page.setViewportSize({ width, height: 1000 });
    await page.emulateMedia({ colorScheme: theme });
    const assets = [factory.asset({ ownerId: data.user.id }), factory.asset({ ownerId: data.user.id })];
    data.addAssets(assets);
    const catalog: SearchPresetCatalog = {
      folders: [{ id: 'games', name: 'Steam 游戏' }],
      presets: [
        {
          id: 'onimusha',
          name: '鬼武者：剑之道',
          folderId: 'games',
          conditions: {
            fileName: { operator: 'startsWith', values: ['2638890_'] },
            directory: { path: '/library/Steam', recursive: true },
          },
        },
        {
          id: 'dmc',
          name: '鬼泣 5',
          folderId: 'games',
          coverAssetId: assets[1].id,
          conditions: {
            fileName: { operator: 'startsWith', values: ['601150_'] },
            directory: { path: '/library/Steam', recursive: true },
          },
        },
        {
          id: 'blade',
          name: '影之刃零',
          folderId: 'games',
          conditions: {
            fileName: { operator: 'startsWith', values: ['4115450_'] },
            directory: { path: '/library/Steam', recursive: true },
          },
        },
      ],
    };
    api.on({
      getForkLocalizedNames: () => ({ json: [] }),
      searchAssets: () => {
        const r = data.searchAssets({});
        return { json: { ...r, assets: { ...r.assets, items: [assets[0]], nextPage: null } } };
      },
    });
    await context.route('**/api/fork/album-categories', (route) =>
      route.fulfill({ json: { categories: [], groups: [] } }),
    );
    await context.route('**/api/fork/search-presets/catalog', (route) => route.fulfill({ json: catalog }));
    await page.goto(Route.savedSearches());
    await expect(page).toHaveURL(Route.albums());
    await expect(page.getByRole('main').getByRole('button', { name: /Steam 游戏/ })).toBeVisible();
    await expect(page.locator('article').first().locator('img')).toBeVisible();
    await page.screenshot({ path: info.outputPath(`overview-${width}-${theme}.png`) });
    expect(await page.getByRole('main').evaluate((e) => e.scrollWidth <= e.clientWidth)).toBe(true);
  });
}
