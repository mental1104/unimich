import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test('keeps both album types after ordinary and smart detail navigation', async ({ page, context, data, api }) => {
  const folder = { id: crypto.randomUUID(), name: 'Mixed' };
  const regular = factory.album({ albumName: 'Ordinary', customGroupName: folder.name });
  const asset = factory.asset({ ownerId: data.user.id });
  data.addAssets(asset);
  data
    .addAlbums([regular, factory.album({ albumName: 'Outside', customGroupName: 'Elsewhere' })])
    .addToAlbum(regular.id, [asset]);
  const rule = {
    id: crypto.randomUUID(),
    folderId: folder.id,
    name: 'Automatic',
    coverAssetId: asset.id,
    conditions: { city: 'Kyoto' },
  };
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [folder], presets: [rule] } }),
  );
  await context.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
  api.on({ getForkLocalizedNames: () => ({ json: [] }), searchAssets: () => ({ json: data.searchAssets({}) }) });
  await page.goto(Route.albums());
  const group = page.getByRole('navigation', { name: 'album_group_navigation' }).getByRole('button', { name: /Mixed/ });
  await group.click();
  const check = async () => {
    await expect(group).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByTestId('album-card')).toHaveCount(1);
    await expect(page.getByTestId('smart-album-card')).toHaveCount(1);
  };
  await check();
  await page.getByRole('main').getByRole('link', { name: 'Ordinary', exact: true }).click();
  await expect(page).toHaveURL(new RegExp(regular.id));
  await page.keyboard.press('Escape');
  await check();
  await page.getByTestId('smart-album-card').getByRole('link').click();
  await expect(page).toHaveURL(new RegExp(rule.id));
  const scope = page.getByRole('search').getByRole('button', { name: 'search_remove_scope' });
  await expect(scope).toHaveCount(1);
  await expect(scope).toContainText('Automatic');
  await page.getByRole('button', { name: 'albums', exact: true }).click();
  await check();
  await page.reload();
  await check();
  await page.getByRole('button', { name: /album_all_groups/ }).click();
  await expect(page.getByTestId('album-card')).toHaveCount(2);
  await expect(page.getByTestId('smart-album-card')).toHaveCount(1);

  await group.click();
  await page.getByRole('button', { name: 'list', exact: true }).click();
  const row = page.getByRole('row').filter({ hasText: 'Ordinary' });
  await row.click();
  await expect(page).toHaveURL(new RegExp(regular.id));
  await page.getByRole('button', { name: 'go_back', exact: true }).click();
  await expect(group).toHaveAttribute('aria-pressed', 'true');
  await page.goForward();
  await expect(page).toHaveURL(new RegExp(regular.id));
  await page.goBack();
  await expect(group).toHaveAttribute('aria-pressed', 'true');
  await expect(row).toHaveCount(1);
  await page.getByTestId('smart-album-card').getByRole('link').click();
  await expect(page).toHaveURL(new RegExp(rule.id));
  await page.goBack();
  await expect(row).toHaveCount(1);
  await expect(page.getByTestId('smart-album-card')).toHaveCount(1);
  await expect(group).toHaveAttribute('aria-pressed', 'true');
  await page.getByRole('button', { name: 'covers', exact: true }).click();
});
