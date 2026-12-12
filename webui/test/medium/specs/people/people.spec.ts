import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test('people cards keep their relative order after dragging and reloading', async ({ page, api, data }) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const people = ['Ari', 'Bo', 'Cheng'].map((name) => factory.person({ name }));
  data.addPeople(people);
  await page.goto(Route.people());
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
  await page.goto(Route.people());
  const cards = page.locator('[data-order-id]');
  await expect(cards).toHaveCount(2);
  await cards.last().dragTo(cards.first());
  await expect(cards.first()).toHaveAttribute('data-order-id', b.id);
  await page.reload();
  await expect(cards).toHaveCount(2);
  await expect(cards.first()).toHaveAttribute('data-order-id', b.id);
});
