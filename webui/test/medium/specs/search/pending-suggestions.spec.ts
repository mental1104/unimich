import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

const first = '11111111-1111-4111-8111-111111111111';
const second = '22222222-2222-4222-8222-222222222222';
const preset = (id: string, name: string, value: string) => ({
  id,
  name,
  conditions: { directory: { path: '/Games', recursive: true }, fileName: { operator: 'startsWith', values: [value] } },
});
const presets = [
  preset(first, 'Game A', '12345_'),
  preset(second, 'Game B', '23456_'),
  { id: crypto.randomUUID(), name: 'Browse', countsAsOrganized: false, conditions: { isFavorite: true } },
];
const name = '20260101083000_1.jpg';
const originalPath = '/Games/' + name;
const from = '/Inbox/12345_20260101084000_2.jpg';
const to = '/Games/12345_20260101084000_2.jpg';
test.beforeEach(async ({ context, api, data }) => {
  data.userConfig.machineLearning.enabled = true;
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const album = factory.album({ albumName: 'Winter trip' });
  data.addAlbums(album);
  const photos = [originalPath, from, '/Inbox/Frame_03.jpg', '/Inbox/Frame_04.jpg'].map((path, i) =>
    factory.asset({
      ownerId: data.user.id,
      originalPath: path,
      originalFileName: path.split('/').at(-1),
      fileCreatedAt: '2026-01-01T08:' + String(30 + i * 5) + ':00Z',
    }),
  );
  data.addAssets(photos);
  await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders: [], presets } }));
  await context.route('**/api/fork/search-presets', (r) => r.fulfill({ json: presets }));
  await context.route('**/api/fork/album-categories', (r) => r.fulfill({ json: { groups: [], categories: [] } }));
  await context.route('**/api/fork/search/collection', (route) => {
    const body = route.request().postDataJSON();
    expect(body.rules).toHaveLength(3);
    if (body.mode !== 'suggestions') return route.fulfill({ json: { items: photos, hasNext: false } });
    if (body.page === 1)
      return route.fulfill({
        json: {
          items: photos.slice(0, 2),
          albums: [
            { id: album.id, name: album.albumName, start: photos[0].fileCreatedAt, end: photos[3].fileCreatedAt },
          ],
          hasNext: true,
          nextCursor: 'next',
        },
      });
    expect(body).toMatchObject({ page: 2, cursor: 'next' });
    return route.fulfill({ json: { items: photos.slice(2), albums: [], hasNext: false } });
  });
  await context.route('**/api/fork/search/suggest-prefixes', (r) => {
    expect(r.request().postDataJSON().assetIds).toEqual([photos[0].id]);
    return r.fulfill({ json: { items: [{ id: photos[0].id, presetId: first, score: 0.87, margin: 0.015 }] } });
  });
  await context.route('**/api/search/metadata', (r) =>
    r.fulfill({ json: { assets: { items: [photos[2]], nextPage: null } } }),
  );
  await context.route('**/api/search/statistics', (r) => r.fulfill({ json: { total: 14 } }));
});

test('checks prefix and directory separately, requires an explicit confirmation and keeps the rule', async ({
  page,
  context,
}) => {
  const calls: { action: string; confirm?: string }[] = [];
  await context.route('**/api/fork/search-presets/*/correct-pending', (r) => {
    const request = r.request().postDataJSON();
    calls.push(request);
    return r.fulfill({
      json: {
        from: request.action === 'directory' ? from : originalPath,
        to: request.action === 'directory' ? to : '/Games/12345_' + name,
        proof: 'a'.repeat(64),
        applied: !!request.confirm,
      },
    });
  });
  await page.goto(Route.pendingAlbums());
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  await button('pending_groups').click();
  await button('pending_prefix').click();
  await page.locator('main button').filter({ hasText: 'Game A' }).click();
  await expect(page.getByText('pending_references')).toBeVisible();
  expect(calls).toHaveLength(0);
  await button('pending_preview_prefix').click();
  await expect(page.getByText('→ /Games/12345_' + name)).toBeVisible();
  await button('cancel').click();
  expect(calls).toHaveLength(1);
  expect(calls[0].confirm).toBeUndefined();
  await button('pending_groups').click();
  await button('pending_directory').click();
  await page.locator('main button').filter({ hasText: 'Game A' }).click();
  await button('pending_preview_move').click();
  await expect(page.getByText('→ ' + to)).toBeVisible();
  await button('pending_move').click();
  await expect(button('pending_manual')).toBeVisible();
  expect(calls.map((c) => [c.action, c.confirm])).toEqual([
    ['prefix', undefined],
    ['directory', undefined],
    ['directory', 'a'.repeat(64)],
  ]);
  await expect(page.locator('main button').filter({ hasText: 'Game A' })).toHaveCount(0);
});
test('keeps event and source proposals temporary and opens a draft with the full rule scope', async ({ page }) => {
  await page.goto(Route.pendingAlbums());
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  await button('pending_groups').click();
  await button('pending_event').click();
  await page.locator('main button').filter({ hasText: '2026-01-01' }).click();
  await expect(page.getByText('pending_scope')).toBeVisible();
  await button('pending_hide').click();
  await button('pending_restore').click();
  await button('pending_source').click();
  await page.locator('main button').filter({ hasText: 'Inbox' }).click();
  await button('saved_searches_new').click();
  await expect(page.getByPlaceholder('saved_searches_rule_placeholder')).toHaveValue('Inbox');
  await expect(page.getByRole('switch', { name: 'saved_searches_organized' })).toBeVisible();
  await expect(page.getByRole('switch', { name: 'saved_searches_organized' })).not.toBeChecked();
});
test('can review a private album without modifying original paths', async ({ page, api }) => {
  await page.goto(Route.pendingAlbums());
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  await button('pending_groups').click();
  await button('pending_album').click();
  await page.locator('main button').filter({ hasText: 'Winter trip' }).click();
  await expect(button('add_to_album_item_count')).toBeDisabled();
  await page.getByText('pending_pick').click();
  await button('add_to_album_item_count').click();
  await expect(button('add_to_album_item_count')).toBeDisabled();
  expect(api.addAssetsToAlbum).toHaveBeenCalled();
  await expect.poll(() => api.addAssetsToAlbum.calls.length).toBe(1);
});

test('does not allow a stale preview after choosing another album or a failed check', async ({
  page,
  context,
  logger,
}) => {
  let previews = 0;
  await context.route('**/api/fork/search-presets/*/correct-pending', (r) => {
    expect(r.request().postDataJSON().confirm).toBeUndefined();
    previews++;
    return previews === 1
      ? r.fulfill({ json: { from: originalPath, to: '/Games/12345_' + name, proof: 'a'.repeat(64), applied: false } })
      : r.fulfill({ status: 409, json: {} });
  });
  await page.goto(Route.pendingAlbums());
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  await button('pending_groups').click();
  await button('pending_prefix').click();
  await page.locator('main button').filter({ hasText: 'Game A' }).click();
  await button('pending_preview_prefix').click();
  await expect(button('pending_rename')).toBeVisible();
  await page.getByLabel('pending_check_target').selectOption(second);
  await expect(button('pending_rename')).toHaveCount(0);
  await button('pending_preview_prefix').click();
  await expect(page.getByText('pending_blocked')).toBeVisible();
  await expect(button('pending_rename')).toHaveCount(0);
  expect(previews).toBe(2);
  expect(logger.error).toHaveBeenCalledWith(/409/);
});
