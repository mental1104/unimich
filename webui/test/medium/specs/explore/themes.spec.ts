import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test.beforeEach(async ({ api, context }) => {
  await context.route('**/api/fork/search/explore', (r) => r.fulfill({ json: { themes: {} } }));
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders: [], presets: [] } }));
  const preset = { id: crypto.randomUUID(), name: 'Smart', conditions: { city: 'Kyoto' } };
  const timelineExclusions = [crypto.randomUUID(), 'smart:' + preset.id];
  await context.route('**/api/fork/search-presets', (r) => r.fulfill({ json: [preset] }));
  await context.route('**/api/fork/album-categories', (r) =>
    r.fulfill({
      json: { categories: [], groups: [], timelineExclusions },
    }),
  );
});

test('search anchors a selected photo and paginates beyond 200 with a fixed seed', async ({
  page,
  context,
  data,

  app,
}) => {
  const photos = Array.from({ length: 237 }, () => factory.asset({ ownerId: data.user.id, width: 600, height: 400 }));
  data.addAssets(photos);
  const cover = photos[0];
  const pages: { seed: number; anchor: string; after?: string }[] = [];
  await context.route('**/api/fork/search/explore', (r) => {
    const body = r.request().postDataJSON();
    expect(body).not.toHaveProperty('forkExclusions');
    if (body.mode === 'covers')
      return r.fulfill({ json: { themes: { all: { ids: [cover.id], total: photos.length } } } });
    expect(body.mode).toBe('page');
    expect(body.theme).toBe('all');
    pages.push(body);
    const start = body.after ? photos.findIndex((item) => item.id === body.after) + 1 : 0;
    const items = photos.slice(start, start + 100);
    const hasNext = start + items.length < photos.length;
    return r.fulfill({ json: { items, total: photos.length, hasNext, next: hasNext ? items.at(-1)?.id : undefined } });
  });
  await page.goto(Route.themeSearch('all', cover.id));
  await app.viewer.waitForAsset(cover);
  await expect.poll(() => pages.length).toBe(1);
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(Route.themeSearch('all'));
  await expect(app.timeline.thumbnail(cover)).toBeVisible();
  const grid = page.locator('main .immich-scrollbar').first();
  for (const length of [2, 3]) {
    await expect
      .poll(async () => {
        await grid.evaluate((el) => (el.scrollTop = el.scrollHeight));
        return pages.length;
      })
      .toBe(length);
  }
  const last = photos.at(-1)!;
  await expect
    .poll(async () => {
      await grid.evaluate((el) => (el.scrollTop = el.scrollHeight));
      return app.timeline.thumbnail(last).isVisible();
    })
    .toBe(true);
  await expect(app.timeline.thumbnail(last)).toBeInViewport();
  await app.timeline.thumbnail(last).click();
  await app.viewer.waitForAsset(last);
  await page.keyboard.press('Escape');
  await expect(app.timeline.thumbnail(last)).toBeVisible();
  expect(pages[0].seed).toEqual(expect.any(Number));
  expect(pages.map((p) => p.seed)).toEqual(Array.from({ length: 3 }, () => pages[0].seed));
  expect(pages.map((p) => p.anchor)).toEqual([cover.id, cover.id, cover.id]);
  expect(pages.map((p) => p.after)).toEqual([undefined, photos[99].id, photos[199].id]);
});

test('theme links show only counts until search is explicitly requested', async ({ page, context, data }) => {
  const photo = factory.asset({ ownerId: data.user.id });
  const modes: string[] = [];
  await context.route('**/api/fork/search/explore', (r) => {
    if (r.request().postDataJSON().mode === 'topics') return r.fulfill({ json: { themes: {} } });
    modes.push(r.request().postDataJSON().mode);
    return r.fulfill({
      json: {
        themes: {
          all: { total: 200, ids: [photo.id] },
          mountains: { total: 40, ids: [photo.id] },
          night: { total: 10, ids: [photo.id] },
        },
      },
    });
  });
  for (const name of ['latest', '山川与雪山', '城市夜色']) {
    await page.goto(Route.explore(name));
    const rows = page.getByTestId('theme-group');
    await expect(rows).toHaveCount(3);
    await expect(rows.locator('img')).toHaveCount(0);
    await expect(rows.nth(2)).toContainText('20%');
    await expect(rows.nth(2).getByRole('link')).toHaveAttribute('href', Route.themeSearch('山川'));
    await expect(page.getByRole('main').locator('img')).toHaveCount(0);
  }
  expect(modes).toEqual(['covers', 'covers', 'covers']);
});
test('empty and partially available themes never create placeholder pictures', async ({ page, context }) => {
  await page.goto(Route.explore('all'));
  await expect(page.getByText('nothing_here_yet')).toBeVisible();
  await context.route('**/api/fork/search/explore', (r) =>
    r.fulfill({
      json:
        r.request().postDataJSON().mode === 'topics'
          ? { themes: {} }
          : { themesUnavailable: true, themes: { all: { total: 10, ids: [] } } },
    }),
  );
  await page.reload();
  await expect(page.getByRole('alert')).toContainText('explore_themes_unavailable');
  await expect(page.getByTestId('theme-group')).toHaveCount(1);
});
