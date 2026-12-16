import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AssetTypeEnum } from '@immich/sdk';

test('person close and Escape preserve the list and browser Forward', async ({ page, api, data, app, context }) => {
  const person = factory.person({ name: 'Ari' });
  const photo = factory.asset();
  data.addPeople(person).addAssets(photo);
  await context.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    getClusterGroupUsers: () => ({ json: [] }),
    getPerson: () => ({ json: person }),
    getPersonStatistics: () => ({ json: { assets: 1 } }),
  });
  const list = Route.people() + '?peopleSort=custom';
  await page.goto(list);
  await page.locator('[data-order-id] a').first().click();
  await expect(page).toHaveURL(new RegExp(person.id));
  await app.timeline.thumbnail(photo).click();
  await app.viewer.waitForAsset(photo);
  await app.viewer.backButton.click();
  await expect(app.timeline.thumbnail(photo)).toBeInViewport();
  await page.getByRole('button', { name: 'close', exact: true }).first().click();
  await expect(page).toHaveURL(list);
  await page.goForward();
  await expect(page).toHaveURL(new RegExp(person.id));
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(list);
});
test('hiding names keeps portraits and remembers the choice without renaming anyone', async ({ page, api, data }) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  data.addPeople([factory.person({ name: 'Ari' }), factory.person({ name: '' })]);
  await page.goto(Route.people() + '?view=list');
  const toggle = page.getByRole('switch', { name: 'hide_people_names' });
  const names = page.locator('[data-order-id] input');
  await expect(names).toHaveCount(2);
  await toggle.click();
  await expect(names).toHaveCount(0);
  await page.reload();
  await expect(toggle).toBeChecked();
  await expect(names).toHaveCount(0);
  await expect(page.locator('[data-order-id] a')).toHaveCount(2);
  await expect(page.getByTitle('Ari')).toHaveCount(0);
  await toggle.click();
  await expect(names).toHaveCount(2);
  await expect(page.getByTitle('Ari')).toHaveCount(1);
  expect(api.updatePerson).not.toHaveBeenCalled();
});

test('people cards keep their relative order after dragging and reloading', async ({ page, api, data }) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const people = ['Ari', 'Bo', 'Cheng'].map((name) => factory.person({ name }));
  data.addPeople(people);
  await page.goto(Route.people() + '?peopleSort=custom');
  const cards = page.locator('[data-order-id]');
  const ids = () => cards.evaluateAll((nodes) => nodes.map((node) => (node as HTMLElement).dataset.orderId));
  await expect(cards).toHaveCount(3);
  const [a, b, c] = await ids();
  await cards.first().dragTo(cards.last());
  await expect.poll(ids).toEqual([b, c, a]);
  await page.reload();
  await expect.poll(ids).toEqual([b, c, a]);
  await cards.last().dragTo(cards.first());
  await expect.poll(ids).toEqual([a, b, c]);
});

test('only a single selected photo can be used as this person’s portrait', async ({ page, api, data, app }) => {
  const person = factory.person({ name: 'Ari' });
  const first = factory.asset();
  const second = factory.asset();
  data.addPeople(person).addAssets([first, second]);
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    getPerson: () => ({ json: person }),
    getPersonStatistics: () => ({ json: { assets: 2 } }),
    updatePerson: () => ({ json: person }),
  });
  await page.goto(Route.viewPerson(person));
  const portrait = page.getByRole('button', { name: 'set_as_featured_photo', exact: true });
  await app.timeline.select(first);
  await expect(portrait).toBeVisible();
  await app.timeline.select(second);
  await expect(portrait).toHaveCount(0);
  await app.timeline.select(first);
  await portrait.click();
  await expect(portrait).toHaveCount(0);
  expect(api.updatePerson).toHaveBeenCalledWith({ params: { id: person.id }, body: { featureFaceAssetId: second.id } });
});

test('dragging across pages preserves hidden people and restores the loaded order', async ({ page, api }) => {
  const a = factory.person({ name: 'Ari' });
  const hidden = factory.person({ name: 'Hidden', isHidden: true });
  const b = factory.person({ name: 'Bo' });
  api.on({
    getClusterGroupUsers: () => ({ json: [] }),
    getForkLocalizedNames: () => ({ json: [] }),
    getAllPeople: ({ params }) => {
      const index = Number(params?.page ?? 1) - 1;
      return { json: { people: [[a], [hidden], [b]][index], total: 3, hidden: 1, hasNextPage: index < 2 } };
    },
  });
  await page.goto(Route.people() + '?peopleSort=custom');
  const cards = page.locator('[data-order-id]');
  await expect(cards).toHaveCount(2);
  await cards.last().dragTo(cards.first());
  await expect(cards.first()).toHaveAttribute('data-order-id', b.id);
  await page.reload();
  await expect(cards).toHaveCount(2);
  await expect(cards.first()).toHaveAttribute('data-order-id', b.id);
});

test('right-click sets the current person’s portrait from the clicked photo only', async ({ page, api, data, app }) => {
  const person = factory.person({ name: 'Ari' });
  const photo = factory.asset({ ownerId: data.user.id });
  const other = factory.asset({ ownerId: data.user.id });
  const video = factory.asset({ ownerId: data.user.id, type: AssetTypeEnum.Video });
  data.addPeople(person).addAssets([photo, other, video]);
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    getPerson: () => ({ json: person }),
    getPersonStatistics: () => ({ json: { assets: 3 } }),
    updatePerson: () => ({ json: person }),
  });
  await page.goto(Route.viewPerson(person));
  const menu = page.getByRole('menu', { name: 'actions', exact: true });
  const portrait = menu.getByRole('menuitem', { name: 'set_as_featured_photo', exact: true });
  await app.timeline.thumbnail(photo).click({ button: 'right' });
  await portrait.click();
  await expect(page.getByText('feature_photo_updated', { exact: true })).toBeVisible();
  expect(api.updatePerson).toHaveBeenCalledWith({ params: { id: person.id }, body: { featureFaceAssetId: photo.id } });
  await app.timeline.thumbnail(video).click({ button: 'right' });
  await expect(menu).toBeVisible();
  await expect(portrait).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(menu).toHaveCount(0);
  await expect(page).toHaveURL(Route.viewPerson(person));
  await app.timeline.select(photo);
  await app.timeline.select(other);
  await app.timeline.thumbnail(other).click({ button: 'right' });
  await expect(menu).toBeVisible();
  await expect(portrait).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(menu).toHaveCount(0);
  await expect(page).toHaveURL(Route.viewPerson(person));
  expect(api.updatePerson.calls).toHaveLength(1);
});

test('zooming out fits more people per row without stretching their portraits', async ({ page, api, data }) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  data.addPeople(Array.from({ length: 24 }, (_, i) => factory.person({ name: 'Person ' + i })));
  const initial = page.viewportSize()!;
  try {
    await page.goto(Route.people() + '?view=list');
    const portraits = page.locator('[data-order-id] img');
    await expect(portraits.first()).toBeVisible();
    const measure = async (width: number) => {
      await page.setViewportSize({ width, height: 900 });
      return portraits.evaluateAll((images) => {
        const boxes = images.map((image) => image.getBoundingClientRect());
        return {
          diameter: boxes[0].width,
          columns: boxes.filter((box) => box.top === boxes[0].top).length,
          right: Math.max(...boxes.map((box) => box.right)),
        };
      });
    };
    const desktop = await measure(1800);
    const wide = await measure(2400);
    expect(wide.diameter).toBeCloseTo(desktop.diameter, 0);
    expect(wide.columns).toBeGreaterThan(desktop.columns);
    const narrow = await measure(360);
    expect(narrow.columns).toBe(2);
    expect(narrow.right).toBeLessThanOrEqual(360);
  } finally {
    await page.setViewportSize(initial);
  }
});
