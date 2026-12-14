import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test('successive drags persist the complete last order without browser storage', async ({ page, api, data }) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const people = ['A', 'B', 'C'].map((name) => factory.person({ name }));
  data.addPeople(people);
  const writes: string[] = [];
  await page.route('**/api/fork/browse-preferences/people?*', async (route) => {
    if (route.request().method() === 'PATCH') {
      writes.push(route.request().postDataJSON().order);
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: { order: writes.at(-1) } });
  });
  await page.goto(Route.people());
  const cards = page.locator('[data-order-id]');
  const ids = () => cards.evaluateAll((nodes) => nodes.map((node) => (node as HTMLElement).dataset.orderId));
  await expect(cards).toHaveCount(3);
  const [a, b, c] = await ids();
  await cards.first().dragTo(cards.last());
  await expect.poll(ids).toEqual([b, c, a]);
  await cards.first().dragTo(cards.last());
  await expect.poll(() => writes).toEqual([[b, c, a].join(','), [c, a, b].join(',')]);
  await page.evaluate(() => localStorage.removeItem('people-custom-orders'));
  await page.reload();
  await expect.poll(ids).toEqual([c, a, b]);
});

test('the person timeline exclusion applies only to images and can be restored', async ({ page, api, data }) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const person = factory.person({ name: 'A' });
  data.addPeople(person);
  const values: Record<string, string> = {};
  await page.route('**/api/fork/browse-preferences/people-timeline?*', async (route) => {
    if (route.request().method() === 'PATCH') {
      Object.assign(values, route.request().postDataJSON());
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: values });
  });
  await page.route('**/api/fork/album-categories', (route) => route.fulfill({ json: { categories: [], groups: [] } }));
  const scopes: unknown[] = [];
  await page.route('**/api/fork/timeline/buckets?*', (route) => {
    scopes.push(route.request().postDataJSON());
    return route.fulfill({ json: [] });
  });
  const change = async (name: string) => {
    await page.goto(Route.people());
    await page.locator('[data-order-id] a').first().click({ button: 'right' });
    await page.getByRole('menuitem', { name, exact: true }).click();
  };
  await change('exclude_person_timeline');
  await expect.poll(() => values[person.id]).toBe('true');
  await page.goto(Route.photos());
  await expect
    .poll(() => scopes[0])
    .toMatchObject({ rules: [{ filter: { personIds: { any: [person.id] }, type: { eq: 'IMAGE' } } }] });
  await change('restore_person_timeline');
  await expect.poll(() => values[person.id]).toBe('false');
  expect(api.updatePerson).not.toHaveBeenCalled();
});

test('right click in full photo preview sets the current portrait', async ({ page, api, data, app }) => {
  const person = factory.person({ name: 'Ari' });
  const photo = factory.asset({ ownerId: data.user.id });
  data.addPeople(person).addAssets(photo);
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    getPerson: () => ({ json: person }),
    getPersonStatistics: () => ({ json: { assets: 1 } }),
    updatePerson: () => ({ json: person }),
  });
  await page.goto(Route.viewPerson(person));
  await app.timeline.thumbnail(photo).click();
  await app.viewer.waitForAsset(photo);
  await page.getByTestId('viewer-content').click({ button: 'right' });
  await page
    .getByRole('menu', { name: 'actions', exact: true })
    .getByRole('menuitem', { name: 'set_as_featured_photo', exact: true })
    .click({ timeout: 4000 });
  await expect(page.getByText('feature_photo_updated', { exact: true })).toBeVisible();
  expect(api.updatePerson).toHaveBeenCalledWith({ params: { id: person.id }, body: { featureFaceAssetId: photo.id } });
});
