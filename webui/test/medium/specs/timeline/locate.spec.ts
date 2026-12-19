import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const source of ['album', 'photos', 'viewer', 'random']) {
  test('locate the clicked photo from ' + source, async ({ page, data, api, app }) => {
    api.on({ getForkLocalizedNames: () => ({ json: [] }) });
    const target = factory.asset({ ownerId: data.user.id, fileCreatedAt: '2021-01-02T10:00:00.000Z' });
    const album = factory.album();
    const others = Array.from({ length: 100 }, () =>
      factory.asset({ ownerId: data.user.id, fileCreatedAt: '2025-01-02T10:00:00.000Z' }),
    );
    data
      .addAssets([target, ...others])
      .addAlbums(album)
      .addToAlbum(album.id, [target]);
    const setup = await page.addInitScript(
      ({ id, source }) => {
        if (location.protocol !== 'http:' && location.protocol !== 'https:') return;
        const prefix = 'immich.browse.' + id + '.photos.';
        localStorage.setItem(prefix + 'sort', 'oldest');
        localStorage.setItem(prefix + 'sceneStacks', 'false');
        if (source === 'album') {
          localStorage.setItem(prefix + 'media', 'video');
          localStorage.setItem(prefix + 'ratings', '5');
          localStorage.setItem(prefix + 'favorites', '1');
        }
      },
      { id: data.user.id, source },
    );
    if (source === 'random') {
      api.on({ searchRandom: () => ({ json: [target] }) });
      await page.goto(Route.randomPhotos());
      expect(api.searchRandom).toHaveBeenCalledWith({
        body: expect.objectContaining({ type: 'IMAGE', visibility: 'timeline' }),
      });
    } else await page.goto(source === 'photos' ? Route.photos() : Route.viewAlbum(album));
    await setup.dispose();
    const thumb = app.timeline.thumbnail(target);
    if (source === 'viewer') {
      await page.route('**/api/fork/photo-edit-advice', (route) => route.fulfill({ json: { projects: [] } }));
      await thumb.click();
      await page.getByTestId('viewer-content').click({ button: 'right' });
    } else {
      await thumb.click({ button: 'right' });
    }
    await page
      .getByRole('menu', { name: 'actions', exact: true })
      .getByRole('menuitem', { name: 'view_in_timeline' })
      .click({ timeout: 5000 });
    await expect(page).toHaveURL(Route.photos({ at: target.id, locate: 'photo' }));
    await expect(page.getByRole('combobox', { name: 'display_order' })).toHaveValue('latest');
    await expect(thumb.locator('[data-timeline-target]')).toBeInViewport({ ratio: 0.95 });
    await expect(thumb).not.toHaveAttribute('data-selected');
    expect(
      await page.evaluate((id) => localStorage.getItem('immich.browse.' + id + '.photos.sort'), data.user.id),
    ).toBe('oldest');
  });
}

test('locate the exact stack member from the version strip', async ({ page, data, api, app }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.route('**/api/assets/*/metadata', (route) => route.fulfill({ json: [] }));
  await page.route('**/api/fork/scene-stacks/query', (route) => route.fulfill({ json: { groups: [] } }));
  await page.route('**/api/fork/photo-versions/query', (route) => route.fulfill({ json: [] }));
  await page.route('**/api/fork/photo-edit-advice', (route) => route.fulfill({ json: { projects: [] } }));
  const primary = factory.asset({ ownerId: data.user.id });
  const member = factory.asset({ ownerId: data.user.id });
  data.addStacks(factory.stack({ assets: [primary, member] }));
  await page.goto(Route.viewAsset(primary));
  await app.viewer.stackThumbnail(member).click({ button: 'right' });
  await page
    .getByRole('menu', { name: 'actions', exact: true })
    .getByRole('menuitem', { name: 'view_in_timeline' })
    .click();
  await expect(page).toHaveURL(Route.photos({ at: member.id, locate: 'photo' }));
  await expect(app.timeline.thumbnail(member).locator('[data-timeline-target]')).toBeInViewport();
  await expect(app.timeline.thumbnail(primary).locator('[data-timeline-target]')).toHaveCount(0);
});

test('locate only the right-clicked member of a selection', async ({ page, data, api, app }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const first = factory.asset({ ownerId: data.user.id });
  const second = factory.asset({ ownerId: data.user.id });
  data.addAssets([first, second]);
  api.on({ searchRandom: () => ({ json: [first, second] }) });
  await page.goto(Route.randomPhotos());
  expect(api.searchRandom).toHaveBeenCalledWith({
    body: expect.objectContaining({ type: 'IMAGE', visibility: 'timeline' }),
  });
  await app.timeline.thumbnail(first).click({ modifiers: ['Meta'] });
  await app.timeline.thumbnail(second).click({ modifiers: ['Meta'] });
  await expect(app.timeline.thumbnail(first)).toHaveAttribute('data-selected', 'true');
  await expect(app.timeline.thumbnail(second)).toHaveAttribute('data-selected', 'true');
  await app.timeline.thumbnail(second).click({ button: 'right' });
  await page
    .getByRole('menu', { name: 'actions', exact: true })
    .getByRole('menuitem', { name: 'view_in_timeline' })
    .click();
  await expect(app.timeline.thumbnail(second).locator('[data-timeline-target]')).toBeInViewport();
  await expect(app.timeline.thumbnail(first).locator('[data-timeline-target]')).toHaveCount(0);
});
