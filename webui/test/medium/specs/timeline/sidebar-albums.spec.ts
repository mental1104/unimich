import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const width of [1440, 390]) {
  test(`recent albums toggle aligns with saved searches and preserves navigation at ${width}px`, async ({
    page,
    data,
    api,
  }) => {
    await page.setViewportSize({ width, height: 960 });
    api.on({ getForkLocalizedNames: () => ({ json: [] }) });
    await page.route('**/api/fork/album-categories', (route) =>
      route.fulfill({ json: { categories: [], groups: [] } }),
    );
    const album = factory.album({ albumName: 'Sidebar album' });
    data.addAlbums(album);
    const sidebar = page.getByTestId('sidebar-parent');
    const openSidebar = async () => {
      if (width === 390) await page.getByRole('button', { name: 'main_menu', exact: true }).click();
      await expect(sidebar).toHaveCSS('width', '256px');
    };
    await page.goto(Route.photos());
    await openSidebar();
    const toggle = sidebar.getByRole('button', { name: 'albums_toggle', exact: true });
    const searches = sidebar.getByRole('button', { name: 'saved_searches_toggle', exact: true });
    const link = sidebar.getByRole('link', { name: 'albums', exact: true });
    const recent = sidebar.getByRole('link', { name: album.albumName });
    await expect(recent).toBeVisible();
    const x = await toggle.evaluate((el) => el.getBoundingClientRect().left);
    expect(x).toBe(await searches.evaluate((el) => el.getBoundingClientRect().left));
    expect(x).toBeGreaterThan(await link.evaluate((el) => el.getBoundingClientRect().left));
    await toggle.click();
    await expect(recent).toBeHidden();
    await expect(page).toHaveURL(Route.photos());
    await page.reload();
    await openSidebar();
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await toggle.press('Enter');
    await expect(recent).toHaveAttribute('href', Route.viewAlbum(album));
    await link.click();
    await expect(page).toHaveURL(Route.albums());
  });
}
