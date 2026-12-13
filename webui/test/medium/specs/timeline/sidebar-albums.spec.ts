import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AlbumUserRole } from '@immich/sdk';

for (const width of [1440, 390]) {
  test(`recent albums toggle aligns with shared group navigation and preserves navigation at ${width}px`, async ({
    page,
    data,
    api,
  }) => {
    await page.setViewportSize({ width, height: 960 });
    api.on({
      getForkLocalizedNames: () => ({ json: [] }),
      getMyPreferences: () => ({
        json: factory.preferences({
          folders: { enabled: true, sidebarWeb: true },
          recentlyAdded: { sidebarWeb: true },
        }),
      }),
    });
    await page.route('**/api/fork/search-presets/catalog', (route) =>
      route.fulfill({ json: { folders: [], presets: [] } }),
    );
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
    const links = await sidebar
      .getByRole('link')
      .evaluateAll((items) => items.map((item) => item.getAttribute('href')));
    expect(links).not.toContain(Route.folders());
    expect(links).not.toContain(Route.recentlyAdded());
    expect(links.slice(-2)).toEqual([Route.pendingAlbums(), Route.trash()]);
    const toggle = sidebar.getByRole('button', { name: 'albums_toggle', exact: true });
    const searches = sidebar.getByRole('button', { name: 'album_groups_toggle', exact: true });
    const link = sidebar.getByRole('link', { name: 'albums', exact: true });
    await expect(sidebar.getByRole('link', { name: 'saved_searches', exact: true })).toHaveCount(0);
    const recent = sidebar.getByRole('link', { name: album.albumName });
    await expect(recent).toBeVisible();
    const explore = sidebar.getByRole('link', { name: 'explore', exact: true });
    const rowLayout = (row: HTMLElement | SVGElement) => ({
      height: row.getBoundingClientRect().height,
      iconLeft: row.querySelector('svg')!.getBoundingClientRect().left,
      iconWidth: row.querySelector('svg')!.getBoundingClientRect().width,
      textLeft: row.querySelector('span.truncate')!.getBoundingClientRect().left,
    });
    expect(await link.evaluate(rowLayout)).toEqual(await explore.evaluate(rowLayout));
    // 大组改为整行按钮，比较两个折叠箭头的位置。
    const x = await toggle.locator('svg').evaluate((el) => el.getBoundingClientRect().left);
    expect(x).toBe(
      await searches
        .locator('svg')
        .last()
        .evaluate((el) => el.getBoundingClientRect().left),
    );
    await expect(sidebar.getByRole('link', { name: 'all_albums', exact: true })).toHaveCount(0);
    expect(x).toBeGreaterThan(await link.evaluate((el) => el.getBoundingClientRect().left));
    await toggle.click();
    await expect(recent).toBeHidden();
    await expect(searches).toBeHidden();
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

test('edits recent albums in place and leaves viewer links alone', async ({ page, data, api }) => {
  await page.setViewportSize({ width: 1440, height: 960 });
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.route('**/api/fork/search-presets/catalog', (route) =>
    route.fulfill({ json: { folders: [{ id: crypto.randomUUID(), name: 'Japan' }], presets: [] } }),
  );
  await page.route('**/api/fork/album-categories', (route) => route.fulfill({ json: { categories: [], groups: [] } }));
  const owner = factory.user();
  const album = factory.album({
    albumName: 'Kyoto',
    customGroupName: 'Travel',
    description: 'Spring',
    albumUsers: [{ role: AlbumUserRole.Owner, user: data.user }],
  });
  const shared = (role: AlbumUserRole) =>
    factory.album({
      albumName: role,
      shared: true,
      albumUsers: [
        { role: AlbumUserRole.Owner, user: owner },
        { role, user: data.user },
      ],
    });
  data.addAlbums([album, shared(AlbumUserRole.Editor), shared(AlbumUserRole.Viewer)]);
  await page.goto(Route.photos());
  const link = (name: string) => page.locator('#recent-albums').getByRole('link', { name, exact: true });
  const dialog = page.getByRole('dialog');
  await link(AlbumUserRole.Viewer).click({ button: 'right' });
  await expect(dialog).toHaveCount(0);
  await link(AlbumUserRole.Editor).click({ button: 'right' });
  const name = dialog.getByRole('textbox', { name: 'album_name', exact: true });
  await expect(name).toHaveValue(AlbumUserRole.Editor);
  await name.fill('Discard');
  await page.keyboard.press('Escape');
  await expect(dialog).toHaveCount(0);
  expect(api.updateAlbumInfo).not.toHaveBeenCalled();
  await link('Kyoto').click({ button: 'right' });
  await expect(name).toHaveValue('Kyoto');
  const group = dialog.getByRole('textbox', { name: 'custom_group' });
  const description = dialog.getByRole('textbox', { name: 'description', exact: true });
  await expect(group).toHaveValue('Travel');
  await expect(description).toHaveValue('Spring');
  await name.fill('Osaka');
  await group.fill('Japan');
  await description.fill('Summer');
  await dialog.locator('button[type=submit]').click();
  await expect(dialog).toHaveCount(0);
  expect(api.updateAlbumInfo).toHaveBeenCalledWith({
    params: { id: album.id },
    body: { albumName: 'Osaka', customGroupName: 'Japan', description: 'Summer' },
  });
  await expect(page).toHaveURL(Route.photos());
  await expect(link('Osaka')).toHaveAttribute('href', Route.viewAlbum(album));
});
