import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AlbumUserRole } from '@immich/sdk';

test('renders mixed albums and smart albums across repeated navigation', async ({ page, context, data, api }) => {
  await page.setViewportSize({ width: 2888, height: 1512 });

  await page.emulateMedia({ reducedMotion: 'no-preference' });
  const friend = factory.user();
  for (let i = 0; i < 154; i++)
    data.addAlbums(
      factory.album({
        albumName: 'Album ' + i,
        customGroupName: i === 0 ? null : 'Group ' + (i % 26),
        shared: i % 2 === 0,
        albumUsers: [
          { role: AlbumUserRole.Owner, user: data.user },
          ...(i % 2 === 0 ? [{ role: AlbumUserRole.Editor, user: friend }] : []),
        ],
      }),
    );
  const folders = Array.from({ length: 4 }, (_, i) => ({ name: 'Group ' + (11 + i), id: crypto.randomUUID() }));
  const presets = Array.from({ length: 62 }, (_, i) => ({
    name: 'Smart ' + i,
    id: crypto.randomUUID(),
    folderId: folders[i % 4].id,
    conditions:
      i === 0
        ? { deviceModels: ['Camera'] }
        : i < 4
          ? { tagIds: [crypto.randomUUID()] }
          : i < 28
            ? {
                directory: { path: '/example/' + i, recursive: true },
                fileName: { operator: 'startsWith', values: ['hello_'] },
              }
            : { make: 'Camera', mediaType: 'image', directory: { path: '/photos/' + i, recursive: true } },
  }));
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
  await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders, presets } }));
  data.addAssets([factory.asset({ ownerId: data.user.id })]);
  api.on({ getForkLocalizedNames: () => ({ json: [] }), searchAssets: () => ({ json: data.searchAssets({}) }) });
  await context.route('**/api/fork/scene-stacks/query', (route) => route.fulfill({ json: { groups: [] } }));
  await page.goto(Route.photos());
  await page.getByRole('link', { name: 'albums', exact: true }).click();
  for (let i = 0; i < 2; i++) {
    await expect(page.getByTestId('smart-album-card')).toHaveCount(62, { timeout: 3500 });
    await page.getByRole('button', { name: 'album_show_details', exact: true }).click();
    await page.getByRole('button', { name: 'album_covers_only', exact: true }).click();
    await page.mouse.move(0, 0);
    for (const title of [
      page.getByTestId('album-card').first().getByTestId('album-name'),
      page.getByTestId('smart-album-card').first().getByRole('heading'),
    ]) {
      await expect(title.locator('..')).toHaveCSS('opacity', '1');
      await title.locator('..').hover({ force: true });
      await page.mouse.move(0, 0);
      await expect(title.locator('..')).toHaveCSS('opacity', '1');
    }

    await page.getByRole('button', { name: 'list', exact: true }).click();
    await page.getByRole('button', { name: 'covers', exact: true }).click();
    await page.getByRole('button', { name: /Group 11/ }).click();
    await expect(page.getByTestId('smart-album-card')).toHaveCount(16);
    await expect(page.getByTestId('album-card')).toHaveCount(6);
    await page.getByRole('button', { name: /album_all_groups/ }).click();
    await page.reload();
    await expect(page.getByTestId('smart-album-card')).toHaveCount(62);
    await expect(page.getByRole('button', { name: 'saved_searches', exact: true })).toHaveCount(0);
    await expect(page.getByTestId('album-card')).toHaveCount(154);
  }
});

test('a failed albums request keeps smart albums accessible and allows retry', async ({
  logger,
  page,
  context,
  data,
  api,
}) => {
  let offline = true;
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const asset = factory.asset({ ownerId: data.user.id });
  data.addAssets([asset]);
  data.addAlbums(factory.album({ albumName: 'Regular' }));
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({
      json: {
        folders: [],
        presets: [{ id: crypto.randomUUID(), name: 'Smart', coverAssetId: asset.id, conditions: { city: 'Kyoto' } }],
      },
    }),
  );
  await context.route('**/api/albums', (r) => (offline ? r.abort('connectionreset') : r.fallback()));
  await page.goto(Route.albums());
  await expect(page.getByTestId('smart-album-card')).toHaveCount(1, { timeout: 3500 });
  await expect(page.getByRole('main').getByRole('alert').filter({ hasText: 'error_loading_albums' })).toBeVisible();
  expect(logger.error).toHaveBeenCalledWith(/ERR_CONNECTION_RESET/);
  offline = false;
  await page.getByRole('main').getByRole('button', { name: 'retry', exact: true }).click();
  await expect(page.getByTestId('album-card')).toHaveCount(1);
});

test('a failed smart catalog does not block ordinary albums and is retryable', async ({
  logger,
  page,
  context,
  data,
  api,
}) => {
  let offline = true;
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const asset = factory.asset({ ownerId: data.user.id });
  data.addAssets([asset]);
  data.addAlbums(factory.album({ albumName: 'Regular' }));
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    offline
      ? r.fulfill({ status: 500, json: {} })
      : r.fulfill({
          json: {
            folders: [],
            presets: [
              { id: crypto.randomUUID(), name: 'Smart', coverAssetId: asset.id, conditions: { city: 'Kyoto' } },
            ],
          },
        }),
  );
  await page.goto(Route.albums());
  await expect(page.getByTestId('album-card')).toHaveCount(1);
  expect(logger.error).toHaveBeenCalledWith(/500/);
  offline = false;
  await page.getByRole('main').getByRole('button', { name: 'retry', exact: true }).click();
  await expect(page.getByTestId('smart-album-card')).toHaveCount(1);
});

test('initial directory waits for regular albums when the smart catalog resolves first', async ({
  page,
  context,
  data,
  api,
}) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const folder = { id: crypto.randomUUID(), name: 'Rules' };
  const asset = factory.asset({ ownerId: data.user.id });
  data.addAssets(asset);
  data.addAlbums(factory.album({ albumName: 'Regular', customGroupName: 'Trips' }));
  const gate = Promise.withResolvers<void>();
  await context.route('**/api/albums', async (r) => {
    await gate.promise;
    await r.fallback();
  });
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { categories: [], groups: [] } }));
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({
      json: {
        folders: [folder],
        presets: [
          {
            id: crypto.randomUUID(),
            folderId: folder.id,
            name: 'Smart',
            coverAssetId: asset.id,
            conditions: { city: 'Kyoto' },
          },
        ],
      },
    }),
  );
  const loaded = page.waitForResponse('**/api/fork/search-presets/catalog');
  await page.goto(Route.albums());
  await loaded;
  const groups = page.getByRole('navigation', { name: 'album_group_navigation' });
  try {
    await expect(groups.getByRole('status')).toBeVisible();
    await expect(groups.getByRole('button')).toHaveCount(0);
    await expect(page.getByTestId('smart-album-card')).toHaveCount(0);
  } finally {
    gate.resolve();
  }
  await expect(groups.getByRole('button', { name: /Trips/ })).toBeVisible();
  await expect(groups.getByRole('button', { name: /Rules/ })).toBeVisible();
  await expect(page.getByTestId('smart-album-card')).toHaveCount(1);
  await expect(page.getByTestId('album-card')).toHaveCount(1);
});
