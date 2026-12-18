import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AlbumUserRole } from '@immich/sdk';

test('only covers mark active member and link shares, including smart albums', async ({ page, api, data, context }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const cover = factory.asset();
  data.addAssets(cover);
  const owner = { role: AlbumUserRole.Owner, user: data.user };
  const viewer = { role: AlbumUserRole.Viewer, user: factory.user({ name: 'Alex' }) };
  const regular = factory.album({
    albumName: 'Spring',
    shared: true,
    albumUsers: [owner, viewer],
    albumThumbnailAssetId: cover.id,
  });
  const mirror = factory.album({ albumName: 'Snapshot', shared: true, hasSharedLink: true });
  data.addAlbums([regular, mirror, factory.album({ albumName: 'Private' })]);
  const preset = {
    id: crypto.randomUUID(),
    name: 'Winter',
    sharedAlbumId: mirror.id,
    conditions: { make: 'Camera' },
    coverAssetId: cover.id,
  };
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  await page.goto(Route.albums());
  const main = page.getByRole('main');
  const badge = main.getByTestId('album-share-badge');
  const card = (name: string) => main.getByRole('link', { name, exact: true });
  await expect(badge).toHaveCount(2);
  await expect(card('Spring').getByTestId('album-share-badge')).toHaveAttribute('title', /Alex/);
  await expect(card('Winter').getByTestId('album-share-badge')).toHaveAttribute('title', /shared_link_app_bar_title/);
  await expect(card('Private')).toBeVisible();
  await expect(card('Snapshot')).toHaveCount(0);
  await main.getByRole('button', { name: 'album_show_details' }).click();
  await expect(badge).toHaveCount(0);
  await main.getByRole('button', { name: 'album_covers_only' }).click();
  await expect(badge).toHaveCount(2);
  data.addAlbums([
    { ...mirror, shared: false, hasSharedLink: false },
    { ...regular, shared: false, albumUsers: [owner] },
  ]);
  await page.reload();
  await expect(card('Winter')).toBeVisible();
  await expect(card('Spring')).toBeVisible();
  await expect(badge).toHaveCount(0);
});
