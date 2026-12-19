import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test('groups and individual albums can change organization without changing membership', async ({
  api,
  context,
  data,
  page,
}) => {
  const folder = { id: crypto.randomUUID(), name: 'Camera' };
  const rule = { id: crypto.randomUUID(), folderId: folder.id, name: 'Nikon', conditions: { model: 'Camera' } };
  const album = factory.album({ albumName: 'Shots', customGroupName: folder.name });
  data.addAlbums(album);
  api.on({ getForkLocalizedNames: () => ({ json: [] }), searchAssets: () => ({ json: data.searchAssets({}) }) });
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [folder], presets: [rule] } }),
  );
  const settings: Record<string, string> = {};
  await context.route('**/api/fork/browse-preferences/album-organization**', (r) => {
    if (r.request().method() === 'GET') return r.fulfill({ json: settings });
    Object.assign(settings, r.request().postDataJSON());
    return r.fulfill({ status: 204 });
  });
  await page.goto(Route.albums());
  const open = page.getByRole('button', { name: 'album_organization', exact: true });
  await open.click();
  const dialog = page.getByRole('dialog');
  const toggle = dialog.getByRole('checkbox');
  await expect(toggle).toBeChecked();
  await toggle.uncheck();
  const camera = dialog.getByLabel('Nikon');
  await expect(camera).toHaveValue('inherit');
  await camera.selectOption('true');
  await dialog.getByLabel('Shots').selectOption('false');
  await dialog.getByRole('button', { name: 'save', exact: true }).click();
  await expect(dialog).toHaveCount(0);
  expect(settings).toEqual({ 'group:Camera': 'false', ['smart:' + rule.id]: 'true', ['album:' + album.id]: 'false' });
  await open.click();
  await expect(toggle).not.toBeChecked();
  await expect(camera).toHaveValue('true');
  await camera.selectOption('inherit');
  await dialog.getByRole('button', { name: 'save', exact: true }).click();
  await expect(dialog).toHaveCount(0);
  expect(settings['smart:' + rule.id]).toBe('inherit');
});
