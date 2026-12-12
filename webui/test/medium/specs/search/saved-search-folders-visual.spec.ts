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
  test(`selected Chinese folder ${width} ${theme}`, async ({ page, context, data, api }, info) => {
    await page.setViewportSize({ width, height: 1000 });
    await page.emulateMedia({ colorScheme: theme });
    const asset = factory.asset({ ownerId: data.user.id });
    data.addAssets([asset]);
    data.addAlbums(
      factory.album({
        albumName: '精选游戏截图',
        customGroupName: 'Nintendo Switch 游戏截图合集',
        albumThumbnailAssetId: asset.id,
      }),
    );
    const catalog: SearchPresetCatalog = {
      folders: [
        { id: 'switch', name: 'Nintendo Switch 游戏截图合集' },
        { id: 'steam', name: 'Steam 游戏' },
        { id: 'tags', name: '标签' },
        { id: 'camera', name: '相机' },
      ],
      presets: [
        {
          id: 'rule',
          name: 'Nintendo Switch 截图',
          folderId: 'switch',
          conditions: {
            fileName: { operator: 'startsWith', values: ['Switch_'] },
            directory: { path: '/library/Switch', recursive: true },
          },
        },
        { id: 'other', name: '其他分组的规则', folderId: 'steam', conditions: { isFavorite: true } },
      ],
    };
    api.on({ getForkLocalizedNames: () => ({ json: [] }) });
    await context.route('**/api/fork/album-categories', (route) =>
      route.fulfill({ json: { categories: [], groups: [] } }),
    );
    await context.route('**/api/fork/search-presets/catalog', (route) => route.fulfill({ json: catalog }));
    await page.goto(Route.savedSearches({ folderId: 'switch' }));
    await expect(page.getByRole('heading', { name: 'Nintendo Switch 截图', exact: true })).toBeVisible();
    await expect(page.getByTestId('smart-album-card')).toHaveCount(1);
    await expect(page.getByTestId('album-card')).toHaveCount(1);
    await expect(page.getByRole('link', { name: '智能相册', exact: true })).toHaveCount(0);
    const details = page.getByRole('button', { name: '显示详情', exact: true });
    if (await details.isVisible()) await details.click();
    await page.screenshot({ path: info.outputPath(`mixed-${width}.png`) });
    if (width < 640) await page.getByRole('button', { name: '主菜单', exact: true }).click();
    const first = page.getByRole('link', { name: 'Nintendo Switch 游戏截图合集', exact: true });
    const other = page.getByRole('link', { name: 'Steam 游戏', exact: true });
    await expect(first).toHaveAttribute('aria-current', 'page');
    const measure = async (link: typeof first) =>
      link.evaluate((e) => ({
        font: getComputedStyle(e).fontSize,
        weight: getComputedStyle(e).fontWeight,
        width: e.querySelector('svg')!.getBoundingClientRect().width,
      }));
    expect(await measure(first)).toEqual(await measure(other));
    await page.screenshot({ path: info.outputPath(`folder-${width}-${theme}.png`) });
  });
}
