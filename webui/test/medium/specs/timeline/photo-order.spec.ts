import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const previous of ['oldest', 'random']) {
  test('photos show the newest thumbnail when switching from ' + previous, async ({ page, data, app, api }) => {
    api.on({ getForkLocalizedNames: () => ({ json: [] }) });
    const photo = factory.asset({ ownerId: data.user.id, fileCreatedAt: '2025-01-01T10:00:00.000Z' });
    data.addAssets([photo]);
    await page.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
    api.on({ searchRandom: () => ({ json: [photo] }) });
    await page.goto(Route.photos());
    const sort = page.getByRole('combobox', { name: 'display_order' });
    await expect(app.timeline.thumbnail(photo)).toBeVisible();
    await sort.selectOption(previous);
    await expect(app.timeline.thumbnail(photo)).toBeVisible();
    if (previous === 'random') {
      expect(api.searchRandom).toHaveBeenCalledWith({
        body: {
          forkShuffle: { seed: expect.any(Number) },
          type: 'IMAGE',
          visibility: 'timeline',
          size: 60,
          withDeleted: false,
        },
      });
    }
    await sort.selectOption('latest');
    await expect(page.locator('#virtual-timeline')).toHaveCount(1);
    await expect(app.timeline.thumbnail(photo)).toBeVisible();
    await expect(app.timeline.thumbnail(photo)).toBeInViewport();
    await page.unroute('**/api/fork/scene-stacks/query');
  });
}
