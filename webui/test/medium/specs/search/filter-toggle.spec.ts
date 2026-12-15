import { Route } from '#lib/route.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const width of [1440, 640]) {
  test(`clears selected search criteria by clicking them again at ${width}px`, async ({ page, api, context }) => {
    await page.setViewportSize({ width, height: 1000 });
    await context.route('**/api/fork/search-presets/catalog', (route) =>
      route.fulfill({ json: { folders: [], presets: [] } }),
    );
    api.on({ getForkLocalizedNames: () => ({ json: [] }) });
    await page.goto(Route.photos());
    await page.getByRole('combobox', { name: 'search_your_photos' }).click();
    const panel = page.getByTestId('search-filter-panel');
    await page.getByRole('button', { name: 'search_panel_more', exact: true }).click();
    await panel.getByRole('button', { name: 'photoStudy.portrait', exact: true }).click();
    const layout = panel.getByRole('button', { name: 'photoStudy.layout_axisCenter', exact: true });
    const waist = panel.getByRole('button', { name: 'gear.shot_waist', exact: true });
    const edge = panel.getByRole('button', { name: 'photoStudy.layout_farLeft' });
    await edge.click();
    await expect(edge).toHaveAttribute('aria-pressed', 'true');
    await edge.click();
    for (const [tab, count] of [
      ['grid', 9],
      ['heat', 100],
    ] as const) {
      await panel.getByRole('button', { name: 'photoStudy.' + tab, exact: true }).click();
      const cells = panel.getByRole('group', { name: 'photography_research.fields.placement' }).getByRole('button');
      await expect(cells).toHaveCount(count);
      await cells.last().click();
      await expect(cells.last()).toHaveAttribute('aria-pressed', 'true');
      await cells.last().click();
    }
    await panel.getByRole('button', { name: 'photoStudy.axisMode' }).click();
    await layout.click();
    await waist.click();
    await expect(layout).toHaveAttribute('aria-pressed', 'true');
    await expect(waist).toHaveAttribute('aria-pressed', 'true');
    const small = panel.getByRole('button', { name: 'gear.shot_staffage', exact: true });
    await small.click();
    await expect(waist).toHaveAttribute('aria-pressed', 'false');
    const right = panel.getByRole('button', { name: 'photoStudy.layout_pointBR', exact: true });
    await right.click();
    await expect(right).toHaveAttribute('aria-pressed', 'true');
    await panel.getByRole('button', { name: 'photoStudy.lines', exact: true }).click();
    const low = panel.getByRole('button', { name: 'photoStudy.layout_pointLow', exact: true });
    await low.click();
    await expect(low).toHaveAttribute('aria-pressed', 'true');
    await waist.click();
    await expect(small).toHaveAttribute('aria-pressed', 'false');
    await expect(layout).toHaveAttribute('aria-pressed', 'false');
    await waist.click();
    for (const name of ['media', 'image', 'video', 'favorites', 'rating'])
      await expect(panel.getByRole('button', { name, exact: true })).toHaveCount(0);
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
    await expect(page.getByRole('button', { name: 'search_panel_save', exact: true })).toBeVisible();
  });
}
