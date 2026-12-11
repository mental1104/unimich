import { Route } from '#lib/route.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const width of [1440, 640]) {
  test(`clears selected search criteria by clicking them again at ${width}px`, async ({ page, api }, info) => {
    await page.setViewportSize({ width, height: 1000 });
    api.on({ getForkLocalizedNames: () => ({ json: [] }) });
    await page.goto(Route.photos());
    await page.getByRole('combobox', { name: 'search_your_photos' }).click();
    const media = page.getByRole('group', { name: 'media', exact: true });
    await expect(media.getByRole('button', { name: 'all', exact: true })).toHaveCount(0);
    const image = media.getByRole('button', { name: 'image', exact: true });
    await image.click();
    await expect(image).toHaveAttribute('aria-pressed', 'true');
    await page.screenshot({ path: info.outputPath('media-selected.png') });
    await image.click();
    await expect(image).toHaveAttribute('aria-pressed', 'false');
    await expect(page.getByRole('button', { name: 'search_panel_save', exact: true })).toHaveCount(0);
    await page.screenshot({ path: info.outputPath('media-cleared.png') });
    await page.getByRole('button', { name: 'search_panel_more', exact: true }).click();
    await page.getByRole('button', { name: 'resolution', exact: true }).click();
    const resolution = page.locator('#resolution-selection');
    await expect(resolution.getByRole('button', { name: 'all', exact: true })).toHaveCount(0);
    const hd = resolution.getByRole('button', { name: /1080P/ });
    await hd.click();
    await expect(hd).toHaveAttribute('aria-pressed', 'true');
    await hd.click();
    await expect(hd).toHaveAttribute('aria-pressed', 'false');
    await page.getByRole('button', { name: 'albums', exact: true }).click();
    await expect(
      page.getByRole('button', { name: 'search_filter_display_option_all_albums', exact: true }),
    ).toHaveCount(0);
    const album = page.getByRole('button', { name: 'search_filter_display_option_in_album', exact: true });
    await album.click();
    await expect(album).toHaveAttribute('aria-pressed', 'true');
    await album.click();
    await expect(album).toHaveAttribute('aria-pressed', 'false');
    await expect(page.getByRole('button', { name: 'search_panel_save', exact: true })).toHaveCount(0);
  });
}
