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
