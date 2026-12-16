import { Route } from '#lib/route.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const width of [1080, 390]) {
  test('tags retain primary navigation and parent links at ' + width, async ({ page, api }) => {
    await page.setViewportSize({ width, height: 810 });
    const now = new Date().toISOString();
    api.on({
      getForkLocalizedNames: () => ({ json: [] }),
      getAllTags: () => ({
        json: [{ id: crypto.randomUUID(), name: 'Lake', value: 'Lake', createdAt: now, updatedAt: now }],
      }),
    });
    await page.goto(Route.tags());
    await expect(page.getByRole('link', { name: 'back', exact: true })).toHaveAttribute('href', Route.photos());
    await page.getByRole('button', { name: 'Lake', exact: true }).click();
    await page.getByRole('link', { name: 'to_parent' }).click();
    await expect(page.getByRole('button', { name: 'Lake', exact: true })).toBeVisible();
    if (width < 900) await page.getByRole('button', { name: 'main_menu' }).click();
    const sidebar = page.getByTestId('sidebar-parent');
    await expect(sidebar.getByRole('link', { name: 'explore', exact: true })).toBeVisible();
    await sidebar.getByRole('button', { name: 'expand tags' }).click();
    await expect(sidebar.getByText('Lake')).toBeVisible();
    await sidebar.getByRole('link', { name: 'photos', exact: true }).click();
    await expect(page).toHaveURL(new URL(Route.photos(), page.url()).href);
  });
}

test('tag root returns to the originating page', async ({ page, api, data }) => {
  await page.setViewportSize({ width: 1280, height: 810 });
  data.setPreferences({ ...data.getPreferences(), tags: { enabled: true, sidebarWeb: true } });
  api.on({ getForkLocalizedNames: () => ({ json: [] }), getAllTags: () => ({ json: [] }) });
  await page.goto(Route.albums());
  await page.getByTestId('sidebar-parent').getByRole('link', { name: 'tags', exact: true }).click();
  await page.getByRole('link', { name: 'back', exact: true }).click();
  await expect(page).toHaveURL(new URL(Route.albums(), page.url()).href);
  await page.goForward();
  await expect(page).toHaveURL(Route.tags());
});
