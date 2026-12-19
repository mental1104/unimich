import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AlbumUserRole } from '@immich/sdk';

const smartId = crypto.randomUUID();
const ids = [crypto.randomUUID(), crypto.randomUUID(), crypto.randomUUID()];

test.beforeEach(async ({ api, context, data }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const asset = factory.asset();
  data.addAssets(asset);
  data.addAlbums(
    ['One', 'Two', 'Three'].map((albumName, i) =>
      factory.album({ id: ids[i], albumName, customGroupName: i === 2 ? 'Away' : 'Mixed' }),
    ),
  );
  const category = { id: crypto.randomUUID(), name: 'Trips' };
  const empty = { id: crypto.randomUUID(), name: 'Empty' };
  const labels: Record<string, string> = {};
  const groups = new Map([['Away', category.id]]);
  const folder = { id: crypto.randomUUID(), name: 'Mixed' };
  const folders = [folder];
  await context.route('**/api/fork/search-presets/folders', (r) => {
    folders.push({ id: crypto.randomUUID(), name: r.request().postDataJSON().name });
    return r.fulfill({ json: {} });
  });
  const rule = {
    id: smartId,
    folderId: folder.id as string | null,
    name: 'Automatic',
    conditions: { city: 'Kyoto' },
    coverAssetId: asset.id,
  };
  await context.route('**/api/fork/album-categories', (r) =>
    r.fulfill({
      json: {
        categories: [category, empty],
        labels,
        groups: [...groups].map(([groupName, categoryId]) => ({ groupName, categoryId })),
      },
    }),
  );
  await context.route('**/api/fork/album-categories/group', (r) => {
    const { groupName, categoryId, displayName } = r.request().postDataJSON();
    if (displayName) labels[groupName] = displayName;
    if (categoryId) groups.set(groupName, categoryId);
    else groups.delete(groupName);
    return r.fulfill({ json: {} });
  });
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: folders.filter((item) => item.name), presets: [rule] } }),
  );
  await context.route('**/api/fork/search-presets/folders/' + folder.id, (r) => {
    if (r.request().method() === 'DELETE') {
      folder.name = '';
      rule.folderId = null;
    } else folder.name = r.request().postDataJSON().name;
    return r.fulfill({ json: {} });
  });
  await context.route('**/api/fork/search-presets/' + rule.id + '/position', (r) => {
    rule.folderId = r.request().postDataJSON().folderId;
    return r.fulfill({ json: {} });
  });
});

test('group menu moves, renames and removes a mixed group without deleting its albums', async ({ page, api }) => {
  await page.goto(Route.albums());
  const nav = page.getByRole('navigation', { name: 'album_group_navigation' });
  const group = (name: string) => nav.getByRole('button', { name: new RegExp(name) });
  const dialog = page.getByRole('dialog');
  const command = async (name: string, action: string) => {
    await group(name).click({ button: 'right' });
    await page.getByRole('menuitem', { name: action, exact: true }).click();
    await expect(dialog).toBeVisible();
  };
  const save = async () => {
    await dialog.locator('button[type=submit]').click();
    await expect(dialog).toHaveCount(0);
  };
  await group('Mixed').click();
  await command('Mixed', 'album_move_category');
  await dialog.locator('select').selectOption({ label: 'Trips' });
  await save();
  expect(api.updateAlbumInfo).not.toHaveBeenCalled();
  await page.getByRole('main').getByRole('button', { name: 'Trips', exact: true }).click();
  await group('Mixed').click();
  await command('Mixed', 'rename');
  await dialog.getByRole('textbox').fill('Away');
  await expect(dialog.locator('button[type=submit]')).toBeDisabled();
  await dialog.getByRole('textbox').fill('Journey');
  await save();
  await expect(group('Journey')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByTestId('smart-album-card')).toHaveCount(1);
  await command('Journey', 'delete');
  await dialog.getByRole('button', { name: 'cancel' }).click();
  await command('Journey', 'delete');
  await save();
  await page.reload();
  await page.getByRole('main').getByRole('button', { name: 'album_category_default', exact: true }).click();
  await group('ungrouped').click();
  await expect(page.getByTestId('album-card')).toHaveCount(2);
  await expect(page.getByTestId('smart-album-card')).toHaveCount(1);
  for (const id of ids.slice(0, 2)) {
    for (const customGroupName of ['Journey', null])
      expect(api.updateAlbumInfo).toHaveBeenCalledWith({ params: { id }, body: { customGroupName } });
  }
  expect(api.updateAlbumInfo.calls).toHaveLength(4);
});

for (const view of ['grid', 'list', 'smart']) {
  test('moves one album from ' + view + ' without moving siblings', async ({ page, api }) => {
    await page.goto(Route.albums());
    if (view === 'list') await page.getByRole('button', { name: 'list', exact: true }).click();
    const card =
      view === 'list'
        ? page.getByRole('row').filter({ hasText: 'One' })
        : page.getByRole('main').getByRole('link', { name: view === 'smart' ? 'Automatic' : 'One', exact: true });
    await card.click({ button: 'right' });
    await page.getByRole('menuitem', { name: 'album_move_category' }).click();
    const dialog = page.getByRole('dialog');
    const target = view === 'grid' ? 'Empty' : view === 'smart' ? 'album_category_default' : 'Trips';
    if (view === 'smart') await dialog.locator('select').last().selectOption({ label: 'ungrouped' });
    else await dialog.locator('select').first().selectOption({ label: target });
    if (view === 'grid') await expect(dialog.getByRole('textbox')).toHaveValue('Empty');
    await dialog.locator('button[type=submit]').click();
    await expect(dialog).toHaveCount(0);
    await page.reload();
    await page.getByRole('main').getByRole('button', { name: target, exact: true }).click();
    await expect(card).toBeVisible();
    if (view !== 'smart') await expect(page.getByRole('main').getByText('Two', { exact: true })).toHaveCount(0);
    if (view !== 'smart')
      expect(api.updateAlbumInfo).toHaveBeenCalledWith({
        params: { id: ids[0] },
        body: { customGroupName: view === 'grid' ? 'Empty' : 'Away' },
      });
    expect(api.updateAlbumInfo.calls).toHaveLength(view === 'smart' ? 0 : 1);
    if (view === 'list') await page.getByRole('button', { name: 'covers', exact: true }).click();
  });
}

test('sidebar offers the same group and single-album commands on the albums page', async ({ page, api }) => {
  await page.setViewportSize({ width: 1440, height: 960 });
  await page.goto(Route.albums());
  const tree = page.getByTestId('album-directory');
  const dialog = page.getByRole('dialog');
  await expect(tree.getByText('Away')).toHaveCount(0);
  await tree.getByRole('link', { name: 'Mixed', exact: true }).click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'rename', exact: true }).click();
  await expect(dialog.getByRole('textbox')).toHaveValue('Mixed');
  await dialog.getByRole('button', { name: 'cancel' }).click();
  const toggle = tree.getByRole('button', { name: /saved_searches_toggle_folder: Mixed/ });
  if ((await toggle.getAttribute('aria-expanded')) !== 'true') await toggle.click();
  for (const name of ['One', 'Automatic']) {
    await tree.getByRole('link', { name, exact: true }).click({ button: 'right' });
    await page.getByRole('menuitem', { name: 'album_move_category' }).click();
    await expect(dialog.getByText(name, { exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'cancel' }).click();
  }
  expect(api.updateAlbumInfo).not.toHaveBeenCalled();
});

test('a read-only member blocks a partial group deletion', async ({ page, data, api }) => {
  data.addAlbums(
    factory.album({
      albumName: 'Shared read only',
      customGroupName: 'Mixed',
      shared: true,
      albumUsers: [
        { role: AlbumUserRole.Owner, user: factory.user() },
        { role: AlbumUserRole.Viewer, user: data.user },
      ],
    }),
  );
  await page.goto(Route.albums());
  await page
    .getByRole('navigation', { name: 'album_group_navigation' })
    .getByRole('button', { name: /Mixed/ })
    .click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'delete', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('alert')).toHaveText('album_group_read_only');
  await expect(dialog.locator('button[type=submit]')).toHaveCount(0);
  await dialog.getByRole('button', { name: 'cancel' }).click();
  expect(api.updateAlbumInfo).not.toHaveBeenCalled();
});

test('starts in the default category and resolves old group links without an aggregate category', async ({ page }) => {
  await page.goto(Route.albums());
  const tabs = page.getByRole('navigation', { name: 'album_categories', exact: true });
  const groups = page.getByRole('navigation', { name: 'album_group_navigation' });
  await expect(tabs.getByRole('button', { name: 'album_category_default', exact: true })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
  await expect(page.getByText('all_albums', { exact: true })).toHaveCount(0);
  await expect(groups.getByRole('button', { name: /Mixed/ })).toBeVisible();
  await expect(groups.getByRole('button', { name: /Away/ })).toHaveCount(0);
  await page.goto(Route.albums() + '?group=Away');
  await expect(tabs.getByRole('button', { name: 'Trips' })).toHaveAttribute('aria-pressed', 'true');
  await expect(groups.getByRole('button', { name: /Away/ })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('main').getByRole('link', { name: 'Three', exact: true })).toBeVisible();
  await page.goto(Route.albums() + '?category=deleted');
  await expect(tabs.getByRole('button', { name: 'album_category_default', exact: true })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
  await expect(groups.getByRole('button', { name: /Mixed/ })).toBeVisible();
});

test('creates an empty custom group in the selected category and offers it as a move target', async ({ page, api }) => {
  await page.goto(Route.albums());
  const nav = page.getByRole('navigation', { name: 'album_group_navigation' });
  const category = (name: string) => page.getByRole('main').getByRole('button', { name, exact: true });
  await category('Trips').click();
  await nav.getByRole('button', { name: 'album_group_new' }).click();
  const dialog = page.getByRole('dialog');
  const save = dialog.locator('button[type=submit]');
  await expect(save).toBeDisabled();
  await dialog.getByRole('textbox').fill(' Away ');
  await expect(save).toBeDisabled();
  await dialog.getByRole('textbox').fill(' Winter ');
  await save.click();
  const group = nav.getByRole('button', { name: /Winter/ });
  await expect(group).toHaveAttribute('aria-pressed', 'true');
  await page.reload();
  await expect(group).toContainText('0');
  await category('album_category_default').click();
  await expect(group).toHaveCount(0);
  await page.getByRole('main').getByRole('link', { name: 'One', exact: true }).click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'album_move_category' }).click();
  await dialog.locator('select').first().selectOption({ label: 'Trips' });
  await dialog.locator('select').last().selectOption({ label: 'Winter' });
  await save.click();
  await expect(dialog).toHaveCount(0);
  expect(api.updateAlbumInfo).toHaveBeenCalledWith({ params: { id: ids[0] }, body: { customGroupName: 'Winter' } });
});

for (const view of ['covers', 'list']) {
  test('drags regular and smart albums into a custom group from ' + view, async ({ page, data, api }) => {
    data.addAlbums(factory.album({ albumName: 'Destination', customGroupName: 'Winter' }));
    await page.goto(Route.albums());
    if (view === 'list') await page.getByRole('button', { name: 'list', exact: true }).click();
    const main = page.getByRole('main');
    const nav = page.getByRole('navigation', { name: 'album_group_navigation' });
    const winter = nav.getByRole('button', { name: /Winter/ });
    const mixed = nav.getByRole('button', { name: /Mixed/ });
    const card = (name: string) =>
      view === 'list' ? main.getByRole('row').filter({ hasText: name }) : main.getByRole('link', { name, exact: true });
    await card('One').dragTo(mixed);
    await card('One').dragTo(winter);
    await expect(winter).toContainText('2');
    expect(api.updateAlbumInfo.calls).toHaveLength(1);
    expect(api.updateAlbumInfo).toHaveBeenCalledWith({ params: { id: ids[0] }, body: { customGroupName: 'Winter' } });
    await card('Automatic').dragTo(winter);
    await expect(winter).toContainText('3');
    await page.reload();
    await winter.click();
    await expect(card('One')).toBeVisible();
    await expect(card('Automatic')).toBeVisible();
    await expect(card('Two')).toHaveCount(0);
    await card('Automatic').dragTo(mixed);
    await expect(mixed).toContainText('2');
    await expect(card('Automatic')).toHaveCount(0);
    expect(api.updateAlbumInfo.calls).toHaveLength(1);
    if (view === 'list') await page.getByRole('button', { name: 'covers', exact: true }).click();
  });
}

test('custom sorting allows drops into empty groups and protects read-only albums', async ({ page, data, api }) => {
  data.addAlbums(
    factory.album({
      albumName: 'Viewer album',
      customGroupName: 'Mixed',
      shared: true,
      albumUsers: [
        { role: AlbumUserRole.Owner, user: factory.user() },
        { role: AlbumUserRole.Viewer, user: data.user },
      ],
    }),
  );
  await page.goto(Route.albums());
  const nav = page.getByRole('navigation', { name: 'album_group_navigation' });
  await nav.getByRole('button', { name: 'album_group_new' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox').fill('Weekend');
  await dialog.locator('button[type=submit]').click();
  await expect(dialog).toHaveCount(0);
  await nav.getByRole('button', { name: /album_all_groups/ }).click();
  const sort = page.getByRole('button', { name: /^sort_(recent|custom)$/ });
  await expect(sort).toBeVisible();
  if (await page.getByRole('button', { name: 'sort_recent', exact: true }).isVisible()) {
    await sort.click();
    await page.getByRole('button', { name: 'sort_custom', exact: true }).click();
  }
  await expect(page.locator('[data-order-id]').first()).toBeVisible();
  const target = nav.getByRole('button', { name: /Weekend/ });
  const card = (name: string) => page.getByRole('main').getByRole('link', { name, exact: true });
  await card('Viewer album').dragTo(target);
  await card('Automatic').dragTo(target);
  await expect(target).toContainText('1');
  await card('Two').dragTo(target);
  await expect(target).toContainText('2');
  expect(api.updateAlbumInfo.calls).toHaveLength(1);
  expect(api.updateAlbumInfo).toHaveBeenCalledWith({ params: { id: ids[1] }, body: { customGroupName: 'Weekend' } });
});

test('same group label in two partitions keeps regular and smart membership separate', async ({ page, api }) => {
  await page.goto(Route.albums());
  const main = page.getByRole('main');
  const nav = page.getByRole('navigation', { name: 'album_group_navigation' });
  const trips = main.getByRole('button', { name: 'Trips', exact: true });
  await trips.click();
  await nav.getByRole('button', { name: 'album_group_new' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox').fill('Mixed');
  await dialog.locator('button[type=submit]').click();
  const group = nav.getByRole('button', { name: /Mixed\s*0/ });
  await expect(group).toHaveAttribute('aria-pressed', 'true');
  await nav.getByRole('button', { name: /album_all_groups/ }).click();
  await main.getByRole('link', { name: 'Three', exact: true }).dragTo(group);
  await expect(nav.getByRole('button', { name: /Mixed\s*1/ })).toBeVisible();
  await page.reload();
  await nav.getByRole('button', { name: /Mixed\s*1/ }).click();
  await expect(main.getByRole('link', { name: 'Three', exact: true })).toBeVisible();
  await expect(main.getByTestId('smart-album-card')).toHaveCount(0);
  await main.getByRole('button', { name: 'album_category_default', exact: true }).click();
  await nav.getByRole('button', { name: /Mixed\s*3/ }).click();
  await expect(main.getByTestId('smart-album-card')).toHaveCount(1);
  await expect(main.getByRole('link', { name: 'Three', exact: true })).toHaveCount(0);
  expect(api.updateAlbumInfo).toHaveBeenCalledWith({ params: { id: ids[2] }, body: { customGroupName: 'Mixed (2)' } });
  expect(api.updateAlbumInfo.calls).toHaveLength(1);
});

test('add a photo only after choosing a partition, including recent albums, search and inline creation', async ({
  page,
  api,
  data,
  app,
  context,
}) => {
  const photo = factory.asset({ ownerId: data.user.id });
  data.addAssets(photo);
  await context.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
  await page.goto(Route.photos());
  const open = async () => {
    await app.timeline.thumbnail(photo).click({ button: 'right' });
    await page.getByRole('menuitem', { name: 'add_to_album', exact: true }).click();
  };
  await open();
  const dialog = page.getByRole('dialog');
  const zone = dialog.getByRole('combobox', { name: /album_target_category/ });
  await expect(zone).toBeVisible();
  await expect(dialog.getByRole('textbox')).toHaveCount(0);
  await expect(dialog.getByText('One', { exact: true })).toHaveCount(0);
  await zone.selectOption({ label: 'album_all_categories' });
  await expect(dialog.getByTestId('album-partition').filter({ hasText: 'Trips' }).first()).toBeVisible();
  await expect(
    dialog.getByTestId('album-partition').filter({ hasText: 'album_category_default' }).first(),
  ).toBeVisible();
  await expect(dialog.getByRole('button', { name: /new_album/ })).toHaveCount(0);
  await zone.selectOption({ label: 'album_category_default' });
  await expect(dialog.getByText('One', { exact: true }).first()).toBeVisible();
  await dialog.getByRole('textbox').fill('One');
  await zone.selectOption({ label: 'Trips' });
  await expect(dialog.getByRole('textbox')).toHaveValue('');
  await expect(dialog.getByText('One', { exact: true })).toHaveCount(0);
  await dialog.getByText('Three', { exact: true }).first().click();
  await expect(dialog).toHaveCount(0);
  expect(api.addAssetsToAlbum).toHaveBeenCalledWith({ params: { id: ids[2] }, body: { ids: [photo.id] } });
  await open();
  await zone.selectOption({ label: 'Trips' });
  await dialog.getByRole('combobox', { name: /group_custom/ }).selectOption({ label: 'Away' });
  await dialog.getByRole('textbox').fill('New on trip');
  await dialog.getByRole('button', { name: /new_album/ }).click();
  await expect(dialog).toHaveCount(0);
  expect(api.updateAlbumInfo.calls).toHaveLength(1);
  const created = data.albumList().find((a) => a.albumName === 'New on trip')!;
  expect(api.createAlbum).toHaveBeenCalledWith({ body: { albumName: 'New on trip' } });
  expect(api.updateAlbumInfo).toHaveBeenCalledWith({ params: { id: created.id }, body: { customGroupName: 'Away' } });
  expect(api.addAssetsToAlbum).toHaveBeenCalledWith({ params: { id: created.id }, body: { ids: [photo.id] } });
  expect(api.addAssetsToAlbum.calls).toHaveLength(2);
});

test('drops into a category, reuses its group and returns to default without moving siblings', async ({
  page,
  api,
}) => {
  await page.goto(Route.albums());
  const main = page.getByRole('main');
  const card = (name: string) => main.getByRole('link', { name, exact: true });
  const zone = (name: string) => main.getByRole('button', { name, exact: true });
  await card('One').dragTo(zone('album_category_default'));
  await card('One').dragTo(zone('Empty'));
  await expect(card('One')).toHaveCount(0);
  await card('Automatic').dragTo(zone('Empty'));
  await expect(card('Automatic')).toHaveCount(0);
  await expect(card('Two')).toBeVisible();
  await page.reload();
  await zone('Empty').click();
  await expect(
    main.getByRole('navigation', { name: 'album_group_navigation' }).getByRole('button', { name: /ungrouped/ }),
  ).toContainText('2');
  await card('One').dragTo(zone('album_category_default'));
  await expect(card('One')).toHaveCount(0);
  await expect(card('Automatic')).toBeVisible();
  expect(api.updateAlbumInfo.calls).toHaveLength(2);
  for (const customGroupName of ['ungrouped', null])
    expect(api.updateAlbumInfo).toHaveBeenCalledWith({ params: { id: ids[0] }, body: { customGroupName } });
});

test('drops from list onto default sidebar group and main category', async ({ page, api, data }) => {
  data.addAlbums(factory.album({ albumName: 'Destination', customGroupName: 'Local' }));
  await page.setViewportSize({ width: 1440, height: 960 });
  await page.goto(Route.albums());
  const tree = page.getByTestId('album-directory');
  await page.getByRole('button', { name: 'list', exact: true }).click();
  const row = (name: string) => page.getByRole('row').filter({ hasText: name });
  await row('One').dragTo(tree.getByRole('link', { name: 'Local', exact: true }));
  await expect(row('One')).toBeVisible();
  await row('Automatic').dragTo(page.getByRole('main').getByRole('button', { name: 'Trips', exact: true }));
  await expect(row('Automatic')).toHaveCount(0);
  await expect(row('Two')).toBeVisible();
  await page.getByRole('main').getByRole('button', { name: 'Trips', exact: true }).click();
  await expect(row('One')).toHaveCount(0);
  await expect(row('Automatic')).toBeVisible();
  expect(api.updateAlbumInfo.calls).toHaveLength(1);
  expect(api.updateAlbumInfo).toHaveBeenCalledWith({ params: { id: ids[0] }, body: { customGroupName: 'Local' } });
  await page.getByRole('button', { name: 'covers', exact: true }).click();
});

test('a failed category assignment leaves the dragged album in its original group', async ({
  page,
  context,
  api,
  logger,
}) => {
  await context.route('**/api/fork/album-categories/group', (r) =>
    r.fulfill({ status: 409, json: { message: 'Conflict' } }),
  );
  await page.goto(Route.albums());
  const main = page.getByRole('main');
  const card = main.getByRole('link', { name: 'One', exact: true });
  const failed = page.waitForResponse((r) => r.url().endsWith('/album-categories/group') && r.status() === 409);
  await card.dragTo(main.getByRole('button', { name: 'Empty', exact: true }));
  await failed;
  expect(logger.error).toHaveBeenCalledWith(/status of 409/);
  expect(logger.error).toHaveBeenCalledWith(/Album category update failed: 409/);
  await expect(card).toBeVisible();
  await expect(
    main.getByRole('navigation', { name: 'album_group_navigation' }).getByRole('button', { name: /Mixed/ }),
  ).toContainText('3');
  expect(api.updateAlbumInfo).not.toHaveBeenCalled();
});

for (const [name, key] of [
  ['One', ids[0]],
  ['Automatic', 'smart:' + smartId],
]) {
  test('exclude and restore from the album cover menu: ' + name, async ({ page, context, api, app }) => {
    const excluded = new Set<string>();
    await context.route('**/api/fork/album-categories', (r) =>
      r.fulfill({ json: { categories: [], groups: [], timelineExclusions: [...excluded] } }),
    );
    await context.route('**/api/fork/album-categories/timeline-exclusion', (r) => {
      const body = r.request().postDataJSON();
      if (body.enabled) excluded.add(body.key);
      else excluded.delete(body.key);
      return r.fulfill({ json: {} });
    });
    await page.goto(Route.albums());
    const card = page.getByRole('main').getByRole('link', { name, exact: true });
    const toggle = async (enabled: boolean) => {
      await card.click({ button: 'right' });
      const saved = page.waitForResponse((response) => response.url().endsWith('/timeline-exclusion'));
      await page
        .getByRole('menuitem', { name: enabled ? 'album_exclude' : 'album_restore_timeline', exact: true })
        .click();
      const response = await saved;
      const request = response.request();
      expect(request.method()).toBe('PUT');
      expect(request.postDataJSON()).toMatchObject({ key, enabled });
      await expect(card).toBeVisible();
    };
    await toggle(true);
    await expect(app.toast('album_excluded').and(page.getByRole('paragraph'))).toBeVisible();
    await expect(card.getByRole('status')).toHaveAttribute('title', 'album_excluded');
    await page.reload();
    await toggle(false);
    await expect(app.toast('album_timeline_restored')).toBeVisible();
    await expect(card.getByRole('status')).toHaveCount(0);
    await card.click({ button: 'right' });
    await expect(page.getByRole('menuitem', { name: 'album_exclude', exact: true })).toBeVisible();
    expect(api.updateAlbumInfo).not.toHaveBeenCalled();
  });
}

test('reorders group rows across hidden folders and keeps the selected group after reload', async ({
  page,
  context,
  api,
}) => {
  const folders = ['First', 'Away', 'Middle', 'Last'].map((name) => ({ name, id: crypto.randomUUID() }));
  const [first, away, middle, last] = folders;
  const moves: unknown[] = [];
  await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders, presets: [] } }));
  await context.route('**/api/fork/search-presets/folders/*/position', (r) => {
    const id = r.request().url().split('/').at(-2);
    const { beforeId } = r.request().postDataJSON();
    moves.push({ id, beforeId });
    const [item] = folders.splice(
      folders.findIndex((f) => f.id === id),
      1,
    );
    folders.splice(beforeId ? folders.findIndex((f) => f.id === beforeId) : folders.length, 0, item);
    return r.fulfill({ status: 204 });
  });
  await page.goto(Route.albums());
  const nav = page.getByRole('navigation', { name: 'album_group_navigation' });
  const row = (name: string) => nav.locator('[data-album-group="' + name + '"]');
  const rows = nav.locator('[data-album-group]').filter({ hasText: /First|Middle|Last/ });
  await row('Middle').click();
  await row('Last').dragTo(row('First'), { targetPosition: { x: 18, y: 4 } });
  await expect(rows).toHaveText([/Last/, /First/, /Middle/]);
  await expect(row('Middle')).toHaveAttribute('aria-pressed', 'true');
  await row('Last').dragTo(row('Middle'), { targetPosition: { x: 18, y: 30 } });
  await expect(rows).toHaveText([/First/, /Middle/, /Last/]);
  await row('Middle').dragTo(row('First'), { targetPosition: { x: 18, y: 4 } });
  await expect(rows).toHaveText([/Middle/, /First/, /Last/]);
  await page.reload();
  await expect(rows).toHaveText([/Middle/, /First/, /Last/]);
  await expect(row('Middle')).toHaveAttribute('aria-pressed', 'true');
  expect(moves).toEqual([
    { id: last.id, beforeId: first.id },
    { id: last.id, beforeId: null },
    { id: middle.id, beforeId: first.id },
  ]);
  expect(folders).toEqual([middle, first, away, last]);
  expect(api.updateAlbumInfo).not.toHaveBeenCalled();
});

test('keeps a legacy album group in place when dropping a folder before it', async ({ page, context, data, api }) => {
  data.addAlbums([factory.album({ albumName: 'Legacy', customGroupName: 'Alpha' })]);
  const folders = ['Mixed', 'Zulu'].map((name) => ({ name, id: crypto.randomUUID() }));
  await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders, presets: [] } }));
  await context.route('**/api/fork/search-presets/folders', (r) => {
    folders.push({ name: r.request().postDataJSON().name, id: crypto.randomUUID() });
    return r.fulfill({ json: {} });
  });
  await context.route('**/api/fork/search-presets/folders/*/position', (r) => {
    const id = r.request().url().split('/').at(-2);
    const { beforeId } = r.request().postDataJSON();
    const [item] = folders.splice(
      folders.findIndex((f) => f.id === id),
      1,
    );
    folders.splice(beforeId ? folders.findIndex((f) => f.id === beforeId) : folders.length, 0, item);
    return r.fulfill({ status: 204 });
  });
  await page.goto(Route.albums());
  const nav = page.getByRole('navigation', { name: 'album_group_navigation' });
  const rows = nav.locator('[data-album-group]');
  await expect(rows).toHaveText([/Alpha/, /Mixed/, /Zulu/]);
  await rows.last().dragTo(rows.first(), { targetPosition: { x: 18, y: 4 } });
  await expect(rows).toHaveText([/Zulu/, /Alpha/, /Mixed/]);
  await page.reload();
  await expect(rows).toHaveText([/Zulu/, /Alpha/, /Mixed/]);
  expect(api.updateAlbumInfo).not.toHaveBeenCalled();
});

test('reorders custom partitions while the default stays first', async ({ page }) => {
  await page.goto(Route.albums());
  const tabs = page.getByRole('navigation', { name: 'album_categories', exact: true });
  const partitions = tabs.locator('[data-album-category]');
  const trips = tabs.getByRole('button', { name: 'Trips', exact: true });
  const empty = tabs.getByRole('button', { name: 'Empty', exact: true });
  const fixed = 'album_category_default';
  await expect(partitions).toHaveText([fixed, 'Trips', 'Empty']);
  await trips.click();
  await empty.dragTo(trips, { targetPosition: { x: 5, y: 10 } });
  await expect(partitions).toHaveText([fixed, 'Empty', 'Trips']);
  await expect(trips).toHaveAttribute('aria-pressed', 'true');
  await page.reload();
  await expect(partitions).toHaveText([fixed, 'Empty', 'Trips']);
  await trips.dragTo(partitions.first());
  await expect(partitions).toHaveText([fixed, 'Empty', 'Trips']);
  await expect(partitions.first()).not.toHaveAttribute('draggable', 'true');
  await empty.dragTo(trips);
  await expect(partitions).toHaveText([fixed, 'Trips', 'Empty']);
  await empty.press('Alt+ArrowLeft');
  await expect(partitions).toHaveText([fixed, 'Empty', 'Trips']);
});

test('an unsuccessful exclusion shows progress and leaves the album visible on the timeline', async ({
  page,
  context,
  app,
  logger,
}) => {
  const gate = Promise.withResolvers<void>();
  await context.route('**/api/fork/album-categories/timeline-exclusion', async (r) => {
    await gate.promise;
    await r.fulfill({ status: 400, json: {} });
  });
  await page.goto(Route.albums());
  const card = page.getByRole('main').getByRole('link', { name: 'One', exact: true });
  await card.click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'album_exclude', exact: true }).click();
  try {
    await expect(card.getByRole('status')).toHaveText('album_exclusion_saving');
  } finally {
    gate.resolve();
  }
  await expect(app.toast('album_exclusion_save_failed')).toBeVisible();
  expect(logger.error).toHaveBeenCalledWith(/status of 400/);
  expect(logger.error).toHaveBeenCalledWith(/Album category update failed: 400/);
  await expect(card.getByRole('status')).toHaveCount(0);
  await card.click({ button: 'right' });
  await expect(page.getByRole('menuitem', { name: 'album_exclude', exact: true })).toBeVisible();
});
