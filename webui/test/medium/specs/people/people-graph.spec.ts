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

  const searches: string[] = [];
  await page.route('**/api/search/metadata*', (route) => {
    searches.push(route.request().postDataJSON().personIds[0]);
    return route.fulfill({
      json: { assets: { items: [{ id: d, fileCreatedAt: '2023-01-01T00:00:00Z' }], total: 1, nextPage: null } },
    });
  });
  await page.goto(Route.people());
  await expect(page).toHaveURL(Route.peopleGraph());
  const analysis = () => page.getByText('people_graph.analysis', { exact: true }).click();
  const choose = async (id: string) => {
    if (await page.locator('aside .dismiss').count()) await page.locator('aside .dismiss').click();
    if (await page.locator('.controls button[aria-expanded]').count())
      await page.locator('.controls button[aria-expanded]').click();
    await page.locator('[data-person="' + id + '"]').click();
  };

  await choose(a);
  expect(requests).toBe(0);
  await page.getByText('people_graph.set').click();
  await expect(page.getByText('people_graph.building')).toBeVisible();
  const center = page.locator('.center[data-node="' + a + '"]');
  await expect(center).toHaveAttribute('style', /left: 50%.*top: 50%/);

  await expect(page.locator('[data-edge]')).toHaveCount(1);
  await expect(page.locator('[data-edge]')).toHaveAttribute('stroke-dasharray', '6 4');
  await page.getByText('people_graph.second', { exact: true }).click();
  await page.locator('input[type=range]').press('Home');
  await expect(page.locator('[data-edge]')).toHaveCount(2);

  await page.locator('[data-node="' + b + '"]').click();
  await expect(page.locator('aside .tile')).toHaveCount(1);
  await expect(page.locator('.detail')).toHaveCount(0);
  await expect(page.locator('aside [data-connection]')).toContainText('people_graph.connect');
  await analysis();
  await expect(page.locator('.detail')).toContainText('Family');
  await page.getByText('people_graph.connect').click();
  await expect(page.locator('[data-edge]:not([stroke-dasharray])')).toHaveCount(1);
  await page.getByText('undo', { exact: true }).click();
  await expect(page.locator('[data-edge][stroke-dasharray]')).toHaveCount(2);
  await page.getByText('people_graph.reject').click();
  await expect(page.locator('[data-edge]')).toHaveCount(0);
  await page.getByText('undo', { exact: true }).click();
  await expect(page.locator('[data-edge]')).toHaveCount(2);
  await page.getByText('people_graph.album', { exact: true }).click();
  await page.locator('aside select').selectOption('-1');
  await expect(page.locator('aside .tile img')).toHaveCount(1);
  expect(searches.at(-1)).toBe(b);
  await choose(d);
  await expect(page.locator('aside .tile img')).toHaveCount(1);
  expect(searches.at(-1)).toBe(d);
  await analysis();
  await page.getByText('people_graph.connect').click();
  await expect(page.locator('[data-edge]')).toHaveCount(3);
  await choose(b);
  await analysis();
  await page.getByText('people_graph.explore').click();
  await choose(c);
  await page.locator('aside select').selectOption('0');
  await expect(page.locator('.center[data-node="' + b + '"]')).toHaveAttribute('style', /left: 50%.*top: 50%/);
  await expect(page.locator('aside .tile img')).toHaveCount(2);
  await expect(page.locator('line[stroke-dasharray="2 4"]')).toHaveCount(1);
  await page.locator('aside .tile').click();
  await expect(page.locator('dialog .preview img')).toHaveCount(2);
  await page.keyboard.press('Escape');
  await expect(page.locator('dialog')).not.toBeVisible();
  await expect(page.locator('aside .tile img')).toHaveCount(2);
  await analysis();
  await expect(page.locator('.detail .time')).toContainText('135');

  await page.getByText('people_graph.set').click();
  await expect(page.locator('.center[data-node="' + c + '"]')).toHaveCount(1);
  await choose(a);
  await analysis();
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
      json: [
        { from: persons[1].id, to: persons[2].id, count: 6, events: 6, kind: 'near', photo: me },
        ...persons
          .slice(1)
          .map((p, i) => ({ from: me, to: p.id, count: 200 - i, events: 200 - i, kind: 'together', photo: me })),
      ],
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
  await expect(page.locator('[data-edge][stroke-dasharray]')).toHaveCount(201);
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
  await expect(center).not.toHaveAttribute('style', /left: 50%.*top: 50%/);
  await page.getByText('people_graph.reset', { exact: true }).click();
  await page.getByRole('button', { name: 'people_graph.in', exact: true }).click();
  const pos = await center.boundingBox();
  if (!pos) throw new Error('Missing center');
  await page.mouse.move(pos.x + pos.width / 2, pos.y + pos.height / 2);
  await page.mouse.down();
  await page.mouse.move(pos.x + pos.width / 2 - 40, pos.y + pos.height / 2 - 35, { steps: 6 });
  await page.mouse.up();
  await expect.poll(() => center.evaluate((el) => el.getBoundingClientRect().x)).toBeLessThan(pos.x - 30);
  await page.mouse.wheel(38, 25);
  await expect.poll(() => center.evaluate((el) => el.getBoundingClientRect().y)).toBeLessThan(pos.y - 50);
  await expect(page.locator('.tools')).toContainText('125%');
  await expect(page.locator('[data-picked]')).toHaveCount(0);
  await page.getByText('people_graph.reset', { exact: true }).click();
  await expect(center).toHaveAttribute('style', /left: 50%.*top: 50%/);
  await page.getByText('people_graph.world', { exact: true }).click();
  await expect(page.locator('[data-node]')).toHaveCount(201);
  await expect(page.locator('.node.dot')).toHaveCount(201);
  await node.dblclick();
  await expect(page.locator('.center')).toHaveAttribute('data-node', persons[1].id);
  const previousViewport = page.viewportSize();
  await page.setViewportSize({ width: 2200, height: 1000 });
  const orbit = page.locator('.orbit');
  const sidebar = page.locator('.workspace > aside');
  await expect(sidebar).toHaveCount(0);
  await page.route('**/api/search/metadata*', (route) => route.fulfill({ json: { assets: { items: [], total: 0 } } }));
  await page.locator('.center').click();
  await expect.poll(() => sidebar.evaluate((el) => el.clientWidth)).toBeLessThanOrEqual(560);
  await expect.poll(() => orbit.evaluate((el) => el.clientWidth / el.clientHeight)).toBeGreaterThan(1.8);
  await page.setViewportSize({ width: 800, height: 900 });
  await expect
    .poll(() =>
      sidebar.evaluate(
        (el) => el.getBoundingClientRect().top >= document.querySelector('.canvas')!.getBoundingClientRect().bottom,
      ),
    )
    .toBe(true);
  if (previousViewport) await page.setViewportSize(previousViewport);
});

test('people graph keeps identity while exploring unrelated groups and navigating back', async ({
  page,
  api,
  data,
}) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const people = ['Self', 'Link', 'Other', 'Peer', 'Solo'].map((name) => factory.person({ name }));
  data.addPeople(people);
  const [me, b, c, d, solo] = people.map((p) => p.id);
  let writes = 0,
    reads = 0;
  await page.route('**/api/fork/browse-preferences/people-graph?*', (route) => {
    if (route.request().method() !== 'GET') writes++;
    return route.fulfill({ json: { self: me } });
  });
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) =>
    route.fulfill({ json: { [b]: 'Family', [solo]: 'Family' } }),
  );
  await page.route('**/api/fork/people/graph', (route) => {
    reads++;
    return route.fulfill({
      json: [
        [me, b],
        [c, d],
      ].map(([from, to]) => ({ from, to, count: 8, events: 8, kind: 'together', photo: from })),
    });
  });
  await page.route('**/api/fork/people/graph?*', (route) =>
    route.fulfill({ json: { items: [{ photo: c, at: 1_700_000_000 }], pages: 1, total: 1 } }),
  );
  await page.route('**/api/search/metadata*', (route) => route.fulfill({ json: { assets: { items: [], total: 0 } } }));
  const node = (id: string) => page.locator('[data-node="' + id + '"]');
  const centered = (id: string) => expect(page.locator('.center')).toHaveAttribute('data-node', id);
  const action = (key: string) => page.getByRole('button', { name: 'people_graph.' + key });
  await page.goto(Route.peopleGraph());
  await centered(me);
  await expect(node(b)).toBeVisible();
  await expect(node(c)).toHaveCount(0);
  await action('world').click();
  await expect(page.locator('[data-node]')).toHaveCount(5);
  await expect(page.locator('[data-edge]')).toHaveCount(2);
  await expect(node(solo)).toBeVisible();
  await page.locator('line.hit').and(page.locator('[aria-label*="Other"][aria-label*="Peer"]')).press('Enter');
  await expect(page.locator('aside .tile img')).toHaveCount(1);
  await expect(action('world')).toHaveAttribute('aria-pressed', 'true');
  await node(c).dblclick();
  await centered(c);
  await expect(node(me)).toHaveCount(0);
  await node(d).dblclick();
  await centered(d);
  await action('back').click();
  await centered(c);
  await action('back').click();
  await expect(action('world')).toHaveAttribute('aria-pressed', 'true');
  await action('home').click();
  await centered(me);
  await expect(action('back')).toHaveCount(0);
  expect(writes).toBe(0);
  expect(reads).toBe(1);
});

test('people graph keeps only photos containing every picked person across views and pages', async ({
  page,
  api,
  data,
}) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const people = ['Self', 'Ben', 'Cam', 'Dee'].map((name) => factory.person({ name }));
  data.addPeople(people);
  const [me, b, c, d] = people.map((p) => p.id);
  await page.route('**/api/fork/browse-preferences/people-graph?*', (route) => route.fulfill({ json: { self: me } }));
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => route.fulfill({ json: {} }));
  await page.route('**/api/fork/people/graph', (route) =>
    route.fulfill({ json: [b, c].map((to) => ({ from: me, to, count: 8, events: 8, kind: 'together', photo: me })) }),
  );
  const queries: { personIds: string[]; page: number }[] = [];
  await page.route('**/api/search/metadata*', (route) => {
    const q = route.request().postDataJSON();
    queries.push(q);
    const ids = q.personIds.includes(d) ? [] : q.personIds.length === 3 ? [b] : q.page === 1 ? [c, d] : [b];
    return route.fulfill({
      json: {
        assets: {
          items: ids.map((id) => ({ id, fileCreatedAt: '2023-01-01T00:00:00Z' })),
          total: ids.length,
          nextPage: ids.length === 2 ? '2' : null,
        },
      },
    });
  });
  const node = (id: string) => page.locator('[data-node="' + id + '"]');
  const tiles = page.locator('aside .tile');
  await page.goto(Route.peopleGraph());
  await expect(page.getByRole('button', { name: 'people_graph.pick', exact: true })).toHaveCount(0);
  const centerX = () => page.locator('.orbit').evaluate((el) => el.getBoundingClientRect().left + el.clientWidth / 2);
  await page.setViewportSize({ width: 1440, height: 900 });
  const original = await centerX();
  await expect(page.locator('.workspace > aside')).toHaveCount(0);
  await node(b).click();
  await expect(page.locator('.graph-column .selection [data-picked]')).toHaveCount(1);
  await expect.poll(centerX).toBeLessThan(original - 100);
  await expect(page.locator('aside .directory, aside input[type=search], aside [data-picked]')).toHaveCount(0);
  await expect(tiles).toHaveCount(2);
  expect(queries.at(-1)?.personIds).toEqual([b]);
  await node(c).click();
  await expect(page.locator('[data-edge][data-shared]')).toHaveCount(2);
  await expect(node(me)).toHaveClass(/shared/);
  await expect(node(b).locator('.order')).toHaveText('1');
  await expect(node(c).locator('.order')).toHaveText('2');
  await expect(page.locator('.selection .chips b')).toHaveText(['1', '2']);
  await expect(page.locator('.selection + .legend')).toBeVisible();
  await expect(tiles).toHaveCount(2);
  expect(queries.at(-1)).toMatchObject({ personIds: [b, c], type: 'IMAGE', withDeleted: false, page: 1 });
  await page.locator('aside footer').getByText('next', { exact: true }).click();
  await expect(tiles).toHaveCount(1);
  expect(queries.at(-1)).toMatchObject({ personIds: [b, c], page: 2 });
  await node(me).click();
  await expect(page.locator('[data-edge][data-shared]')).toHaveCount(2);
  await expect.poll(() => queries.at(-1)).toMatchObject({ personIds: [b, c, me], page: 1 });
  await tiles.click();
  await expect(page.locator('dialog header')).toContainText('Ben · Cam · Self');
  await page.keyboard.press('Escape');
  await page.getByText('people_graph.world', { exact: true }).click();
  await expect(page.locator('[data-picked]')).toHaveCount(3);
  await node(d).click();
  await expect(page.getByText('people_graph.no_shared')).toBeVisible();
  expect(queries.at(-1)?.personIds).toEqual([b, c, me, d]);
  await page.locator('aside .empty button').click();
  await expect(tiles).toHaveCount(1);
  await page.locator('.selection').getByText('people_graph.new_pair', { exact: true }).click();
  await expect(tiles).toHaveCount(0);
  await expect(page.locator('.workspace > aside')).toHaveCount(0);
  await expect(page.locator('.order')).toHaveCount(0);
  await expect.poll(centerX).toBeCloseTo(original, 0);
  await expect(page.locator('[data-picked]')).toHaveCount(0);
});

test('people graph keeps the list tab and legacy sort links while opening the graph by default', async ({
  page,
  api,
  data,
}) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  data.addPeople(factory.person({ name: 'Ari' }));
  await page.route('**/api/fork/browse-preferences/people-graph?*', (route) => route.fulfill({ json: {} }));
  const tab = (key: string) => page.getByRole('link', { name: 'people_graph.' + key, exact: true });
  await page.goto(Route.people());
  await expect(tab('tab')).toHaveAttribute('aria-current', 'page');
  const toggle = page.getByRole('switch', { name: 'hide_people_names' });
  await page.setViewportSize({ width: 360, height: 760 });
  await expect(toggle).toBeInViewport();
  await toggle.click();
  await tab('list').click();
  await expect(toggle).toBeChecked();
  await toggle.click();
  await page.setViewportSize({ width: 1280, height: 720 });
  await expect(tab('list')).toHaveAttribute('aria-current', 'page');
  const order = page.getByRole('combobox', { name: 'people', exact: true });
  await expect(order).toHaveValue('custom');
  const previousViewport = page.viewportSize();
  await page.setViewportSize({ width: 360, height: 760 });
  await expect(tab('tab')).toBeInViewport();
  await expect(tab('list')).toBeInViewport();
  await page.setViewportSize({ width: 1440, height: 900 });
  await expect(tab('list')).toBeInViewport();
  if (previousViewport) await page.setViewportSize(previousViewport);
  await expect(page.locator('[data-order-id]')).toHaveCount(1);
  await page.reload();
  await expect(tab('list')).toHaveAttribute('aria-current', 'page');
  await page.goto(Route.people() + '?peopleSort=custom');
  await tab('tab').click();
  await expect(tab('tab')).toHaveAttribute('aria-current', 'page');
  await tab('list').click();
  await expect(page).toHaveURL(Route.people() + '?peopleSort=custom');
  await page.getByRole('combobox', { name: 'people', exact: true }).selectOption('recent');
  await expect(page).toHaveURL(Route.people() + '?peopleSort=recent');
  await tab('tab').click();
  await tab('list').click();
  await expect(order).toHaveValue('recent');
  await expect(page.locator('[data-order-id]')).toHaveCount(1);
});

test('people graph keeps edit, ignore and hide scoped to the right-clicked portrait', async ({ page, api, data }) => {
  const [me, a, b] = ['Self', 'Alpha', 'Beta'].map((name) => factory.person({ name, otherPeople: [] }));
  data.addPeople([me, a, b]);
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    updatePerson: ({ params, body }) => ({ json: { ...(params.id === a.id ? a : b), ...body } }),
  });
  await page.route('**/api/fork/browse-preferences/people-graph?*', (route) =>
    route.fulfill({ json: { self: me.id } }),
  );
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => route.fulfill({ json: {} }));
  await page.route('**/api/fork/people/graph', (route) =>
    route.fulfill({
      json: [a, b].map((p) => ({ from: me.id, to: p.id, count: 5, events: 5, kind: 'together', photo: me.id })),
    }),
  );
  const ignored: Record<string, string>[] = [];
  await page.route('**/api/fork/browse-preferences/people-ignored?*', (route) => {
    if (route.request().method() === 'PATCH') {
      ignored.push(route.request().postDataJSON());
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: {} });
  });
  await page.goto(Route.peopleGraph());
  const node = (id: string) => page.locator('[data-node="' + id + '"]');
  const row = (id: string) => page.locator('[data-person="' + id + '"]');
  const menu = page.getByRole('menu', { name: 'show_person_options' });
  const item = (name: string) => menu.getByRole('menuitem', { name, exact: true });
  await node(a.id).click({ button: 'right' });
  await expect(menu.getByRole('menuitem')).toHaveCount(5);
  await item('edit_person').click();
  const field = page.getByRole('textbox', { name: 'name', exact: true });
  await expect(field).toHaveValue('Alpha');
  await field.fill('Renamed');
  await page.getByRole('button', { name: 'submit', exact: true }).click();
  await expect(node(a.id)).toHaveAttribute('title', 'Renamed');
  await page.locator('.controls button[aria-expanded]').click();
  await expect(row(a.id)).toContainText('Renamed');
  await page.locator('.controls button[aria-expanded]').click();
  expect(api.updatePerson).toHaveBeenCalledWith({ params: { id: a.id }, body: { name: 'Renamed', birthDate: null } });
  await expect(page.getByRole('button', { name: 'people_graph.pick', exact: true })).toHaveCount(0);
  await page.route('**/api/search/metadata*', (route) => route.fulfill({ json: { assets: { items: [], total: 0 } } }));
  await node(a.id).click();
  await page.locator('[data-picked]').click({ button: 'right' });
  await item('ignore_people').click();
  await expect(node(a.id)).toHaveCount(0);
  await expect(page.locator('[data-picked]')).toHaveCount(0);
  await page.locator('.controls button[aria-expanded]').click();
  await expect(row(a.id)).toHaveCount(0);
  expect(ignored).toEqual([{ [a.id]: 'true' }]);
  expect(api.updatePerson.calls).toHaveLength(1);
  await row(b.id).click({ button: 'right' });
  await item('hide_person').click();
  await expect(node(b.id)).toHaveCount(0);
  await expect(row(b.id)).toHaveCount(0);
  await expect(page.locator('[data-edge]')).toHaveCount(0);
  await expect(node(me.id)).toBeVisible();
  expect(api.updatePerson).toHaveBeenCalledWith({ params: { id: b.id }, body: { isHidden: true } });
});

test('people graph keeps the clicked merge target and returns after cancellation or confirmation', async ({
  page,
  api,
  data,
  app,
}) => {
  const [me, a, b] = ['Self', 'Alpha', 'Beta'].map((name) => factory.person({ name }));
  data.addPeople([me, a, b]);
  let merged = false;
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    getPerson: ({ params }) => ({ json: params.id === a.id ? a : b }),
    getPersonStatistics: () => ({ json: { assets: 0 } }),
    mergePeople: () => {
      merged = true;
      return { json: [a, b].map((p) => ({ id: p.id, success: true })) };
    },
  });
  await page.route('**/api/people?*', (route) => {
    const people = merged ? [me, a] : [me, a, b];
    return route.fulfill({ json: { people, total: people.length, hidden: 0, hasNextPage: false } });
  });
  await page.route('**/api/fork/browse-preferences/people-graph?*', (route) =>
    route.fulfill({ json: { self: me.id } }),
  );
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => route.fulfill({ json: {} }));
  await page.route('**/api/fork/people/graph', (route) =>
    route.fulfill({
      json: [a, b].map((p) => ({ from: me.id, to: p.id, count: 5, events: 5, kind: 'together', photo: me.id })),
    }),
  );
  const graph = Route.peopleGraph() + '?ratings=all';
  await page.goto(graph);
  const start = async (selector: string) => {
    await page.locator(selector).click({ button: 'right' });
    await page.getByRole('menuitem', { name: 'merge_people', exact: true }).click();
    await expect(page).toHaveURL(Route.viewPerson(a, { previousRoute: graph, action: 'merge' }));
    const candidates = page.locator('#merge-face-selector button[aria-pressed]');
    await expect(candidates).toHaveCount(2);
    await expect(candidates.filter({ hasText: 'Alpha' })).toHaveCount(0);
    await candidates.filter({ hasText: 'Beta' }).click();
  };
  await start('[data-node="' + a.id + '"]');
  await page.getByTestId('control-bar').getByRole('button', { name: 'close', exact: true }).click();
  await expect(page).toHaveURL(graph);
  expect(api.mergePeople).not.toHaveBeenCalled();
  await page.locator('.controls button[aria-expanded]').click();
  await start('[data-person="' + a.id + '"]');
  await page.getByRole('button', { name: 'merge', exact: true }).click();
  await expect(app.dialog).toBeVisible();
  expect(api.mergePeople).not.toHaveBeenCalled();
  await app.dialog.getByRole('button', { name: 'confirm', exact: true }).click();
  await expect(page).toHaveURL(graph);
  await expect(page.locator('[data-node="' + a.id + '"]')).toBeVisible();
  await expect(page.locator('[data-node="' + b.id + '"]')).toHaveCount(0);
  expect(api.mergePeople).toHaveBeenCalledWith({ body: { ids: [a.id, b.id] } });
});

test('people graph keeps portrait headings in sync with custom list groups', async ({ page, api, data }) => {
  const persons = ['Self', 'Alpha', 'Beta'].map((name) => factory.person({ name }));
  const [me, a, b] = persons;
  data.addPeople(persons);
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const headings: Record<string, string> = { [b.id]: 'Family', headingOrder: '["Family"]' };
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => {
    if (route.request().method() === 'PATCH') {
      Object.assign(headings, route.request().postDataJSON());
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: headings });
  });
  await page.route('**/api/fork/browse-preferences/people-graph?*', (route) =>
    route.fulfill({ json: { self: me.id } }),
  );
  await page.route('**/api/fork/people/graph', (route) =>
    route.fulfill({
      json: [a, b].map((p) => ({ from: me.id, to: p.id, count: 5, events: 5, kind: 'together', photo: me.id })),
    }),
  );
  await page.goto(Route.peopleGraph());
  const open = async () => {
    await page.locator('[data-node="' + a.id + '"]').click({ button: 'right' });
    await page.getByRole('menuitem', { name: 'people_heading_set' }).click();
  };
  const input = page.getByPlaceholder('people_heading_placeholder');
  const save = page.getByRole('button', { name: 'save', exact: true });
  await open();
  await page.getByRole('button', { name: 'Family', exact: true }).click();
  await save.click();
  await expect(input).toBeHidden();
  expect(headings[a.id]).toBe('Family');
  await open();
  await expect(input).toHaveValue('Family');
  await page.getByRole('button', { name: 'people_heading_clear' }).click();
  await expect(input).toBeHidden();
  expect(headings[a.id]).toBe('');
  await open();
  await input.fill('Friends');
  await save.click();
  await expect(input).toBeHidden();
  expect(headings).toEqual({ [b.id]: 'Family', [a.id]: 'Friends', headingOrder: '["Family"]' });
  await page.goto(Route.people() + '?peopleSort=custom');
  await expect(page.locator('h3')).toHaveText(['Family', 'Friends', 'ungrouped']);
});

test('people graph keeps both legs of shared connections beyond the first ring and respects manual rejection', async ({
  page,
  api,
  data,
}) => {
  const people = ['Self', 'A', 'B', 'Shared', 'Rejected', 'Weak'].map((name) => factory.person({ name }));
  data.addPeople(people);
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const [me, a, b, c, d, e] = people.map((p) => p.id);
  const rejected = [a, d].sort().join(':');
  const writes: Record<string, string>[] = [];
  const relations: Record<string, string> = { self: me, [rejected]: 'rejected' };
  await page.route('**/api/fork/browse-preferences/people-graph?*', (r) => {
    if (r.request().method() === 'PATCH') {
      const patch = r.request().postDataJSON();
      writes.push(patch);
      Object.assign(relations, patch);
      return r.fulfill({ status: 204 });
    }
    return r.fulfill({ json: relations });
  });
  await page.route('**/api/fork/browse-preferences/people-headings?*', (r) => r.fulfill({ json: {} }));
  await page.route('**/api/fork/people/graph', (r) =>
    r.fulfill({
      json: [
        [a, b],
        [me, d],
        [me, a],
        [me, b],
        [a, c],
        [b, c],
        [a, d],
        [b, d],
        [a, e],
        [b, e],
      ].map(([from, to]) => ({ from, to, kind: to === e ? 'time' : 'together', count: 4, events: 4, photo: me })),
    }),
  );
  await page.route('**/api/search/metadata*', (r) => r.fulfill({ json: { assets: { items: [], total: 0 } } }));
  await page.goto(Route.peopleGraph());
  const node = (id: string) => page.locator('[data-node="' + id + '"]');
  await expect(node(a)).toBeVisible();
  await expect(node(c)).toHaveCount(0);
  await node(a).click();
  await node(b).click();
  await expect(page.locator('[data-picked]')).toHaveCount(2);
  await expect(node(c)).toHaveClass(/shared/);
  const ab = [a, b].sort().join(':');
  const row = (key: string) => page.locator('[data-connection="' + key + '"]');
  const direct = page.locator('line[data-direct]');
  await expect(direct).toHaveAttribute('aria-pressed', 'false');
  // 两人分居圆心两侧，连线正中会被“我”的头像挡住，点击靠近端点的一段。
  const point = await direct.evaluate((el: SVGLineElement) => {
    const p = el.getPointAtLength(el.getTotalLength() * 0.2).matrixTransform(el.getScreenCTM()!);
    return { x: p.x, y: p.y };
  });
  await page.mouse.click(point.x, point.y);
  await expect(direct).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('[data-edge="' + ab + '"]')).not.toHaveAttribute('stroke-dasharray', /.+/);
  await expect(page.locator('[data-picked]')).toHaveCount(2);
  expect(writes).toEqual([{ [ab]: 'confirmed' }]);
  await expect(row(ab)).toContainText('people_graph.confirmed');
  await direct.press('Enter');
  await expect(direct).toHaveAttribute('aria-pressed', 'false');
  await expect(row(ab)).toContainText('people_graph.connect');
  await expect(page.locator('[data-edge][data-shared]')).toHaveCount(4);
  await expect(node(d)).toHaveCSS('filter', 'blur(2px)');
  await expect(node(c)).toHaveCSS('filter', 'none');
  await expect(node(a)).toHaveCSS('filter', 'none');
  await node(d).click();
  await expect(page.locator('[data-picked]')).toHaveCount(2);
  await expect(page.getByText(/people_graph.choose_both/)).toBeVisible();
  await expect(node(e)).toHaveCount(0);
  await page.locator('input[type=range]').press('Home');
  await expect(node(e)).toHaveClass(/shared/);
  await expect(page.locator('[data-edge][data-shared]')).toHaveCount(6);
  await page.route('**/api/fork/people/graph?*', (r) =>
    r.fulfill({
      json: {
        items: [{ photo: e, other: new URL(r.request().url()).searchParams.get('from'), at: 123, gapSeconds: 42 }],
        pages: 1,
      },
    }),
  );
  await node(e).click();
  await expect(page.locator('aside .leg .tile')).toHaveCount(2);
  await expect(page.locator('aside .leg .tile img')).toHaveCount(4);
  const ae = [a, e].sort().join(':');
  const be = [b, e].sort().join(':');
  await expect(row(ab)).toHaveCount(0);
  await page.getByText('people_graph.confirm_both').click();
  const solid = page.locator('[data-shared]:not([stroke-dasharray])');
  await expect(solid).toHaveCount(2);
  expect(writes.at(-1)).toEqual({ [ae]: 'confirmed', [be]: 'confirmed' });
  await row(ae).getByText('undo').click();
  await expect(solid).toHaveCount(1);
  await expect(row(be)).toContainText('people_graph.confirmed');
  await row(ae).getByText('people_graph.connect').click();
  await expect(solid).toHaveCount(2);
  await expect(page.locator('[data-edge][data-shared]')).toHaveCount(2);
  await page.locator('aside .empty button').click();
  await node(a).click();
  await expect(page.locator('[data-picked]')).toHaveCount(1);
  await expect(page.locator('.node.soft')).toHaveCount(0);
  await expect(node(b)).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('[data-edge][data-shared]')).toHaveCount(0);
  await node(b).click();
  await expect(page.locator('.workspace > aside')).toHaveCount(0);
});

test('people graph names the selected person inline without leaving the graph', async ({ page, api, data }) => {
  const me = factory.person({ name: 'Self' });
  const person = factory.person({ name: '' });
  data.addPeople([me, person]);
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    updatePerson: ({ body }) => ({ json: { ...person, ...body } }),
  });
  await page.route('**/api/fork/browse-preferences/people-graph?*', (r) => r.fulfill({ json: { self: me.id } }));
  await page.route('**/api/fork/browse-preferences/people-headings?*', (r) => r.fulfill({ json: {} }));
  await page.route('**/api/fork/people/graph', (r) =>
    r.fulfill({
      json: [{ from: me.id, to: person.id, count: 7, events: 5, kind: 'together', photo: me.id }],
    }),
  );
  await page.route('**/api/search/metadata*', (r) => r.fulfill({ json: { assets: { items: [], total: 0 } } }));
  await page.goto(Route.peopleGraph());
  const node = page.locator('[data-node="' + person.id + '"]');
  await node.click();
  const profile = page.locator('aside .profile');
  const input = profile.getByRole('textbox');
  await profile.getByText('add_a_name').click();
  await expect(input).toBeFocused();
  await input.fill(' ');
  await expect(profile.getByText('save')).toBeDisabled();
  await input.fill('  小林  ');
  await input.press('Enter');
  await expect(profile.getByRole('link')).toContainText('小林');
  await expect(node).toHaveAttribute('title', '小林');
  await expect(page.locator('[data-picked]')).toContainText('小林');
  expect(api.updatePerson).toHaveBeenCalledWith({ params: { id: person.id }, body: { name: '小林' } });
  await profile.getByText('edit_name').click();
  await expect(input).toHaveValue('小林');
  await input.fill('取消');
  await input.press('Escape');
  await expect(profile.getByRole('link')).toContainText('小林');
  expect(api.updatePerson.calls).toHaveLength(1);
});

test('hidden graph names also hide short IDs on portraits and in the sidebar', async ({ page, api, data }) => {
  const [me, named, unnamed] = ['Self', 'HiddenName', ''].map((name) => factory.person({ name }));
  data.addPeople([me, named, unnamed]);
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.route('**/api/fork/browse-preferences/people-graph?*', (r) => r.fulfill({ json: { self: me.id } }));
  await page.route('**/api/fork/browse-preferences/people-headings?*', (r) => r.fulfill({ json: {} }));
  await page.route('**/api/fork/people/graph', (r) =>
    r.fulfill({
      json: [named, unnamed].map((p) => ({
        from: me.id,
        to: p.id,
        count: 7,
        events: 5,
        kind: 'together',
        photo: me.id,
      })),
    }),
  );
  await page.route('**/api/search/metadata*', (r) => r.fulfill({ json: { assets: { items: [], total: 0 } } }));
  await page.goto(Route.peopleGraph());
  const node = (id: string) => page.locator('[data-node="' + id + '"]');
  await expect(node(named.id)).toContainText(named.name);
  await expect(node(unnamed.id)).toContainText('#' + unnamed.id.slice(0, 6));
  const toggle = page.getByRole('switch', { name: 'hide_people_names' });
  await node(named.id).click();
  await page.getByRole('button', { name: 'edit_name' }).click();
  const editor = page.getByRole('textbox', { name: 'edit_name' });
  await expect(editor).toHaveValue(named.name);
  await toggle.click();
  await expect(editor).toHaveCount(0);
  await expect(node(named.id)).not.toContainText(named.name);
  await expect(page.locator('aside .profile a')).toContainText('view_details');
  await page.reload();
  await expect(toggle).toBeChecked();
  for (const person of [named, unnamed]) {
    await expect(node(person.id)).toHaveAccessibleName('select_people');
    await expect(node(person.id)).not.toHaveAttribute('title');
    await expect(node(person.id).locator('span')).toHaveCount(0);
  }
  await node(named.id).click();
  await expect(page.locator('aside .profile a')).toContainText('view_details');
  await expect(page.locator('[data-picked] img')).toBeVisible();
  await page.locator('.controls button[aria-expanded]').click();
  await expect(page.locator('[data-person="' + named.id + '"]')).toBeVisible();
  await expect(page.locator('body')).not.toContainText(/HiddenName|#[0-9a-f]{6}/i);
  await toggle.click();
  await expect(node(named.id)).toContainText(named.name);
  await expect(page.locator('aside .profile a')).toContainText(named.name);
  await expect(node(unnamed.id)).toContainText('#' + unnamed.id.slice(0, 6));
  await page.reload();
  await expect(toggle).not.toBeChecked();
  await expect(node(named.id)).toContainText(named.name);
});
