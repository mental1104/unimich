import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test('studio keeps a finished pick separate from individual review after reload', async ({
  context,
  page,
  data,
  api,
}) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const assets = [factory.asset(), factory.asset()];
  data.addAssets(assets);
  const album = factory.album({ albumName: 'Studio' });
  data.addAlbums(album);
  const ids = assets.map((a) => a.id);
  await context.route('**/api/timeline/buckets?*', (route) =>
    route.fulfill({ json: [{ timeBucket: '2026-01-01T00:00:00Z', count: 2 }] }),
  );
  await context.route('**/api/timeline/bucket?*', (route) =>
    route.fulfill({ json: { id: ids, isImage: [true, true] } }),
  );
  await context.route('**/api/fork/scene-stacks/query', (route) =>
    route.fulfill({ json: { groups: [{ id: 'one', members: ids, coverId: ids[0] }] } }),
  );
  await context.route('**/api/fork/framing/*', (route) => route.fulfill({ json: {} }));
  await page.goto(Route.studio(album.id, true));
  const next = page.getByTestId('studio-next');
  await next.click();
  const keep = page.getByRole('button', { name: /studio.keep/ });
  await expect(keep).toBeDisabled();
  await page.keyboard.press('1');
  await keep.click();
  await expect(next).toHaveText('studio.finish');
  await next.click();
  await page.reload();
  await expect(next).toHaveText('studio.reopen');
  await page.getByRole('link', { name: 'studio.review', exact: true }).click();
  await expect(page.getByTestId('studio-item')).toHaveCount(2);
  await expect(page.getByText('studio.pending', { exact: true })).toHaveCount(2);
});
