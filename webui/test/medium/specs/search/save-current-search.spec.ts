import type { SearchPresetCatalog } from '#lib/queries/search-preset.query.ts';
import { Route } from '#lib/route.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const width of [1440, 640]) {
  test(`saves current criteria to a sidebar group at ${width}px`, async ({ page, context, api }, info) => {
    await page.setViewportSize({ width, height: 960 });
    api.on({ getForkLocalizedNames: () => ({ json: [] }) });
    await page.addInitScript(() => {
      if (location.protocol.startsWith('http')) localStorage.setItem('immich.scene-stacks', 'false');
    });
    const catalog: SearchPresetCatalog = { folders: [{ id: 'trips', name: 'Trips' }], presets: [] };
    let writes = 0;
    await context.route('**/api/fork/album-categories', (route) =>
      route.fulfill({ json: { categories: [], groups: [] } }),
    );
    await context.route('**/api/fork/search-presets/catalog', (route) => route.fulfill({ json: catalog }));
    await context.route('**/api/fork/search-presets', async (route) => {
      expect(route.request().method()).toBe('POST');
      const body = route.request().postDataJSON();
      expect(body).toMatchObject({
        name: 'Trip photos',
        folderId: 'trips',
        conditions: { query: { value: 'IMG_1234', type: 'smart' }, mediaType: 'image', rating: 4, isFavorite: true },
      });
      writes++;
      const preset = { id: 'trip-photos', ...body };
      catalog.presets.push(preset);
      await route.fulfill({ json: preset, status: 201 });
    });
    await page.goto(Route.photos());
    const input = page.getByRole('combobox', { name: 'search_your_photos' });
    await input.click();
    await expect(page.getByRole('button', { name: 'search_preset_register', exact: true })).toHaveCount(0);
    const save = page.getByRole('button', { name: 'search_panel_save', exact: true });
    await expect(save).toBeVisible();
    await input.fill('IMG_1234');
    await expect(save).toBeVisible();
    await page.screenshot({ path: info.outputPath('selected-conditions.png') });
    await save.click();
    const dialog = page.locator('[role="dialog"][aria-modal="true"]');
    await expect(dialog).toBeVisible();
    const image = dialog.getByRole('button', { name: 'image', exact: true });
    await image.click();
    await expect(image).toHaveAttribute('aria-pressed', 'true');
    await image.click();
    await expect(image).toHaveAttribute('aria-pressed', 'false');
    await image.click();
    await dialog.getByRole('button', { name: '★★★★', exact: true }).click();
    await dialog.getByRole('button', { name: 'favorites', exact: true }).click();
    await dialog.getByRole('textbox').fill('Trip photos');
    await dialog.getByRole('combobox').selectOption('trips');
    await expect(dialog.getByRole('button', { name: 'edit', exact: true })).toHaveCount(0);
    await page.screenshot({ path: info.outputPath('save-to-group.png') });
    await dialog.getByRole('button', { name: 'save', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    expect(writes).toBe(1);
    await expect(input).toHaveValue('IMG_1234');
    if (width < 768) await page.getByRole('button', { name: 'main_menu', exact: true }).click();
    await expect(page.getByRole('link', { name: 'Trip photos', exact: true })).toBeVisible();
  });
}
