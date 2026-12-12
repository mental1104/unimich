import { Route } from '#lib/route.ts';
import { expect, test } from '#test/medium/fixtures.ts';

// 使用相同 Mock API 和清理断言，只为中文视觉验收替换工作上下文的语言。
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
  [640, 'light'],
  [390, 'dark'],
] as const) {
  visualTest(`Chinese search panel at ${width}px in ${theme} mode`, async ({ page, api, data }, info) => {
    await page.setViewportSize({ width, height: 1000 });
    await page.emulateMedia({ colorScheme: theme });
    data.userConfig.machineLearning.enabled = true;
    data.userConfig.machineLearning.clip.enabled = true;
    api.on({ getForkLocalizedNames: () => ({ json: [] }) });
    await page.goto(width < 640 ? Route.search() : Route.photos());
    await page.getByRole('combobox').click();
    const panel = page.getByTestId('search-filter-panel');
    await expect(panel).toBeVisible();
    await expect(panel.getByText('搜索照片备注、文件名、完整路径或文件夹及 OCR，智能搜图作为补充。')).toBeVisible();
    await expect(panel.getByRole('button', { name: '画面', exact: false })).toHaveCount(0);
    await page.screenshot({ path: info.outputPath(`search-panel-${width}-${theme}.png`) });
    await page.getByRole('group', { name: '媒体', exact: true }).getByRole('button').first().click();
    await page.getByRole('button', { name: '更多筛选', exact: true }).click();
    const catalog = page.getByTestId('search-filter-catalog');
    const buttons = catalog.getByRole('button');
    const bounds = await buttons.evaluateAll((items) =>
      items.map((item) => {
        const rect = item.getBoundingClientRect();
        return { width: rect.width, height: rect.height };
      }),
    );
    expect(bounds.length).toBeGreaterThan(10);
    expect(Math.max(...bounds.map((item) => item.width)) - Math.min(...bounds.map((item) => item.width))).toBeLessThan(
      2,
    );
    expect(bounds.every((item) => item.height === 44)).toBe(true);
    await catalog.scrollIntoViewIfNeeded();
    await page.screenshot({ path: info.outputPath(`search-catalog-all-${width}-${theme}.png`) });
    await page.getByRole('searchbox').fill('相机');
    await expect(page.getByRole('button', { name: '相机＋镜头', exact: true })).toBeVisible();
    await page.screenshot({ path: info.outputPath(`search-catalog-${width}-${theme}.png`) });
    const actions = page.getByTestId('search-filter-actions');
    const panelBounds = await panel.boundingBox();
    const actionBounds = await actions.boundingBox();
    expect(actionBounds!.y + actionBounds!.height).toBeLessThanOrEqual(panelBounds!.y + panelBounds!.height + 1);
    expect(panelBounds!.x + panelBounds!.width).toBeLessThanOrEqual(width);
    expect(await panel.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
  });
}
