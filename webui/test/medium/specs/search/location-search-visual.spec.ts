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

for (const width of [1440, 390]) {
  visualTest(`Chinese place autocomplete at ${width}px`, async ({ page, api }, info) => {
    await page.setViewportSize({ width, height: 1000 });
    await page.emulateMedia({ colorScheme: width === 390 ? 'dark' : 'light' });
    api.on({
      getForkLocalizedNames: () => ({
        json: [
          {
            geonameId: 1,
            kind: 'city',
            scope: 'global',
            name: 'Munich',
            country: 'Germany',
            state: 'Bavaria',
            localizedName: '慕尼黑',
            aliases: ['慕尼黑', 'München'],
          },
        ],
      }),
      getSearchSuggestions: ({ params }) => ({ json: params.$type === 'city' ? ['Munich'] : [] }),
    });
    await page.goto(width < 640 ? Route.search() : Route.photos());
    await page.getByRole('combobox').click();
    await page.getByRole('button', { name: '地点', exact: true }).click();
    const section = page.getByTestId('search-location-section');
    await section.getByRole('combobox').fill('慕尼');
    const result = section.getByRole('option', { name: '慕尼黑 城市' });
    await expect(result).toBeVisible();
    await result.click();
    await expect(section.getByRole('button', { name: /移除/ })).toContainText('慕尼黑');
    const panel = page.getByTestId('search-filter-panel');
    expect(await panel.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
    await page.screenshot({ path: info.outputPath(`location-${width}.png`) });
  });
}
