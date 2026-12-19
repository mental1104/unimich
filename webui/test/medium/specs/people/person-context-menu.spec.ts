import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test.beforeEach(({ api }) => {
  api.on({ getClusterGroupUsers: () => ({ json: [] }), getForkLocalizedNames: () => ({ json: [] }) });
});

test('right click targets the chosen portrait and uses its own favorite state', async ({ page, api, data }) => {
  const first = factory.person({ name: 'Ari', isFavorite: true });
  const second = factory.person({ name: 'Bo' });
  data.addPeople([first, second]);
  api.on({ updatePerson: () => ({ json: { ...second, isFavorite: true } }) });
  await page.goto(Route.people() + '?view=list');
  const portrait = (id: string) => page.locator(`[data-order-id="${id}"] a`);
  const menu = page.getByRole('menu', { name: 'show_person_options' });
  await portrait(first.id).click({ button: 'right' });
  await expect(menu.getByRole('menuitem', { name: 'unfavorite' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(menu).toHaveCount(0);
  expect(api.updatePerson).not.toHaveBeenCalled();
  await portrait(second.id).click({ button: 'right' });
  for (const name of ['edit_person', 'hide_person', 'merge_people', 'to_favorite', 'manage_person_access']) {
    await expect(menu.getByRole('menuitem', { name, exact: true })).toBeVisible();
  }
  await menu.getByRole('menuitem', { name: 'to_favorite' }).click();
  await expect(menu).toHaveCount(0);
  await expect(page).toHaveURL(Route.people() + '?view=list');
  expect(api.updatePerson).toHaveBeenCalledWith({ params: { id: second.id }, body: { isFavorite: true } });
  expect(api.updatePerson.calls).toHaveLength(1);
});

test('portrait menu works with hidden names and preserves the name input context menu', async ({ page, api, data }) => {
  const person = factory.person({ name: 'Ari' });
  data.addPeople(person);
  await page.goto(Route.people() + '?view=list');
  const card = page.locator('[data-order-id]');
  await card.locator('input').click({ button: 'right' });
  await expect(page.getByRole('menu')).toHaveCount(0);
  await page.getByRole('switch', { name: 'hide_people_names' }).click();
  await expect(card.locator('input')).toHaveCount(0);
  await card.locator('a').click({ button: 'right' });
  await expect(page.getByRole('menuitem', { name: 'edit_person' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('menu')).toHaveCount(0);
  expect(api.updatePerson).not.toHaveBeenCalled();
});

test('edit person changes only the chosen group, updates the directory and supports removal', async ({
  page,
  api,
  data,
}) => {
  const [a, b] = ['Ari', 'Bo'].map((name) => factory.person({ name, otherPeople: [] }));
  data.addPeople([a, b]);
  const headings: Record<string, string> = { [a.id]: 'Old', [b.id]: 'Family', headingOrder: '["Old","Family"]' };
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
  await page.goto(Route.people() + '?peopleSort=custom');
  const open = async () => {
    await page.locator('[data-order-id="' + a.id + '"] a').click({ button: 'right' });
    await page.getByRole('menuitem', { name: 'edit_person' }).click();
  };
  const input = page.getByPlaceholder('people_heading_placeholder');
  const submit = page.getByRole('button', { name: 'submit', exact: true });
  await open();
  await expect(input).toHaveValue('Old');
  await page.locator('form').getByRole('button', { name: 'Family', exact: true }).click();
  await page.keyboard.press('Escape');
  await expect(input).toBeHidden();
  expect(writes).toEqual([]);
  await open();
  await page.locator('form').getByRole('button', { name: 'Family', exact: true }).click();
  await submit.click();
  await expect(page.locator('[data-order-target="group:Family"] [data-order-id]')).toHaveCount(2);
  expect(writes).toEqual([{ [a.id]: 'Family', headingOrder: '["Family"]' }]);
  await open();
  await expect(input).toHaveValue('Family');
  await page.getByRole('button', { name: 'people_heading_clear' }).click();
  await submit.click();
  await expect(page.locator('[data-order-target="group:"] [data-order-id]')).toHaveAttribute('data-order-id', a.id);
  expect(writes[1]).toEqual({ [a.id]: '' });
  expect(api.updatePerson).not.toHaveBeenCalled();
});

test('person detail edit retries only the failed group after saving the name', async ({ page, api, data, logger }) => {
  const person = factory.person({ name: 'Ari', otherPeople: [] });
  data.addPeople(person);
  api.on({
    getPerson: () => ({ json: person }),
    getPersonStatistics: () => ({ json: { assets: 0 } }),
    updatePerson: ({ body }) => ({ json: { ...person, ...body } }),
  });
  const writes: Record<string, string>[] = [];
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => {
    if (route.request().method() === 'PATCH') {
      writes.push(route.request().postDataJSON());
      return route.fulfill({ status: writes.length === 1 ? 500 : 204 });
    }
    return route.fulfill({ json: {} });
  });
  await page.goto(Route.viewPerson(person));
  await page.getByRole('button', { name: 'open', exact: true }).click();
  await page.getByText('edit_person', { exact: true }).click();
  await page.getByRole('textbox', { name: 'name', exact: true }).fill('Renamed');
  const input = page.getByPlaceholder('people_heading_placeholder');
  await input.fill(' Friends ');
  const submit = page.getByRole('button', { name: 'submit', exact: true });
  await submit.click();
  await expect(page.getByText('person_edit_group_partial')).toBeVisible();
  expect(logger.error).toHaveBeenCalledWith(/500/);
  await expect(input).toHaveValue(' Friends ');
  await submit.click();
  await expect(input).toBeHidden();
  expect(api.updatePerson).toHaveBeenCalledWith({
    params: { id: person.id },
    body: { name: 'Renamed', birthDate: null },
  });
  expect(api.updatePerson.calls).toHaveLength(1);
  expect(writes).toEqual([{ [person.id]: 'Friends' }, { [person.id]: 'Friends' }]);
});

test('unavailable groups never clear membership or block profile edits', async ({ page, api, data, logger }) => {
  const person = factory.person({ name: 'Ari', otherPeople: [] });
  data.addPeople(person);
  api.on({ updatePerson: ({ body }) => ({ json: { ...person, ...body } }) });
  await page.goto(Route.people() + '?peopleSort=recent');
  const requests: string[] = [];
  await page.route('**/api/fork/browse-preferences/people-headings?*', (route) => {
    requests.push(route.request().method());
    return route.fulfill({ status: 503 });
  });
  await page.locator('[data-order-id] a').first().click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'edit_person' }).click();
  await expect(page.getByText('person_edit_group_unavailable')).toBeVisible();
  expect(logger.error).toHaveBeenCalledWith(/503/);
  await page.getByRole('textbox', { name: 'name', exact: true }).fill('New');
  await page.getByRole('button', { name: 'submit', exact: true }).click();
  await expect(page.getByText('person_edit_group_unavailable')).toBeHidden();
  expect(requests).toEqual(['GET']);
  expect(api.updatePerson).toHaveBeenCalledWith({ params: { id: person.id }, body: { name: 'New', birthDate: null } });
});
