import { Route } from '#lib/route.ts';
import { expect, test } from '#test/medium/fixtures.ts';

const visualTest = test.extend({
  workerContext: [
    async ({ browser }, use, info) => {
      const context = await browser.newContext({
        baseURL: info.project.use.baseURL,
        serviceWorkers: 'block',
        locale: 'zh-CN',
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
  visualTest(`Chinese file rules at ${width}px in ${theme} mode`, async ({ page, api }, info) => {
    await page.setViewportSize({ width, height: 1000 });
    await page.emulateMedia({ colorScheme: theme });
    api.on({
      getForkLocalizedNames: () => ({ json: [] }),
      getUniqueOriginalPaths: () => ({ json: ['/library/Steam'] }),
    });
    await page.goto(width < 640 ? Route.search() : Route.photos());
    await page.getByRole('combobox').click();
    const more = page.getByRole('button', { name: '更多筛选', exact: true });
    await more.click();
    await page.getByRole('button', { name: '文件名匹配', exact: true }).click();
    await more.click();
    await page.getByRole('textbox', { name: '匹配值 · 每行一个' }).fill('601150_\n2638890_\n4115450_');
    await page.screenshot({ path: info.outputPath(`filename-${width}-${theme}.png`) });
    await more.click();
    await page.getByRole('button', { name: '所属目录', exact: true }).click();
    await more.click();
    await page.getByRole('combobox', { name: '图库目录路径' }).fill('/library/Steam');
    await expect(page.getByRole('region', { name: '已选条件' })).toContainText('/library/Steam');
    await page.screenshot({ path: info.outputPath(`directory-${width}-${theme}.png`) });
    const panel = page.getByTestId('search-filter-panel');
    expect(await panel.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
  });
}
