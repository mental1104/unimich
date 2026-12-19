import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AssetTypeEnum } from '@immich/sdk';

test.afterEach(async ({ page }) => {
  // 同一工作进程复用页面，避免人物列表的模拟响应污染下一个用例。
  await page.unrouteAll({ behavior: 'wait' });
});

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
  await page.goto(Route.people() + '?peopleSort=custom');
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

test('the person timeline exclusion covers photos and videos and can be restored', async ({ page, api, data }) => {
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
    await page.goto(Route.people() + '?peopleSort=custom');
    await page.locator('[data-order-id] a').first().click({ button: 'right' });
    await page.getByRole('menuitem', { name, exact: true }).click();
  };
  await change('exclude_person_timeline');
  await expect.poll(() => values[person.id]).toBe('true');
  await page.goto(Route.photos());
  const rules = [{ filter: { personIds: { any: [person.id] } } }];
  await expect.poll(() => scopes[0]).toMatchObject({ rules });
  await expect.poll(() => (scopes[0] as { rules: unknown[] }).rules).toEqual(rules);
  await page.goto(Route.videos());
  await expect.poll(() => scopes.at(-1)).toMatchObject({ rules });
  await expect.poll(() => scopes.length).toBeGreaterThan(1);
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

test('person media filter constrains the grid and shuffle and survives reload', async ({ page, api, data, app }) => {
  const person = factory.person({ name: 'Ari' });
  const photo = factory.asset({ ownerId: data.user.id });
  const video = factory.asset({ ownerId: data.user.id, type: AssetTypeEnum.Video });
  data.addPeople(person).addAssets([photo, video]);
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    getPerson: () => ({ json: person }),
    getPersonStatistics: () => ({ json: { assets: 2 } }),
  });
  await page.goto(Route.viewPerson(person));
  const media = page.getByRole('combobox', { name: 'media_type' });
  await expect(media).toHaveValue('all');
  await expect(app.timeline.thumbnail(photo)).toBeVisible();
  await expect(app.timeline.thumbnail(video)).toBeVisible();
  await media.selectOption('photo');
  await expect(app.timeline.thumbnail(video)).toHaveCount(0);
  await expect(app.timeline.thumbnail(photo)).toBeVisible();
  await media.selectOption('video');
  await expect(app.timeline.thumbnail(video)).toBeVisible();
  await expect(app.timeline.thumbnail(photo)).toHaveCount(0);
  await page.reload();
  await expect(media).toHaveValue('video');
  await expect(app.timeline.thumbnail(video)).toBeVisible();
  expect(api.getTimeBuckets.calls.at(-1)?.params).toMatchObject({ personId: person.id, assetType: 'VIDEO' });
  const requests: URLSearchParams[] = [];
  await page.route('**/api/fork/timeline/bucket?*', (r) => {
    requests.push(new URL(r.request().url()).searchParams);
    return r.fulfill({ json: { id: [] } });
  });
  await page.getByRole('combobox', { name: 'display_order' }).selectOption('random');
  await expect.poll(() => requests.at(-1)?.get('assetType')).toBe('VIDEO');
  expect(requests.at(-1)?.get('personId')).toBe(person.id);
  await media.selectOption('all');
  await expect.poll(() => requests.at(-1)?.get('assetType')).toBeNull();
});

test('merge follows the main list across pages even when the API returns a different order', async ({
  page,
  api,
  data,
}) => {
  const [person, a, b, c] = ['Current', 'Alpha', 'Beta', 'Charlie'].map((name) => factory.person({ name }));
  data.addPeople([person, a, b, c]);
  api.on({
    getClusterGroupUsers: () => ({ json: [] }),
    getForkLocalizedNames: () => ({ json: [] }),
    getPerson: () => ({ json: person }),
    getPersonStatistics: () => ({ json: { assets: 0 } }),
  });
  await page.route('**/api/fork/browse-preferences/people?*', (r) =>
    r.fulfill({ json: { order: [b.id, person.id, a.id].join(',') } }),
  );
  await page.route('**/api/people?*', (r) => {
    const second = new URL(r.request().url()).searchParams.get('page') === '2';
    return r.fulfill({ json: { people: second ? [c] : [person, a, b], hasNextPage: !second, total: 4, hidden: 0 } });
  });
  await page.goto(Route.people() + '?peopleSort=custom');
  const cards = page.locator('[data-order-id]');
  await expect(cards).toHaveCount(4);
  expect(await cards.evaluateAll((nodes) => nodes.map((node) => (node as HTMLElement).dataset.orderId))).toEqual([
    b.id,
    person.id,
    a.id,
    c.id,
  ]);
  const width = (await cards.first().boundingBox())!.width;
  await cards.nth(1).locator('a').click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'merge_people', exact: true }).click();
  const candidates = page.locator('#merge-face-selector button[aria-pressed]');
  await expect(candidates).toContainText(['Beta', 'Alpha', 'Charlie']);
  await candidates.first().click();
  await expect(candidates).toHaveCount(3);
  await expect(candidates.first()).toHaveAttribute('aria-pressed', 'true');
  expect((await candidates.first().boundingBox())!.width).toBe(width);
  expect(api.mergePeople).not.toHaveBeenCalled();
});

test('merge candidates share directory grouping, retain selection and exclude the current person', async ({
  page,
  api,
  data,
}) => {
  const person = factory.person({ name: 'Current' });
  const a = factory.person({ name: 'Alpha' });
  const b = factory.person({ name: 'Beta' });
  const c = factory.person({ name: 'Gamma' });
  const d = factory.person({ name: 'Delta' });
  data.addPeople([person, a, b, c, d]);
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    getPerson: () => ({ json: person }),
    getPersonStatistics: () => ({ json: { assets: 0 } }),
  });
  await page.route('**/api/fork/browse-preferences/people?*', (r) =>
    r.fulfill({ json: { order: [b.id, a.id].join(',') } }),
  );
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) =>
    route.fulfill({
      json: {
        [person.id]: 'Solo',
        [a.id]: 'Family',
        [b.id]: 'Family',
        [c.id]: 'Friends',
        headingOrder: JSON.stringify(['Solo', 'Friends', 'Family']),
      },
    }),
  );
  await page.route('**/api/people?*', (r) => {
    const url = new URL(r.request().url());
    const mode = r.request().headers()['x-unimich-people-order'];
    const similar = url.searchParams.get('closestPersonId') === person.id;
    const people = similar
      ? [person, d, c, b, a]
      : mode === 'grouped'
        ? [person, a, b, c, d]
        : mode === 'recent'
          ? [person, a, c, d, b]
          : [];
    const results = url.searchParams.get('name') === 'Beta' ? [person, b] : people;
    return r.fulfill({ json: { people: results, hasNextPage: false, total: results.length, hidden: 0 } });
  });
  await page.goto(Route.viewPerson(person) + '?action=merge');
  const list = page.locator('#merge-face-selector');
  const candidates = list.locator('button[aria-pressed]');
  const sort = list.getByRole('combobox');
  await expect(sort).toHaveValue('custom');
  await sort.selectOption('recent');
  await expect(sort).toHaveValue('recent');
  await expect(candidates).toHaveText(['Alpha', 'Gamma', 'Delta', 'Beta']);
  await candidates.first().click();
  await sort.selectOption('custom');
  await expect(list.locator('h3')).toHaveText(['Friends', 'Family', 'ungrouped']);
  await expect(candidates).toHaveText(['Gamma', 'Beta', 'Alpha', 'Delta']);
  await expect(candidates.nth(2)).toHaveAttribute('aria-pressed', 'true');
  await candidates.nth(2).click();
  await expect(candidates.nth(2)).toHaveAttribute('aria-pressed', 'false');
  await list.getByPlaceholder('search_people').fill('Beta');
  await expect(candidates).toHaveText(['Beta']);
  await expect(list.locator('h3')).toHaveText(['Family']);
  await list.getByPlaceholder('search_people').clear();
  await sort.selectOption('similar');
  await expect(candidates).toHaveText(['Delta', 'Gamma', 'Beta', 'Alpha']);
  await expect(list.locator('h3')).toHaveCount(0);
  await page.goto(Route.viewPerson(person, { action: 'merge', previousRoute: Route.people() + '?peopleSort=custom' }));
  await page.reload();
  await expect(sort).toHaveValue('custom');
  await expect(candidates).toHaveText(['Gamma', 'Beta', 'Alpha', 'Delta']);
  expect(api.mergePeople).not.toHaveBeenCalled();
});

test('person photos stay visible in date and random order when their album is excluded from the timeline', async ({
  page,
  api,
  data,
  app,
}) => {
  const person = factory.person({ name: 'Ari' });
  const photo = factory.asset({ ownerId: data.user.id });
  const album = factory.album();
  data.addPeople(person).addAssets(photo).addAlbums(album).addToAlbum(album.id, [photo]);
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    getPerson: () => ({ json: person }),
    getPersonStatistics: () => ({ json: { assets: 1 } }),
  });
  await page.route('**/api/fork/album-categories', (r) =>
    r.fulfill({ json: { categories: [], groups: [], timelineExclusions: [album.id] } }),
  );
  await page.route('**/api/fork/timeline/buckets?*', (r) => r.fulfill({ json: [] }));
  let shuffled = false;
  await page.route('**/api/fork/timeline/bucket?*', (r) => {
    const body = r.request().postDataJSON();
    shuffled = !!body.forkShuffle;
    return r.fulfill({ json: body.albumIds?.includes(album.id) ? { id: [] } : data.timeBucket(photo.fileCreatedAt) });
  });
  await page.goto(Route.viewPerson(person));
  await expect(app.timeline.thumbnail(photo)).toBeVisible();
  await page.getByRole('combobox', { name: 'display_order' }).selectOption('random');
  await expect.poll(() => shuffled).toBe(true);
  await expect(app.timeline.thumbnail(photo)).toBeVisible();
});

test('moving a person first from a direct link preserves saved order and allows another drag', async ({
  page,
  api,
  data,
}) => {
  const people = ['A', 'B', 'C'].map((name) => factory.person({ name }));
  const [a, b, c] = people;
  data.addPeople(people);
  api.on({
    getClusterGroupUsers: () => ({ json: [] }),
    getForkLocalizedNames: () => ({ json: [] }),
    getPerson: () => ({ json: b }),
    getPersonStatistics: () => ({ json: { assets: 0 } }),
  });
  let order = [c.id, b.id, a.id].join(',');
  await page.route('**/api/people?*', (route) =>
    route.fulfill({ json: { people, total: people.length, hidden: 0, hasNextPage: false } }),
  );
  const writes: string[] = [];
  await page.route('**/api/fork/browse-preferences/people?*', (route) => {
    if (route.request().method() === 'PATCH') {
      order = route.request().postDataJSON().order;
      writes.push(order);
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: { order } });
  });
  await page.goto(Route.viewPerson(b));
  const move = page.getByRole('button', { name: 'move_person_first' });
  await move.click();
  await expect(page.getByText('person_moved_first', { exact: true })).toBeVisible();
  await move.click();
  await expect(move).toBeEnabled();
  expect(writes).toEqual([[b.id, c.id, a.id].join(',')]);
  await page.evaluate(() => localStorage.removeItem('people-custom-orders'));
  await page.goto(Route.people() + '?peopleSort=custom');
  const cards = page.locator('[data-order-id]');
  await expect(cards.first()).toHaveAttribute('data-order-id', b.id);
  await cards.first().dragTo(cards.last());
  await expect.poll(() => order).toEqual([c.id, a.id, b.id].join(','));
  expect(api.updatePerson).not.toHaveBeenCalled();
});

test('custom is the list default and headings survive switching, editing and clearing', async ({ page, api, data }) => {
  const people = ['Ari', 'Bo', 'Cal'].map((name) => factory.person({ name }));
  data.addPeople(people);
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const headings: Record<string, string> = {};
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => {
    if (route.request().method() === 'PATCH') {
      Object.assign(headings, route.request().postDataJSON());
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: headings });
  });
  const modes: string[] = [];
  await page.route('**/api/people?*', (route) => {
    modes.push(route.request().headers()['x-unimich-people-order']);
    return route.fulfill({ json: { people, total: 3, hidden: 0, hasNextPage: false } });
  });
  await page.goto(Route.people() + '?view=list');
  const sort = page.getByRole('combobox', { name: 'people', exact: true });
  const cards = page.locator('[data-order-id]');
  const set = page.getByRole('button', { name: 'people_heading_set' });
  await expect(sort).toHaveValue('custom');
  await sort.selectOption('recent');
  await expect(cards.first()).toHaveAttribute('draggable', 'false');
  await expect(set).toHaveCount(0);
  await sort.selectOption('custom');
  await page.getByRole('button', { name: 'select_people' }).click();
  await cards.first().locator('button[aria-pressed]').click();
  await cards.last().locator('button[aria-pressed]').click();
  await set.click();
  const input = page.getByPlaceholder('people_heading_placeholder');
  const save = page.getByRole('button', { name: 'save', exact: true });
  await input.fill('Family');
  await save.click();
  const heading = page.locator('h3');
  await expect(heading).toHaveText(['Family', 'ungrouped']);
  await expect(cards.last()).toHaveAttribute('data-order-id', people[1].id);
  await expect(cards.nth(1)).toHaveAttribute('data-order-id', people[2].id);
  await sort.selectOption('recent');
  await expect(heading).toHaveCount(0);
  await expect(cards.first()).toHaveAttribute('data-order-id', people[0].id);
  await sort.selectOption('custom');
  await expect(heading).toHaveText(['Family', 'ungrouped']);
  expect(modes).toEqual(['grouped', 'recent', 'grouped', 'recent', 'grouped']);
  const edit = page.getByRole('button', { name: 'people_heading_edit' });
  await edit.click();
  await input.fill('Friends');
  await save.click();
  await expect(heading).toHaveText(['Friends', 'ungrouped']);
  await edit.click();
  await page.getByRole('button', { name: 'people_heading_clear' }).click();
  await expect(heading).toHaveCount(0);
  expect(headings).toEqual({ [people[0].id]: '', [people[2].id]: '' });
  expect(api.updatePerson).not.toHaveBeenCalled();
});
test('clearing a heading reloads the boundary and leaves no missing people', async ({ page, api, data }) => {
  const people = Array.from({ length: 85 }, (_, i) => factory.person({ name: 'X' + i }));
  data.addPeople(people);
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  let grouped = true;
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => {
    if (route.request().method() === 'PATCH') {
      grouped = false;
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: grouped ? { [people[84].id]: 'Family' } : {} });
  });
  await page.route('**/api/people?*', (route) => {
    const p = Number(new URL(route.request().url()).searchParams.get('page') ?? 1);
    const list = grouped ? [people[84], ...people.slice(0, 84)] : people;
    return route.fulfill({
      json: { people: list.slice((p - 1) * 60, p * 60), hasNextPage: p === 1, total: 85, hidden: 0 },
    });
  });
  await page.goto(Route.people() + '?peopleSort=custom');
  const cards = page.locator('[data-order-id]');
  await expect(cards.first()).toHaveAttribute('data-order-id', people[84].id);
  await expect(page.locator('h3')).toHaveText(['Family', 'ungrouped']);
  await page.getByRole('button', { name: 'people_heading_edit' }).click();
  await page.getByRole('button', { name: 'people_heading_clear' }).click();
  await expect(page.locator('h3')).toHaveCount(0);
  await cards.last().scrollIntoViewIfNeeded();
  await expect(cards).toHaveCount(85);
  expect(await cards.evaluateAll((nodes) => nodes.map((n) => (n as HTMLElement).dataset.orderId))).toEqual(
    people.map((p) => p.id),
  );
});

test('reorders whole headings by pointer and keyboard without moving ungrouped or changing members', async ({
  page,
  api,
  data,
}) => {
  const people = ['A', 'B', 'C', 'D'].map((name) => factory.person({ name }));
  const [a, b, c, d] = people;
  data.addPeople(people);
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const headings: Record<string, string> = {
    [a.id]: 'North',
    [b.id]: 'South',
    [c.id]: 'North',
    [crypto.randomUUID()]: 'Hidden',
    headingOrder: JSON.stringify(['North', 'Hidden', 'South']),
  };
  const writes: Record<string, string>[] = [];
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => {
    if (route.request().method() === 'PATCH') {
      const patch = route.request().postDataJSON();
      writes.push(patch);
      Object.assign(headings, patch);
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: headings });
  });
  await page.route('**/api/people?*', (route) =>
    route.fulfill({ json: { people, total: 4, hidden: 0, hasNextPage: false } }),
  );
  await page.goto(Route.people() + '?peopleSort=custom');
  const handles = page.locator('[data-heading-handle]');
  const cards = () =>
    page.locator('[data-order-id]').evaluateAll((nodes) => nodes.map((n) => (n as HTMLElement).dataset.orderId));
  await expect(handles).toHaveText(['North', 'South']);
  await handles.first().dragTo(handles.last());
  await expect(handles).toHaveText(['South', 'North']);
  await expect.poll(cards).toEqual([b.id, a.id, c.id, d.id]);
  expect(writes).toEqual([{ headingOrder: JSON.stringify(['South', 'Hidden', 'North']) }]);
  await page.reload();
  await expect(handles).toHaveText(['South', 'North']);
  await handles.last().dragTo(handles.first());
  await expect(handles).toHaveText(['North', 'South']);
  await handles.first().press('Alt+ArrowDown');
  await expect(handles).toHaveText(['South', 'North']);
  await handles.last().press('Alt+ArrowUp');
  await expect(handles).toHaveText(['North', 'South']);
  await expect.poll(cards).toEqual([a.id, c.id, b.id, d.id]);
  await page.getByRole('button', { name: 'people_heading_edit' }).first().click();
  await page.getByPlaceholder('people_heading_placeholder').fill('Family');
  await page.getByRole('button', { name: 'save', exact: true }).click();
  await expect(handles).toHaveText(['Family', 'South']);
  expect(JSON.parse(headings.headingOrder)).toEqual(['Family', 'Hidden', 'South']);
  await page.getByRole('button', { name: 'select_people' }).click();
  await expect(handles).toHaveCount(0);
});

test('moving a portrait between headings, onto another portrait and back to ungrouped survives reload', async ({
  page,
  api,
  data,
}) => {
  const people = ['A', 'B', 'C', 'D'].map((name) => factory.person({ name }));
  const [a, b, c, d] = people;
  data.addPeople(people);
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const headings: Record<string, string> = { [a.id]: 'First', [b.id]: 'Second', [c.id]: 'First' };
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => {
    if (route.request().method() === 'PATCH') {
      Object.assign(headings, route.request().postDataJSON());
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: headings });
  });
  await page.route('**/api/people?*', (route) =>
    route.fulfill({ json: { people, total: 4, hidden: 0, hasNextPage: false } }),
  );
  await page.goto(Route.people() + '?peopleSort=custom');
  const card = (id: string) => page.locator('[data-order-id="' + id + '"]');
  const group = (name: string) => page.locator('[data-order-target="group:' + name + '"]');
  await card(a.id).dragTo(card(b.id));
  await expect(group('Second').locator('[data-order-id]')).toHaveCount(2);
  await card(c.id).dragTo(page.getByRole('heading', { name: 'Second' }));
  await expect(group('First')).toHaveCount(0);
  await page.reload();
  await expect(group('Second').locator('[data-order-id]')).toHaveCount(3);
  await card(c.id).dragTo(page.getByRole('heading', { name: 'ungrouped' }));
  await expect(group('').locator('[data-order-id]')).toHaveCount(2);
  await card(c.id).dragTo(card(b.id));
  await card(d.id).dragTo(card(a.id));
  await expect(group('Second').locator('[data-order-id]')).toHaveCount(4);
  await expect(group('')).toBeHidden();
  // 空的未分组区在开始拖动后才出现，先移动指针触发浏览器的 dragstart。
  await card(d.id).hover();
  await page.mouse.down();
  const box = (await card(d.id).boundingBox())!;
  await page.mouse.move(box.x + 20, box.y + 20, { steps: 5 });
  await expect(group('')).toBeVisible();
  const drop = (await group('').boundingBox())!;
  await page.mouse.move(drop.x + 20, drop.y + 15, { steps: 8 });
  await page.mouse.up();
  await expect(group('').locator('[data-order-id]')).toHaveCount(1);
  expect(headings[d.id]).toBe('');
  expect(api.updatePerson).not.toHaveBeenCalled();
});

test('cross-group insertion lands before or after the hovered portrait in one drag', async ({ page, api, data }) => {
  const people = ['A', 'B', 'C', 'D', 'E'].map((name) => factory.person({ name }));
  const [a, b, c, d, e] = people;
  data.addPeople(people);
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const headings: Record<string, string> = { [a.id]: 'First', [b.id]: 'Family', [c.id]: 'Family', [d.id]: 'Family' };
  const hidden = crypto.randomUUID();
  let order = [a.id, b.id, hidden, c.id, d.id, e.id].join(',');
  await page.route('**/api/fork/browse-preferences/people?*', (route) => {
    if (route.request().method() === 'PATCH') {
      order = route.request().postDataJSON().order;
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: { order } });
  });
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => {
    if (route.request().method() === 'PATCH') {
      Object.assign(headings, route.request().postDataJSON());
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: headings });
  });
  await page.route('**/api/people?*', (route) =>
    route.fulfill({ json: { people, total: 5, hidden: 0, hasNextPage: false } }),
  );
  await page.goto(Route.people() + '?peopleSort=custom');
  const card = (id: string) => page.locator('[data-order-id="' + id + '"]');
  const family = page.locator('[data-order-target="group:Family"] [data-order-id]');
  const ids = () => family.evaluateAll((nodes) => nodes.map((node) => (node as HTMLElement).dataset.orderId));
  await card(a.id).hover();
  const box = (await card(c.id).boundingBox())!;
  await page.mouse.down();
  await page.mouse.move(box.x + 125, box.y + 55, { steps: 8 });
  await page.mouse.move(box.x + 120, box.y + 55);
  await expect(card(c.id)).toHaveAttribute('data-insert-side', 'after');
  await page.mouse.move(box.x + 25, box.y + 55, { steps: 6 });
  await expect(card(c.id)).toHaveAttribute('data-insert-side', 'before');
  const line = await card(c.id).evaluate((node) => getComputedStyle(node, '::after').backgroundColor);
  expect(line).not.toBe('rgba(0, 0, 0, 0)');
  await page.mouse.up();
  await expect.poll(ids).toEqual([b.id, a.id, c.id, d.id]);
  await card(e.id).dragTo(card(c.id), { targetPosition: { x: 125, y: 55 } });
  const expected = [b.id, a.id, c.id, e.id, d.id];
  await expect.poll(ids).toEqual(expected);
  expect(order.split(',')).toEqual([b.id, a.id, hidden, c.id, e.id, d.id]);
  await page.evaluate(() => localStorage.removeItem('people-custom-orders'));
  await page.reload();
  await expect.poll(ids).toEqual(expected);
});

test('cross-group insertion restores order on failure and keeps the next page on retry', async ({
  page,
  logger,
  api,
  data,
}) => {
  const people = Array.from({ length: 85 }, (_, i) => factory.person({ name: 'X' + i }));
  data.addPeople(people);
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const [a, b, c] = people;
  const headings: Record<string, string> = { [a.id]: 'Family', [b.id]: 'Family' };
  const writes: string[] = [];
  let reject = true;
  await page.route('**/api/fork/browse-preferences/people?*', (route) => {
    if (route.request().method() === 'PATCH') {
      writes.push(route.request().postDataJSON().order);
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({
      json: {
        order:
          writes.at(-1) ??
          people
            .slice(0, 60)
            .map((p) => p.id)
            .join(','),
      },
    });
  });
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => {
    if (route.request().method() === 'PATCH') {
      if (reject) return route.fulfill({ status: 500 });
      Object.assign(headings, route.request().postDataJSON());
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: headings });
  });
  await page.route('**/api/people?*', (route) => {
    const p = Number(new URL(route.request().url()).searchParams.get('page') ?? 1);
    const list = headings[c.id] === 'Family' ? [a, c, b, ...people.slice(3)] : people;
    return route.fulfill({
      json: { people: list.slice((p - 1) * 60, p * 60), hasNextPage: p === 1, total: 85, hidden: 0 },
    });
  });
  await page.goto(Route.people() + '?peopleSort=custom');
  const cards = page.locator('[data-order-id]');
  const drag = () => cards.nth(2).dragTo(cards.nth(1), { targetPosition: { x: 20, y: 40 } });
  await drag();
  await expect.poll(() => writes.length).toBe(2);
  expect(writes[1]).toBe(
    people
      .slice(0, 60)
      .map((p) => p.id)
      .join(','),
  );
  await expect(cards.nth(2)).toHaveAttribute('draggable', 'true');
  await expect(cards.nth(2)).toHaveAttribute('data-order-id', c.id);
  expect(logger.error).toHaveBeenCalledWith(/500/);
  expect(logger.error).toHaveBeenCalledWith(/People preferences update failed/);
  reject = false;
  await drag();
  await expect(cards.nth(1)).toHaveAttribute('data-order-id', c.id);
  await expect(cards.nth(1)).toHaveAttribute('draggable', 'true');
  await cards.last().scrollIntoViewIfNeeded();
  await expect(cards).toHaveCount(85);
  expect(await cards.evaluateAll((nodes) => nodes.map((n) => (n as HTMLElement).dataset.orderId))).toEqual(
    [a, c, b, ...people.slice(3)].map((p) => p.id),
  );
});

test('moving selected portraits to an existing heading keeps the selection on failure and supports ungrouping', async ({
  page,
  api,
  data,
  logger,
}) => {
  const people = ['Ari', 'Bo', 'Cal', 'Dee'].map((name) => factory.person({ name }));
  const [a, b, c, d] = people;
  data.addPeople(people);
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const headings: Record<string, string> = {
    [a.id]: 'First',
    [b.id]: 'Second',
    [d.id]: 'First',
    [crypto.randomUUID()]: 'Offscreen',
    headingOrder: JSON.stringify(['Second', 'Offscreen', 'First']),
  };
  const writes: Record<string, string>[] = [];
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => {
    if (route.request().method() === 'PATCH') {
      writes.push(route.request().postDataJSON());
      if (writes.length === 1) return route.fulfill({ status: 500 });
      Object.assign(headings, writes.at(-1));
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: headings });
  });
  await page.route('**/api/people?*', (route) =>
    route.fulfill({ json: { people, total: 4, hidden: 0, hasNextPage: false } }),
  );
  await page.goto(Route.people() + '?peopleSort=custom');
  const start = page.getByRole('button', { name: 'select_people' });
  const move = page.getByRole('combobox', { name: 'move_to', exact: true });
  const select = (id: string) => page.locator('[data-order-id="' + id + '"] button[aria-pressed]');
  const members = (title: string) => page.locator('[data-order-target="group:' + title + '"] [data-order-id]');
  await start.click();
  await expect(move).toBeDisabled();
  await select(a.id).click();
  await select(c.id).click();
  await expect(move.locator('option')).toHaveText(['move_to', 'Second', 'Offscreen', 'First', 'ungrouped']);
  await move.selectOption('Second');
  await expect.poll(() => writes.length).toBe(1);
  await expect(move).toBeEnabled();
  await expect(select(a.id)).toHaveAttribute('aria-pressed', 'true');
  await expect(select(c.id)).toHaveAttribute('aria-pressed', 'true');
  expect(logger.error).toHaveBeenCalledWith(/500/);
  expect(logger.error).toHaveBeenCalledWith(/People preferences update failed/);
  await move.selectOption('Second');
  await expect(move).toHaveCount(0);
  expect(writes[1]).toEqual({ [a.id]: 'Second', [c.id]: 'Second' });
  await expect(members('Second')).toHaveCount(3);
  await page.reload();
  await expect(members('Second')).toHaveCount(3);
  await expect(members('First')).toHaveAttribute('data-order-id', d.id);
  await start.click();
  await select(a.id).click();
  await select(c.id).click();
  await expect(move.locator('option[value="Second"]')).toBeDisabled();
  await move.selectOption({ label: 'ungrouped' });
  await expect(members('')).toHaveCount(2);
  await expect(members('Second')).toHaveAttribute('data-order-id', b.id);
  expect(writes[2]).toEqual({ [a.id]: '', [c.id]: '' });
  expect(api.updatePerson).not.toHaveBeenCalled();
});

test('ignore and restore are independent of hidden people and photo exclusion', async ({ page, api }) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const items = ['Ari', 'Bo', 'Cal'].map((name) => factory.person({ name }));
  const state: Record<string, string> = {};
  const writes: Record<string, string>[] = [];
  await page.route('**/api/fork/browse-preferences/people-ignored?*', (route) => {
    if (route.request().method() === 'PATCH') {
      const patch = route.request().postDataJSON();
      writes.push(patch);
      Object.assign(state, patch);
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: state });
  });
  await page.route('**/api/people?*', (route) => {
    const mode = route.request().headers()['x-unimich-people-visibility'];
    const people = items.filter((p) => (state[p.id] === 'true' ? 'ignored' : 'regular') === mode);
    return route.fulfill({ json: { people, total: people.length, hidden: 0, hasNextPage: false } });
  });
  await page.goto(Route.people() + '?isHidden=true');
  const cards = page.locator('[data-order-id]');
  await expect(cards).toHaveCount(3);
  await expect(page.getByText('show_and_hide_people')).toHaveCount(0);
  const select = page.getByRole('button', { name: 'select_people', exact: true });
  await page.getByRole('button', { name: /select_people/ }).click();
  await cards.nth(0).locator('[aria-pressed]').click();
  await cards.nth(1).locator('[aria-pressed]').click();
  await page.getByRole('button', { name: 'ignore_people (2)' }).click();
  await expect(cards).toHaveCount(1);
  await page.getByRole('button', { name: 'ignored_people', exact: true }).click();
  await expect(cards).toHaveCount(2);
  await select.click();
  await cards.first().locator('[aria-pressed]').click();
  await page.getByRole('button', { name: 'restore (1)' }).click();
  await expect(cards).toHaveCount(1);
  expect(writes).toEqual([{ [items[0].id]: 'true', [items[1].id]: 'true' }, { [items[0].id]: 'false' }]);
  await page.goto(Route.people() + '?view=list');
  await expect(cards).toHaveCount(2);
});

test('hidden portraits are only requested through settings management', async ({ page, api }) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const hidden = factory.person({ name: 'Hidden portrait', isHidden: true });
  const queries: string[] = [];
  await page.route('**/api/people?*', (route) => {
    const u = new URL(route.request().url());
    const people = u.searchParams.get('isHidden') === 'true' ? [hidden] : [];
    queries.push(u.search);
    return route.fulfill({ json: { people, total: people.length, hidden: people.length, hasNextPage: false } });
  });
  await page.goto(Route.people() + '?isHidden=true');
  await expect(page.getByText('search_no_people', { exact: true })).toBeVisible();
  expect(queries.some((q) => q.includes('isHidden=true'))).toBe(false);
  await page.getByRole('button', { name: 'filters', exact: true }).click();
  await expect(page.locator('#people-filter-favorite')).toBeVisible();
  await expect(page.locator('#people-filter-hidden')).toHaveCount(0);
  await page.goto(Route.managePeople(true));
  await expect(page.getByRole('button', { name: 'hide_named_person' })).toHaveCount(1);
  expect(queries.at(-1)).toContain('isHidden=true');
});

test('directory pages jump to the last person and reset after sorting', async ({ page, api }) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const people = Array.from({ length: 1003 }, (_, i) => factory.person({ name: 'P' + i }));
  await page.route('**/api/people?*', (route) => {
    const q = new URL(route.request().url()).searchParams;
    const size = Number(q.get('size')),
      n = Number(q.get('page'));
    const results = people.slice((n - 1) * size, n * size);
    return route.fulfill({
      json: { people: results, hidden: 0, total: people.length, hasNextPage: n * size < people.length },
    });
  });
  await page.goto(Route.people() + '?peopleSort=recent');
  const cards = page.locator('[data-order-id]');
  await expect(cards).toHaveCount(100);
  await page.getByRole('button', { name: 'people_page_next' }).last().click();
  await expect(cards.first()).toHaveAttribute('data-order-id', people[100].id);
  await expect(cards.first()).toBeInViewport();
  await page.getByRole('combobox', { name: 'people_page_jump' }).first().selectOption('11');
  await expect(cards).toHaveCount(3);
  await expect(cards.last()).toHaveAttribute('data-order-id', people.at(-1)!.id);
  api.on({ getPerson: () => ({ json: people[1000] }), getPersonStatistics: () => ({ json: { assets: 0 } }) });
  await cards.first().locator('a').click();
  await expect(page).toHaveURL(new RegExp(people[1000].id));
  await page.getByRole('button', { name: 'close', exact: true }).first().click();
  await expect(page).toHaveURL(/peoplePage=11/);
  await expect(cards).toHaveCount(3);
  await page.reload();
  await expect(cards).toHaveCount(3);
  await page.getByRole('combobox', { name: 'people', exact: true }).selectOption('custom');
  await expect(cards.first()).toHaveAttribute('data-order-id', people[0].id);
  await expect(page).not.toHaveURL(/peoplePage/);
});

test('grouped directory keeps headings together and pages only ungrouped portraits across API boundaries', async ({
  page,
  api,
}) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const people = Array.from({ length: 613 }, (_, i) => factory.person({ name: 'P' + i }));
  const headings = Object.fromEntries(people.slice(0, 13).map((p, i) => [p.id, i < 6 ? 'A' : 'B']));
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => route.fulfill({ json: headings }));
  await page.route('**/api/people?*', (route) => {
    const q = new URL(route.request().url()).searchParams;
    const n = Number(q.get('page')),
      size = Number(q.get('size'));
    return route.fulfill({
      json: { people: people.slice((n - 1) * size, n * size), total: 613, hidden: 0, hasNextPage: n * size < 613 },
    });
  });
  await page.goto(Route.people() + '?peopleSort=custom');
  const ungrouped = page.locator('[data-order-target="group:"] [data-order-id]');
  await expect(ungrouped).toHaveCount(100);
  await page.getByRole('button', { name: 'select_people' }).click();
  await ungrouped.first().locator('[aria-pressed]').click();
  await page.getByRole('combobox', { name: 'people_page_jump' }).first().selectOption('6');
  await expect(ungrouped.first()).toHaveAttribute('data-order-id', people[513].id);
  await expect(ungrouped.first()).toBeInViewport();
  await expect(ungrouped.last()).toHaveAttribute('data-order-id', people[612].id);
  await ungrouped
    .first()
    .locator('[aria-pressed]')
    .click({ modifiers: ['Shift'] });
  await expect(page.getByRole('button', { name: 'people_heading_set (2)' })).toBeVisible();
  await expect(page.locator('[data-order-target="group:A"] [data-order-id]')).toHaveCount(6);
  await expect(page.locator('[data-order-target="group:B"] [data-order-id]')).toHaveCount(7);
  await page.getByRole('button', { name: 'people_page_previous' }).first().click();
  await expect(ungrouped.first()).toHaveAttribute('data-order-id', people[413].id);
  await expect(ungrouped.last()).toHaveAttribute('data-order-id', people[512].id);
});

test('people graph keeps face rings on visible faces in photo details and fades them out', async ({
  page,
  context,
  api,
  data,
  app,
}) => {
  const person = factory.person({ name: 'Ari' });
  const other = factory.person({ name: 'Bo' });
  const hidden = factory.person({ isHidden: true });
  await context.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
  const ignored = factory.person({ name: 'Cal' });
  const photo = factory.asset({ ownerId: data.user.id });
  data.addPeople([person, other]).addAssets(photo);
  const faces = [person, other, hidden, ignored].map((p, i) => ({
    id: p.id,
    person: p,
    imageWidth: 1000,
    imageHeight: 500,
    boundingBoxX1: 100 + i * 150,
    boundingBoxY1: 200,
    boundingBoxX2: 200 + i * 150,
    boundingBoxY2: 300,
  }));
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    getPerson: () => ({ json: person }),
    getPersonStatistics: () => ({ json: { assets: 1 } }),
    getFaces: () => ({ json: faces }),
  });
  await page.route('**/api/fork/browse-preferences/people-ignored?*', (route) =>
    route.fulfill({ json: { [ignored.id]: 'true' } }),
  );
  await page.route('**/api/fork/browse-preferences/people-graph?*', (route) =>
    route.fulfill({ json: { self: person.id } }),
  );
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => route.fulfill({ json: {} }));
  await page.route('**/api/fork/people/graph', (route) =>
    route.fulfill({
      json: [{ from: person.id, to: other.id, count: 5, events: 5, kind: 'together', photo: photo.id }],
    }),
  );
  await page.route('**/api/fork/people/graph?*', (route) =>
    route.fulfill({ json: { items: [{ photo: photo.id, at: 1_700_000_000 }], pages: 1 } }),
  );
  await page.route('**/api/search/metadata*', (route) =>
    route.fulfill({ json: { assets: { items: [photo], total: 1 } } }),
  );
  const rings = page.getByTestId('person-face-ring');
  await page.goto(Route.peopleGraph());
  await page.locator('[data-node="' + other.id + '"]').click();
  await expect(rings).toHaveCount(0);
  await page.locator('aside .tile').click();
  await expect(rings).toHaveCount(2);
  await expect(rings.first()).toHaveAttribute('cx', '150');
  const overlay = rings.first().locator('..');
  await expect(overlay).toHaveCSS('opacity', '1');
  await expect(overlay).toHaveCSS('opacity', '0');
  await page.keyboard.press('Escape');
  await expect(rings).toHaveCount(0);
  await page.goto(Route.viewPerson(person));
  await app.timeline.thumbnail(photo).click();
  await app.viewer.waitForAsset(photo);
  await expect(rings).toHaveCount(2);
  await page.goto(Route.viewAsset({ id: photo.id }));
  await app.viewer.waitForAsset(photo);
  await expect(rings).toHaveCount(0);
});

test('person detail sets and clears only the current person’s group', async ({ page, api, data }) => {
  const person = factory.person({ name: 'Alex' });
  const other = factory.person({ name: 'Sam' });
  data.addPeople([person, other]);
  api.on({
    getClusterGroupUsers: () => ({ json: [] }),
    getForkLocalizedNames: () => ({ json: [] }),
    getPerson: () => ({ json: person }),
    getPersonStatistics: () => ({ json: { assets: 0 } }),
  });
  const headings: Record<string, string> = { [other.id]: 'Family', headingOrder: '["Family"]' };
  const writes: Record<string, string>[] = [];
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => {
    if (route.request().method() === 'PATCH') {
      const patch = route.request().postDataJSON();
      writes.push(patch);
      Object.assign(headings, patch);
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: headings });
  });
  await page.goto(Route.viewPerson(person));
  const open = async () => {
    await page.getByRole('button', { name: 'open', exact: true }).click();
    await page.getByText('people_heading_set', { exact: true }).click();
  };
  const input = page.getByPlaceholder('people_heading_placeholder');
  await open();
  await page.getByRole('button', { name: 'Family', exact: true }).click();
  await page.getByRole('button', { name: 'save', exact: true }).click();
  await expect(input).toBeHidden();
  await open();
  await expect(input).toHaveValue('Family');
  await page.getByRole('button', { name: 'people_heading_clear' }).click();
  await expect(input).toBeHidden();
  expect(writes).toEqual([{ [person.id]: 'Family' }, { [person.id]: '' }]);
  await expect(page).toHaveURL(Route.viewPerson(person));
});

test('batch timeline actions set mixed portraits together, retain selection on failure and restore after reload', async ({
  page,
  api,
  data,
  logger,
}) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const people = ['Ari', 'Bo', 'Cal'].map((name) => factory.person({ name }));
  data.addPeople(people);
  const [a, b, c] = people;
  const state: Record<string, string> = { [a.id]: 'true', [c.id]: 'true' };
  const writes: Record<string, string>[] = [];
  await page.route('**/api/fork/browse-preferences/people-timeline?*', (route) => {
    if (route.request().method() === 'PATCH') {
      const patch = route.request().postDataJSON();
      writes.push(patch);
      if (writes.length === 1) return route.fulfill({ status: 500 });
      Object.assign(state, patch);
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: state });
  });
  const start = page.getByRole('button', { name: 'select_people', exact: true });
  const hide = page.getByRole('button', { name: /exclude_people_timeline/ });
  const show = page.getByRole('button', { name: 'restore_people_timeline' });
  const portrait = (id: string) => page.locator('[data-order-id="' + id + '"] button[aria-pressed]');
  const select = async () => {
    await start.click();
    await expect(hide).toBeDisabled();
    await expect(show).toBeDisabled();
    await portrait(a.id).click();
    await portrait(b.id).click();
  };
  await page.goto(Route.people() + '?peopleSort=custom');
  await select();
  await hide.click();
  await expect.poll(() => writes.length).toBe(1);
  await expect(hide).toBeEnabled();
  await expect(portrait(a.id)).toHaveAttribute('aria-pressed', 'true');
  await expect(portrait(b.id)).toHaveAttribute('aria-pressed', 'true');
  expect(logger.error).toHaveBeenCalledWith(/500/);
  expect(logger.error).toHaveBeenCalledWith(/People preferences update failed/);
  await hide.click();
  await expect(start).toBeVisible();
  const hidden = { [a.id]: 'true', [b.id]: 'true' };
  expect(writes).toEqual([hidden, hidden]);
  expect(state).toEqual({ ...hidden, [c.id]: 'true' });
  await page.goto(Route.people() + '?peopleSort=recent');
  await select();
  await show.click();
  await expect(start).toBeVisible();
  expect(writes).toEqual([hidden, hidden, { [a.id]: 'false', [b.id]: 'false' }]);
  expect(state[c.id]).toBe('true');
  expect(api.updatePerson).not.toHaveBeenCalled();
});

test('Shift follows displayed groups in both directions and Ctrl or Meta toggles just one portrait', async ({
  page,
  api,
  data,
}) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
  const people = ['Ari', 'Bo', 'Cal', 'Dee', 'Em'].map((name) => factory.person({ name }));
  data.addPeople(people);
  const [a, b, c, d, e] = people;
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) =>
    route.fulfill({ json: { [a.id]: 'Second', [c.id]: 'First', [d.id]: 'First', headingOrder: '["First","Second"]' } }),
  );
  await page.goto(Route.people() + '?peopleSort=custom');
  const start = page.getByRole('button', { name: 'select_people', exact: true });
  const card = (id: string) => page.locator('[data-order-id="' + id + '"] button[aria-pressed]');
  const checked = () =>
    page
      .locator('[data-order-id]:has(button[aria-pressed=true])')
      .evaluateAll((nodes) => nodes.map((node) => (node as HTMLElement).dataset.orderId));
  await start.click();
  await card(e.id).click({ modifiers: ['Control'] });
  expect(await checked()).toEqual([e.id]);
  await card(d.id).click();
  await card(b.id).click({ modifiers: ['Shift'] });
  expect(await checked()).toEqual([d.id, a.id, b.id, e.id]);
  await card(a.id).click({ modifiers: ['Shift'] });
  expect(await checked()).toEqual([d.id, a.id, e.id]);
  await card(c.id).click({ modifiers: ['Shift'] });
  expect(await checked()).toEqual([c.id, d.id, e.id]);
  await card(d.id).click({ modifiers: ['Control'] });
  expect(await checked()).toEqual([c.id, e.id]);
  await card(b.id).click({ modifiers: ['Meta'] });
  expect(await checked()).toEqual([c.id, b.id, e.id]);
  await page.getByRole('button', { name: 'cancel', exact: true }).click();
  await start.click();
  await card(c.id).click({ modifiers: ['Shift'] });
  expect(await checked()).toEqual([c.id]);
});
