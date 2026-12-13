import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test.beforeEach(({ api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
});

for (const route of [Route.photos(), Route.videos(), Route.favorites()]) {
  test('filters time buckets on ' + route, async ({ page, api }) => {
    await page.goto(route);
    const group = page.getByRole('group', { name: 'rating' });
    await expect(group.locator('[aria-pressed=true]')).toHaveCount(4);
    const latest = () => api.getTimeBuckets.calls.at(-1)?.params?.ratings;
    await expect.poll(latest).toBe('5,4,3,0');
    await group.getByText('all', { exact: true }).click();
    await expect.poll(latest).toBe('5,4,3,2,1,0');
    await group.getByText('reset', { exact: true }).click();
    await expect.poll(latest).toBe('5,4,3,0');
  });
}
test('random sampling respects the selection on shuffle', async ({ page, api }) => {
  api.on({ searchRandom: () => ({ json: [] }) });
  await page.goto(Route.randomPhotos());
  const group = page.getByRole('group', { name: 'rating' });
  await group.getByRole('button').nth(4).click();
  await expect.poll(() => api.searchRandom.calls.at(-1)?.params?.ratings).toBe('5,4,3,1,0');
  await page.getByRole('button', { name: 'shuffle_photos' }).click();
  await expect.poll(() => api.searchRandom.calls.length).toBe(3);
  expect(api.searchRandom.calls.at(-1)?.params?.ratings).toBe('5,4,3,1,0');
  expect(api.searchRandom).toHaveBeenCalledWith({ body: expect.objectContaining({ type: 'IMAGE' }) });
  expect(api.searchRandom).toHaveBeenCalledWith({
    params: { ratings: '5,4,3,1,0' },
    body: expect.objectContaining({ type: 'IMAGE' }),
  });
});
test('people cards carry ratings into the person timeline', async ({ page, api, data }) => {
  const person = factory.person({ name: 'Ari' });
  data.addPeople(person);
  api.on({
    getClusterGroupUsers: () => ({ json: [] }),
    getPerson: () => ({ json: person }),
    getPersonStatistics: () => ({ json: { assets: 2 } }),
  });
  await page.goto(Route.people());
  const group = page.getByRole('group', { name: 'rating' });
  await group.getByText('all', { exact: true }).click();
  await expect.poll(() => api.getAllPeople.calls.at(-1)?.params?.ratings).toBe('5,4,3,2,1,0');
  await page.locator('[data-order-id] a').first().click();
  await expect.poll(() => api.getTimeBuckets.calls.at(-1)?.params?.ratings).toBe('5,4,3,2,1,0');
  await group.getByText('reset', { exact: true }).click();
  await expect.poll(() => api.getTimeBuckets.calls.at(-1)?.params?.ratings).toBe('5,4,3,0');
});
test('map marker requests follow ratings', async ({ page, api }) => {
  api.on({ getMapMarkers: () => ({ json: [] }) });
  await page.goto(Route.map());
  const latest = () => api.getMapMarkers.calls.at(-1)?.params?.ratings;
  await expect.poll(latest).toBe('5,4,3,0');
  await page.getByRole('group', { name: 'rating' }).getByText('all', { exact: true }).click();
  await expect.poll(latest).toBe('5,4,3,2,1,0');
});
