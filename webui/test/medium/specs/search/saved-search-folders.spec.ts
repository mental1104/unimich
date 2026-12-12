import type { SearchPresetCatalog } from '#lib/queries/search-preset.query.ts';
import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const width of [1440, 390]) {
  test(`folder navigation, ordering and stable sizes at ${width}px`, async ({
    logger,
    page,
    context,
    data,
    api,
  }, info) => {
    await page.setViewportSize({ width, height: 1000 });
    const a = '11111111-1111-4111-8111-111111111111',
      b = '22222222-2222-4222-8222-222222222222',
      c = '33333333-3333-4333-8333-333333333333';
    const longName = 'Nintendo Switch 游戏截图合集';
    const catalog: SearchPresetCatalog = {
      folders: [
        { id: a, name: longName },
        { id: b, name: 'Steam 游戏' },
        { id: c, name: 'Empty folder' },
      ],
      presets: [
        { id: 'switch', name: 'Switch screenshots', folderId: a, conditions: { isFavorite: true } },
        { id: 'steam', name: 'Steam screenshots', folderId: b, conditions: { country: 'Japan' } },
      ],
    };
    const original = structuredClone(catalog.presets);
    const moves: unknown[] = [];
    let fail = false;
    const asset = factory.asset({ ownerId: data.user.id });
    data.addAssets([asset]);
    api.on({ getForkLocalizedNames: () => ({ json: [] }) });
    await context.route('**/api/fork/album-categories', (route) =>
      route.fulfill({ json: { categories: [], groups: [] } }),
    );
    await context.route('**/api/fork/search-presets/**', async (route) => {
      if (route.request().method() === 'GET') return route.fulfill({ json: catalog });
      expect(route.request().method()).toBe('PATCH');
      const path = new URL(route.request().url()).pathname;
      expect(path).toContain('/folders/');
      const id = path.split('/').at(-2)!;
      const body = route.request().postDataJSON();
      moves.push({ id, ...body });
      if (fail) return route.fulfill({ status: 500, json: { message: 'Synthetic sort failure' } });
      const folder = catalog.folders.find((f) => f.id === id)!;
      catalog.folders = catalog.folders.filter((f) => f.id !== id);
      const index =
        body.beforeId === null ? catalog.folders.length : catalog.folders.findIndex((f) => f.id === body.beforeId);
      catalog.folders.splice(index, 0, folder);
      return route.fulfill({ status: 204 });
    });
    const regular = factory.album({ albumName: 'Regular in same group', customGroupName: longName });
    data.addAlbums(regular).addAlbums(factory.album({ albumName: 'Another regular', customGroupName: 'Regular only' }));
    await page.goto(Route.savedSearches({ folderId: a }));
    await expect(page).toHaveURL(Route.albumGroups({ folderId: a }));
    const main = page.getByRole('main');
    await expect(main.getByRole('heading', { name: 'Switch screenshots', exact: true })).toBeVisible();
    await expect(main.getByTestId('album-card')).toHaveCount(1);
    await expect(main.getByRole('link', { name: regular.albumName })).toHaveAttribute(
      'href',
      `${Route.viewAlbum(regular)}?folderId=${a}`,
    );
    expect(await main.evaluate((e) => e.scrollWidth <= e.clientWidth)).toBe(true);
    await expect(main.getByRole('heading', { name: 'Steam screenshots', exact: true })).toHaveCount(0);
    const openSidebar = async () => {
      if (width < 640) {
        await page.getByRole('button', { name: 'main_menu', exact: true }).click();
        await expect(page.getByTestId('sidebar-parent')).toHaveCSS('width', '256px');
      }
    };
    await openSidebar();
    const switchLink = page.getByRole('link', { name: longName, exact: true });
    const steamLink = page.getByRole('link', { name: 'Steam 游戏', exact: true });
    const metrics = async (link: typeof switchLink) =>
      link.evaluate((e) => ({
        font: getComputedStyle(e).fontSize,
        weight: getComputedStyle(e).fontWeight,
        icon: e.querySelector('svg')!.getBoundingClientRect().width,
      }));
    await expect(switchLink).toHaveAttribute('aria-current', 'page');
    await expect(
      page.locator('#saved-search-rule-tree').getByRole('link', { name: 'Regular only', exact: true }),
    ).toHaveAttribute('href', Route.albumGroups({ group: 'Regular only' }));
    const selected = await metrics(switchLink);
    expect(selected).toEqual(await metrics(steamLink));
    expect(selected.icon).toBe(18);
    const url = page.url();
    const toggle = page.getByRole('button', { name: `saved_searches_toggle_folder: ${longName}`, exact: true });
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');
    expect(page.url()).toBe(url);
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    expect(page.url()).toBe(url);
    await steamLink.click();
    await expect(page).toHaveURL(Route.albumGroups({ folderId: b }));
    await expect(main.getByRole('heading', { name: 'Steam screenshots', exact: true })).toBeVisible();
    await expect(main.getByRole('heading', { name: 'Switch screenshots', exact: true })).toHaveCount(0);
    await openSidebar();
    expect(await metrics(steamLink)).toEqual(selected);
    expect(await metrics(switchLink)).toEqual(selected);
    await switchLink.click();
    await page.screenshot({ path: info.outputPath(`selected-folder-${width}.png`) });
    await page.getByRole('button', { name: 'saved_searches_folder_down', exact: true }).click();
    await expect.poll(() => catalog.folders.map((f) => f.id)).toEqual([b, a, c]);
    await openSidebar();
    await expect(page.locator('#saved-search-rule-tree a[href*="folderId="]').first()).toHaveText('Steam 游戏');
    await switchLink.dragTo(steamLink, { targetPosition: { x: 50, y: 2 } });
    await expect.poll(() => catalog.folders.map((f) => f.id)).toEqual([a, b, c]);
    expect(page.url()).toBe(url);
    await page.getByRole('link', { name: 'Empty folder', exact: true }).click();
    await expect(main.getByText('saved_searches_empty_folder', { exact: true })).toBeVisible();
    await expect(main.locator('article')).toHaveCount(0);
    await main.getByRole('button', { name: 'saved_searches_new', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('combobox', { name: 'saved_searches_folder' })).toHaveValue(c);
    await dialog.getByRole('button', { name: 'cancel', exact: true }).click();
    const before = catalog.folders.map((f) => f.id);
    fail = true;
    await page.getByRole('button', { name: 'saved_searches_folder_up', exact: true }).click();
    await expect.poll(() => moves.length).toBe(3);
    expect(catalog.folders.map((f) => f.id)).toEqual(before);
    await expect.poll(() => logger.error.calls.length).toBeGreaterThanOrEqual(2);
    expect(logger.error).toHaveBeenCalledWith(/500/);
    fail = false;
    await page.reload();
    await expect(main.getByText('saved_searches_empty_folder', { exact: true })).toBeVisible();
    expect(catalog.presets).toEqual(original);
    await page.goto(Route.savedSearches({ folderId: 'unknown' }));
    await expect(main.getByText('saved_searches_folder_missing')).toBeVisible();
    await expect(main.getByTestId('smart-album-card')).toHaveCount(0);
  });
}
