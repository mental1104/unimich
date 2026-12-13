import { Route } from '#lib/route.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const width of [1440, 390]) {
  test(`finds places directly by partial name and alias at ${width}px`, async ({ page, api }, info) => {
    await page.setViewportSize({ width, height: 1000 });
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
      getSearchSuggestions: ({ params }) => ({
        json:
          params.$type === 'country'
            ? ['Germany', 'China']
            : params.$type === 'state'
              ? ['Bavaria']
              : ['Munich', 'Berlin'],
      }),
    });
    await page.goto(width < 640 ? Route.search() : Route.photos());
    await page.getByRole('combobox', { name: 'search_your_photos' }).click();
    await page.getByRole('button', { name: 'places', exact: true }).click();
    const section = page.getByTestId('search-location-section');
    const input = section.getByRole('combobox', { name: 'search_location_name' });
    await expect(input).toBeVisible();
    await expect(section.getByRole('option')).toHaveCount(0);
    await input.fill('慕尼');
    await expect(section.getByRole('option', { name: 'Munich city' })).toBeVisible();
    await input.press('ArrowDown');
    await expect(section.getByRole('option', { name: 'Munich city' })).toHaveAttribute('aria-selected', 'true');
    await input.press('Enter');
    await expect(section.getByRole('button', { name: /search_panel_remove/ })).toContainText('Munich');
    await expect(page.getByTestId('search-filter-panel')).toBeVisible();
    await page.screenshot({ path: info.outputPath(`location-search-${width}.png`) });
    // 搜索别名、忽略大小写和变音符；再次选中同一地点取消。
    await input.fill('MUNC');
    await section.getByRole('option', { name: 'Munich city' }).click();
    await expect(section.getByRole('button', { name: /search_panel_remove/ })).toHaveCount(0);
    await input.fill('nonexistent-place');
    await expect(section.getByRole('status')).toHaveText('no_results');
    await input.press('Escape');
    await expect(input).toHaveValue('');
    await expect(page.getByTestId('search-filter-panel')).toBeVisible();
    await input.fill('ger');
    await section.getByRole('option', { name: 'Germany country' }).click();
    await input.fill('bav');
    await section.getByRole('option', { name: 'Bavaria state' }).click();
    await input.fill('mun');
    await section.getByRole('option', { name: 'Munich city' }).click();
    await page.getByTestId('search-filter-actions').getByRole('button', { name: 'search', exact: true }).click();
    await expect
      .poll(() =>
        api.searchAssets.calls.some(
          ({ body }) => body.country === 'Germany' && body.state === 'Bavaria' && body.city === 'Munich',
        ),
      )
      .toBe(true);
  });
}

test('preserves saved location conditions when suggestions omit them', async ({ page, api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }), getSearchSuggestions: () => ({ json: [] }) });
  await page.goto(Route.search({ country: 'Saved Country', state: 'Saved State', city: 'Saved City' }));
  await page.getByRole('combobox', { name: 'search_your_photos' }).click();
  await page.getByRole('button', { name: 'places', exact: true }).click();
  const section = page.getByTestId('search-location-section');
  await expect(section.getByRole('button', { name: /search_panel_remove/ })).toHaveCount(3);
  await section.getByRole('combobox').fill('missing');
  await expect(section.getByRole('status')).toHaveText('no_results');
  await expect(section.getByRole('button', { name: /search_panel_remove/ })).toHaveCount(3);
});

test('ignores late suggestions after changing the country', async ({ page, api }) => {
  // 同一 worker 会复用上一个用例的窄屏，照片页只有桌面布局直接展示搜索框。
  await page.setViewportSize({ width: 1440, height: 1000 });
  let release = () => {};
  let waiting = false;
  const delayed = new Promise<void>((resolve) => (release = resolve));
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    getSearchSuggestions: async ({ params }) => {
      if (params.$type === 'country') return { json: ['Germany', 'China'] };
      if (params.$type === 'city') return { json: [] };
      if (params.country === 'Germany') {
        waiting = true;
        await delayed;
        return { json: ['Bavaria'] };
      }
      return { json: params.country === 'China' ? ['Zhejiang'] : [] };
    },
  });
  try {
    await page.goto(Route.photos());
    await page.getByRole('combobox', { name: 'search_your_photos' }).click();
    await page.getByRole('button', { name: 'places', exact: true }).click();
    const section = page.getByTestId('search-location-section');
    const input = section.getByRole('combobox');
    await input.fill('ger');
    await section.getByRole('option', { name: 'Germany country' }).click();
    await expect.poll(() => waiting).toBe(true);
    await input.fill('china');
    await section.getByRole('option', { name: 'China country' }).click();
    await input.fill('zhe');
    await expect(section.getByRole('option', { name: 'Zhejiang state' })).toBeVisible();
    release();
    await expect(section.getByRole('listbox')).toHaveAttribute('aria-busy', 'false');
    await input.fill('bav');
    await expect(section.getByRole('status')).toHaveText('no_results');
    await input.fill('zhe');
    await expect(section.getByRole('option', { name: 'Zhejiang state' })).toBeVisible();
  } finally {
    release();
  }
});
