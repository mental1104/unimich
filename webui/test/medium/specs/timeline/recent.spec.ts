import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test('recent additions use the stack month and keep the original cover', async ({ page, api, data, app }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.route('**/api/fork/scene-stacks/query', (route) => route.fulfill({ json: { groups: [] } }));
  const cover = factory.asset({ ownerId: data.user.id, fileCreatedAt: '2020-01-01T12:00:00Z' });
  data.addAssets([cover]);
  const batch = data.timeBucket(cover.fileCreatedAt);
  batch.createdAt = ['2025-07-15T08:00:00Z'];
  const calls: string[] = [];
  await page.route('**/api/fork/timeline/*?*', (route) => {
    const query = new URL(route.request().url()).searchParams;
    calls.push(query.get('orderBy') + '/' + query.get('withStacked'));
    return route.fulfill({ json: query.has('timeBucket') ? batch : [{ timeBucket: '2025-07-01', count: 1 }] });
  });
  await page.goto(Route.photos());
  const sort = page.getByRole('combobox', { name: 'display_order' });
  await sort.selectOption('recent');
  await expect.poll(() => calls).toEqual(['createdAt/true', 'createdAt/true']);
  await expect(app.timeline.thumbnail(cover)).toBeVisible();
  await page.reload();
  await expect(sort).toHaveValue('recent');
});
