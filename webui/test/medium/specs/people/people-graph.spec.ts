import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test.afterEach(async ({ page }) => {
  await page.unrouteAll({ behavior: 'wait' });
});
test('people graph keeps me centered and separates group suggestions from links', async ({ page, api, data }) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const persons = ['Alex', 'Ben', 'Cam', 'Dee'].map((name) => factory.person({ name }));
  data.addPeople(persons);
  const [a, b, c, d] = persons.map((p) => p.id);
  const values: Record<string, string> = {};
  await page.route('**/api/fork/browse-preferences/people-graph?*', (route) => {
    if (route.request().method() === 'PATCH') {
      Object.assign(values, route.request().postDataJSON());
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: values });
  });
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) =>
    route.fulfill({ json: { [a]: 'Family', [d]: 'Family' } }),
  );
  let requests = 0;
  await page.route('**/api/fork/people/graph', (route) =>
    ++requests === 1
      ? route.fulfill({ status: 202, json: [] })
      : route.fulfill({
          json: [
            { from: a, to: b, count: 7, events: 2, kind: 'together', photo: a },
            { from: b, to: c, count: 1, events: 1, kind: 'time', gapSeconds: 135, photo: c, other: b },
          ],
        }),
  );

  await page.route('**/api/fork/people/graph?*', (route) =>
    route.fulfill({
      json: { items: [{ photo: c, other: b, at: 1_700_000_000, gapSeconds: 135 }], pages: 1, total: 1 },
    }),
  );
  await page.goto(Route.people());
  await page.getByText('people_graph.title', { exact: true }).click();
  const choose = (id: string) => page.locator('[data-person="' + id + '"]').click();
  await choose(a);
  expect(requests).toBe(0);
  await page.getByText('people_graph.set').click();
  await expect(page.getByText('people_graph.building')).toBeVisible();
  const center = page.locator('.center[data-node="' + a + '"]');
  await expect(center).toHaveAttribute('style', /left: 50%.*top: 50%/);

  await expect(page.locator('[data-edge]')).toHaveCount(1);
  await page.getByText('people_graph.second', { exact: true }).click();
  await page.locator('input[type=range]').press('Home');
  await expect(page.locator('[data-edge]')).toHaveCount(2);

  await choose(b);
  await expect(page.locator('.detail')).toContainText('Family');
  await page.getByText('people_graph.reject').click();
  await expect(page.locator('[data-edge]')).toHaveCount(0);
  await page.getByText('undo', { exact: true }).click();
  await expect(page.locator('[data-edge]')).toHaveCount(2);
  await choose(d);
  await page.getByText('people_graph.connect').click();
  await expect(page.locator('[data-edge]')).toHaveCount(3);
  await choose(b);
  await page.getByText('people_graph.explore').click();
  await choose(c);
  await expect(center).toHaveAttribute('style', /left: 50%.*top: 50%/);
  await expect(page.locator('.detail .time')).toContainText('135');
  await expect(page.locator('line[stroke-dasharray="2 4"]')).toHaveCount(1);
  await page.locator('.detail .time').click();
  await expect(page.locator('dialog .tile img')).toHaveCount(2);
  await page.locator('dialog .tile').click();
  await expect(page.locator('dialog .preview img')).toHaveCount(2);
  await page.keyboard.press('Escape');
  await expect(page.locator('dialog .tile')).toHaveCount(1);
  await page.keyboard.press('Escape');
  await expect(page.locator('dialog')).toHaveCount(0);
  await expect(page.locator('.detail .time')).toContainText('135');
  await choose(c);
  await page.getByText('people_graph.set').click();
  await expect(page.locator('.center[data-node="' + c + '"]')).toHaveCount(1);
  await choose(a);
  await page.getByText('people_graph.set').click();
  await expect(center).toHaveCount(1);
  expect(requests).toBe(2);
  await page.reload();
  await expect(center).toHaveCount(1);
  await expect(page.locator('[data-edge]')).toHaveCount(2);
});

test('people graph keeps strong direct neighbors when zooming and dragging large networks', async ({
  page,
  api,
  data,
}) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const persons = Array.from({ length: 201 }, (_, i) => factory.person({ name: 'Test ' + i }));
  data.addPeople(persons);
  const me = persons[0].id;
  await page.route('**/api/fork/browse-preferences/people-graph?*', (route) => route.fulfill({ json: { self: me } }));
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => route.fulfill({ json: {} }));
  await page.route('**/api/fork/people/graph', (route) =>
    route.fulfill({
      json: persons
        .slice(1)
        .map((p, i) => ({ from: me, to: p.id, count: 200 - i, events: 200 - i, kind: 'together', photo: me })),
    }),
  );
  await page.goto(Route.peopleGraph());
  const center = page.locator('.center[data-node="' + me + '"]');
  await expect(center).toHaveCount(1);
  await expect(page.locator('[data-node]').nth(22)).toBeVisible();
  expect(
    await page
      .locator('[data-node]')
      .evaluateAll((nodes) => nodes.slice(1, 23).map((n) => (n as HTMLElement).dataset.node)),
  ).toEqual(persons.slice(1, 23).map((p) => p.id));
  await page.getByText('people_graph.fit', { exact: true }).click();
  await expect(page.locator('[data-node]')).toHaveCount(201);
  await expect(page.locator('[data-edge]')).toHaveCount(200);
  await page.getByText('people_graph.reset', { exact: true }).click();
  await page.locator('.orbit').evaluate((el) => el.scrollIntoView({ block: 'center' }));
  const box = await page.locator('.orbit').boundingBox();
  if (!box) throw new Error('Missing canvas');
  const node = page.locator('[data-node="' + persons[1].id + '"]');
  const initial = await node.getAttribute('style');
  await page.mouse.move(box.x + 12, box.y + 75);
  await page.mouse.down();
  await page.mouse.move(box.x + 38, box.y + 95, { steps: 4 });
  await page.mouse.up();
  await expect(node).not.toHaveAttribute('style', initial ?? '');
  await page.mouse.wheel(0, 120);
  await expect(page.locator('.tools')).not.toContainText('100%');
  await expect(center).toHaveAttribute('style', /left: 50%.*top: 50%/);
});
