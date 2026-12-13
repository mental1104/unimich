import type { SearchPresetCatalog } from '#lib/queries/search-preset.query.ts';
import { Route } from '#lib/route.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const width of [1440, 640]) {
  test(`saves and reuses strict file rules at ${width}px`, async ({ page, api, context }, info) => {
    await page.setViewportSize({ width, height: 1000 });
    api.on({
      getForkLocalizedNames: () => ({ json: [] }),
      getUniqueOriginalPaths: () => ({ json: ['/library/Steam'] }),
    });
    const catalog: SearchPresetCatalog = { folders: [], presets: [] };
    await context.route('**/api/fork/album-categories', (route) =>
      route.fulfill({ json: { categories: [], groups: [] } }),
    );
    await context.route('**/api/fork/search-presets/catalog', (route) => route.fulfill({ json: catalog }));
    await context.route('**/api/fork/search-presets', async (route) => {
      expect(route.request().method()).toBe('POST');
      const body = route.request().postDataJSON();
      expect(body.conditions).toEqual({
        fileName: { operator: 'startsWith', values: ['GameA_', 'GameB_'] },
        directory: { path: '/library/Steam', recursive: true },
      });
      const preset = { id: 'game-fixtures', name: body.name, conditions: body.conditions, folderId: null };
      catalog.presets.push(preset);
      await route.fulfill({ json: preset, status: 201 });
    });
    await page.goto(Route.photos());
    await page.getByRole('combobox', { name: 'search_your_photos' }).click();
    await page.getByRole('button', { name: 'search_panel_more', exact: true }).click();
    await page.getByRole('button', { name: 'search_file_name', exact: true }).click();
    await page.getByRole('textbox', { name: 'search_file_values' }).fill('GameA_\nGameB_');
    await page.screenshot({ path: info.outputPath('filename-rules.png') });
    await page.getByRole('button', { name: 'search_directory', exact: true }).click();
    await page.getByRole('combobox', { name: 'search_directory_path' }).fill('/library/Steam');
    await page.screenshot({ path: info.outputPath('directory-rules.png') });
    await page.getByRole('button', { name: 'search_panel_save', exact: true }).click();
    const dialog = page.locator('[role="dialog"][aria-modal="true"]');
    await dialog.getByRole('textbox').fill('Game screenshots');
    await dialog.getByRole('button', { name: 'save', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    await page.goto(Route.savedSearches() + '?ruleId=game-fixtures');
    await expect(page.getByRole('main').getByText('Game screenshots', { exact: true })).toBeVisible();
    const calls = api.searchAssets.calls;
    expect(
      calls.some(
        ({ body }) =>
          body.filter?.originalPath?.startsWith === '/library/Steam/' &&
          body.filter?.or?.[0]?.originalFileName?.startsWith === String.raw`GameA\_`,
      ),
    ).toBe(true);
    await page.reload();
    await expect(page.getByRole('main').getByText('Game screenshots', { exact: true })).toBeVisible();
    await page.getByRole('main').getByRole('button', { name: 'edit', exact: true }).click();
    await expect(dialog).toContainText('GameA_');
    await expect(dialog).toContainText('/library/Steam');
    await dialog.getByRole('combobox', { name: 'filter_by' }).selectOption('fileName');
    await dialog.getByRole('textbox', { name: 'saved_searches_condition_value' }).fill('GameC_');
    await dialog.getByRole('button', { name: 'saved_searches_add_condition', exact: true }).click();
    await expect(dialog).toContainText('GameC_');
    await expect(dialog).not.toContainText('GameA_');
    await expect(dialog).toContainText('/library/Steam');
    await page.screenshot({ path: info.outputPath('saved-file-rules.png') });
    await dialog.getByRole('button', { name: 'cancel', exact: true }).click();
  });
}
