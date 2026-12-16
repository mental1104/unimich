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
  await page.reload();
  await expect(group.locator('[aria-pressed=true]')).toHaveCount(5);
  expect(api.searchRandom.calls).toHaveLength(4);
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
  await page.goto(Route.people() + '?view=list');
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

test('clicking an active star again clears it even when it is the last selection', async ({ page, api }) => {
  await page.goto(Route.photos());
  const group = page.getByRole('group', { name: 'rating' });
  const buttons = group.getByRole('button');
  const latest = () => api.getTimeBuckets.calls.at(-1)?.params?.ratings;
  await buttons.nth(4).click();
  await expect.poll(latest).toBe('5,4,3,1,0');
  await expect(buttons.nth(4)).toHaveAttribute('aria-pressed', 'true');
  await buttons.nth(4).click();
  await expect.poll(latest).toBe('5,4,3,0');
  for (const i of [1, 2, 5]) await buttons.nth(i).click();
  await expect.poll(latest).toBe('5');
  await expect(group.locator('[aria-pressed=true]')).toHaveCount(1);
  await expect(buttons.first()).toBeEnabled();
  await buttons.first().click();
  await expect(group.locator('[aria-pressed=true]')).toHaveCount(0);
  await expect.poll(latest).toBe('5,4,3,2,1,0');
  await buttons.nth(3).click();
  await expect.poll(latest).toBe('2');
});

test('clearing the last people filter stays clear on reload and on the person page', async ({ page, api, data }) => {
  const person = factory.person({ name: 'Ari' });
  data.addPeople(person);
  api.on({
    getClusterGroupUsers: () => ({ json: [] }),
    getPerson: () => ({ json: person }),
    getPersonStatistics: () => ({ json: { assets: 2 } }),
  });
  await page.goto(Route.people() + '?ratings=1');
  const group = page.getByRole('group', { name: 'rating' });
  await group.getByRole('button').nth(4).click();
  await expect(group.locator('[aria-pressed=true]')).toHaveCount(0);
  await page.reload();
  await expect(group).toBeVisible();
  await expect(group.locator('[aria-pressed=true]')).toHaveCount(0);
  await expect.poll(() => api.getAllPeople.calls.at(-1)?.params?.ratings).toBe('5,4,3,2,1,0');
  await page.locator('[data-order-id] a').first().click();
  await expect.poll(() => api.getTimeBuckets.calls.at(-1)?.params?.ratings).toBe('5,4,3,2,1,0');
  await expect(group.locator('[aria-pressed=true]')).toHaveCount(0);
});

test('restores photo controls on a fresh visit independently of videos and explicit links', async ({ page, api }) => {
  await page.goto(Route.photos());
  const stars = page.getByRole('group', { name: 'rating' });
  const media = page.getByRole('group', { name: 'media_type' });
  const stacks = page.getByRole('checkbox', { name: 'scene_stacks' });
  const favorite = page.getByRole('button', { name: 'only_favorites' });
  await stacks.uncheck();
  await stars.getByRole('button').nth(4).click();
  await favorite.click();
  await expect(favorite).toHaveAttribute('aria-pressed', 'true');
  await media.getByText('all', { exact: true }).click();
  await expect(media.getByText('all', { exact: true })).toHaveAttribute('aria-pressed', 'true');
  await page.goto(Route.videos());
  await expect(stars.locator('[aria-pressed=true]')).toHaveCount(4);
  await page.goto(Route.photos() + '?media=video&favorites=0');
  await expect(media.getByText('videos', { exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(favorite).toHaveAttribute('aria-pressed', 'false');
  await page.goto(Route.photos());
  await expect(media.getByText('all', { exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(favorite).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(() => api.getTimeBuckets.calls.at(-1)?.params?.ratings).toBe('5,4,3,1,0');
  await media.getByText('photos', { exact: true }).click();
  await expect(stacks).not.toBeChecked();
  await page.reload();
  await expect(stacks).toBeVisible();
  await expect(stacks).not.toBeChecked();
});
