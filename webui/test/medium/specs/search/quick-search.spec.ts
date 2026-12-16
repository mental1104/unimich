import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test.beforeEach(({ api }) => {
  api.on({
    getForkLocalizedNames: () => ({
      json: [
        {
          geonameId: 1,
          kind: 'city',
          scope: 'global',
          name: 'Munich',
          country: 'Germany',
          state: 'Bavaria',
          localizedName: '慕尼黑',
          aliases: ['慕尼黑', 'München'],
        },
      ],
    }),
    searchPerson: () => ({ json: [] }),
    getSearchSuggestions: ({ params }) => ({
      json: {
        country: ['Germany'],
        state: ['Bavaria'],
        city: ['Munich'],
        'camera-make': ['SONY'],
        'camera-model': ['ILCE-7M4'],
        'camera-lens-model': ['FE 24-70mm F2.8 GM'],
      }[params.$type],
    }),
  });
});
for (const [input, field, value] of [
  ['慕尼', 'city', 'Munich'],
  ['24-70', 'lensModel', 'FE 24-70mm F2.8 GM'],
  ['sony a7', 'model', 'ILCE-7M4'],
  ['索尼', 'make', 'SONY'],
  ['Bav', 'state', 'Bavaria'],
  ['Germ', 'country', 'Germany'],
]) {
  test('quick search submits only the matched ' + field, async ({ page, api }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(Route.photos());
    const bar = page.locator('#main-search-bar:visible');
    await bar.fill(input);
    const list = page.getByRole('listbox', { name: 'suggestions' });
    await expect(list).toBeVisible();
    if (field === 'city') {
      await bar.press('ArrowDown');
      await expect(list.getByRole('option')).toHaveAttribute('aria-selected', 'true');
      await bar.press('Enter');
    } else await list.getByRole('option').first().click();
    await expect.poll(() => api.searchAssets.calls.some(({ body }) => Reflect.get(body, field) === value)).toBe(true);
    expect(JSON.parse(new URL(page.url()).searchParams.get('query')!)).toEqual({ [field]: value });
  });
}
test('quick search keeps same-name people distinct on mobile and retains existing filters', async ({
  page,
  api,
  data,
}) => {
  const [a, b, c] = [false, false, true].map((isHidden) => factory.person({ name: '小明', isHidden }));
  data.addPeople([a, b, c]);
  api.on({ searchPerson: () => ({ json: [a, b, c] }), getPerson: () => ({ json: b }) });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(Route.search({ isFavorite: true }));
  const bar = page.locator('#main-search-bar:visible');
  await bar.fill('小明');
  const options = page.getByRole('option', { name: /小明/ });
  await expect(options).toHaveCount(2);
  await options.last().click();
  await expect
    .poll(() => api.searchAssets.calls.some(({ body }) => body.personIds?.[0] === b.id && body.isFavorite))
    .toBe(true);
  expect(JSON.parse(new URL(page.url()).searchParams.get('query')!)).toEqual({ personIds: [b.id], isFavorite: true });
});

test('quick search discards old matches and bare Enter keeps the typed keyword', async ({ page, api, context }) => {
  const old = factory.person({ name: 'Old' });
  api.on({
    searchPerson: async ({ params }) => {
      if (params.name === 'Old') {
        await new Promise((resolve) => setTimeout(resolve, 400));
        return { json: [old] };
      }
      return { json: [] };
    },
  });
  await context.route('**/api/fork/search/unified', (route) =>
    route.fulfill({
      json: {
        albums: { items: [] },
        assets: { items: [], nextCursor: null },
        phase: 'text',
        semanticStatus: 'disabled',
      },
    }),
  );
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto(Route.photos());
  const bar = page.locator('#main-search-bar:visible');
  await bar.fill('Old');
  await expect.poll(() => api.searchPerson.calls.length).toBeGreaterThan(0);
  await bar.fill('sony');
  await expect(page.getByRole('option', { name: /SONY make/ })).toBeVisible();
  await expect(page.getByRole('option', { name: /Old/ })).toHaveCount(0);
  await bar.press('Enter');
  await expect.poll(() => new URL(page.url()).searchParams.get('query')).toBe(JSON.stringify({ query: 'sony' }));
});
