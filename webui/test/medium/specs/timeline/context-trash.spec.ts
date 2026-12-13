import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { payload } from '#test/common/payloads.ts';
import { expect, test } from '#test/medium/fixtures.ts';

const name = 'control_bottom_app_bar_trash_from_immich';
test.beforeEach(async ({ page, api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.addInitScript(() => {
    if (location.protocol.startsWith('http')) localStorage.setItem('immich.scene-stacks', 'false');
  });
});

test('right click trashes only the target and supports undo', async ({ page, api, data, app }) => {
  const [first, second] = Array.from({ length: 2 }, () => factory.asset({ ownerId: data.user.id }));
  data.addAssets([first, second]);
  await page.goto(Route.photos());
  await app.timeline.thumbnail(second).click({ modifiers: ['ControlOrMeta'] });
  await app.timeline.thumbnail(first).click({ button: 'right' });
  await page.getByRole('menuitem', { name }).click();
  await expect(app.timeline.thumbnail(first)).toHaveCount(0);
  await expect(app.timeline.thumbnail(second)).toHaveAttribute('data-selected', 'true');
  expect(api.deleteAssets).toHaveBeenCalledWith({ body: { force: false, ids: [first.id] } });
  await page.getByRole('button', { name: 'undo', exact: true }).click();
  await expect(app.timeline.thumbnail(first)).toBeVisible();
  expect(api.restoreAssets).toHaveBeenCalledWith({ body: { ids: [first.id] } });
});

test('gallery context menu trashes the selected group only', async ({ page, api, data, app }) => {
  const assets = Array.from({ length: 3 }, () => factory.asset({ ownerId: data.user.id }));
  data.addAssets(assets);
  api.on({ searchRandom: () => ({ json: assets }) });
  await page.goto(Route.randomPhotos());
  expect(api.searchRandom).toHaveBeenCalledWith({
    body: expect.objectContaining({ type: 'IMAGE', withDeleted: false }),
  });
  const selected = assets.slice(0, 2);
  for (const asset of selected) await app.timeline.thumbnail(asset).click({ modifiers: ['ControlOrMeta'] });
  await app.timeline.thumbnail(assets[1]).click({ button: 'right' });
  await page.getByRole('menuitem', { name }).click();
  for (const asset of selected) await expect(app.timeline.thumbnail(asset)).toHaveCount(0);
  await expect(app.timeline.thumbnail(assets[2])).toBeVisible();
  expect(api.deleteAssets).toHaveBeenCalledWith({ body: { force: false, ids: selected.map((asset) => asset.id) } });
});

test('disabled trash never exposes permanent deletion in the context menu', async ({ page, api, data, app }) => {
  api.on({ getServerFeatures: () => ({ json: payload.serverFeatures({ trash: false }) }) });
  const asset = factory.asset({ ownerId: data.user.id });
  data.addAssets([asset]);
  await page.goto(Route.photos());
  await app.timeline.thumbnail(asset).click({ button: 'right' });
  await expect(page.getByRole('menuitem', { name: 'open', exact: true })).toBeVisible();
  for (const label of [name, 'permanently_delete'])
    await expect(page.getByRole('menuitem', { name: label })).toHaveCount(0);
  expect(api.deleteAssets.calls).toHaveLength(0);
});

test('mixed ownership never offers a partial move', async ({ page, api, data, app }) => {
  const own = factory.asset({ ownerId: data.user.id });
  const other = factory.asset({ ownerId: factory.user().id });
  data.addAssets([own, other]);
  api.on({ searchRandom: () => ({ json: [own, other] }) });
  await page.goto(Route.randomPhotos());
  expect(api.searchRandom).toHaveBeenCalledWith({
    body: expect.objectContaining({ type: 'IMAGE', withDeleted: false }),
  });
  for (const asset of [own, other]) await app.timeline.thumbnail(asset).click({ modifiers: ['ControlOrMeta'] });
  await app.timeline.thumbnail(own).click({ button: 'right' });
  await expect(page.getByRole('menuitem', { name: 'download', exact: true })).toBeVisible();
  await expect(page.getByRole('menuitem', { name })).toHaveCount(0);
  expect(api.deleteAssets.calls).toHaveLength(0);
});

test('trash never offers another move or a permanent context action', async ({ page, api, data, app }) => {
  const asset = factory.asset({ ownerId: data.user.id, isTrashed: true });
  data.addAssets([asset]);
  await page.goto(Route.trash());
  await app.timeline.thumbnail(asset).click({ button: 'right' });
  await expect(page.getByRole('menu')).toHaveCount(0);
  expect(api.deleteAssets.calls).toHaveLength(0);
});

test('search removes just the trashed result', async ({ page, api, data, app }) => {
  const first = factory.asset({ ownerId: data.user.id });
  const second = factory.asset({ ownerId: data.user.id });
  data.addAssets([first, second]);
  await page.goto(Route.search({ filter: { iso: { gte: 800, lte: 1600 } } }));
  await app.timeline.thumbnail(first).click({ button: 'right' });
  expect(api.searchAssets).toHaveBeenCalledWith({
    body: expect.objectContaining({ filter: expect.objectContaining({ iso: { gte: 800, lte: 1600 } }) }),
  });
  await page.getByRole('menuitem', { name }).click();
  await expect(app.timeline.thumbnail(first)).toHaveCount(0);
  await expect(app.timeline.thumbnail(second)).toBeVisible();
  expect(api.deleteAssets).toHaveBeenCalledWith({ body: { force: false, ids: [first.id] } });
});
