import type { SubjectChoice, SubjectEntry } from '#lib/queries/framing.query.ts';
import { Route } from '#lib/route.ts';
import type { MockData } from '#test/common/data.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import type { BrowserContext } from '@playwright/test';

test.beforeEach(({ api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
});

async function setupReview(
  context: BrowserContext,
  data: MockData,
  conflict = false,
  paginate = false,
  preferences: unknown[] = [],
) {
  await context.route('**/api/fork/photography/preference', (route) => {
    preferences.push(route.request().postDataJSON());
    return route.fulfill({ status: 204 });
  });
  const assets = [35, 85, 50].map((focalLength) =>
    factory.asset({
      width: 1200,
      height: 800,
      exifInfo: { fNumber: 2.8, exposureTime: '1/500', iso: 200, focalLength },
    }),
  );
  data.addAssets(assets);
  const items: SubjectEntry[] = assets.map(({ id }, i) => ({
    id,
    version: 'v' + i,
    scene: i === 2 ? 'alone' : 'together',
    review: {
      role: 'single',
      light: i === 1 ? 'dark' : 'bright',
      a50: 3.8 + i,
      vertical: 7,
      bands: [73, 52, 38],
      truncated: false,
      spots: [{ x: 0.35, y: 0.45, mass: 67 }],
      objects: [{ classId: 10, score: 0.9, x: 0.32, y: 0.53, area: 12, density: 4.2, delta: i === 1 ? -17 : 18 }],
      picks: [0],
    },
  }));
  const writes: { version: string; choice: SubjectChoice | null }[] = [];
  await context.route('**/api/fork/search/collection', (route) => route.fulfill({ json: { latest: [assets[0].id] } }));
  await context.route('**/api/fork/framing**', async (route) => {
    const request = route.request();
    const { pathname, searchParams } = new URL(request.url());
    if (pathname === '/api/fork/framing') return route.fulfill({ json: { items: [], nextOffset: null } });
    if (pathname === '/api/fork/framing/subjects') {
      const filter = searchParams.get('filter');
      if (filter === 'scenes') {
        const more = Number(searchParams.get('offset')) > 0;
        return route.fulfill({
          json: more ? { items: items.slice(1), nextOffset: null } : { items: items.slice(0, 1), nextOffset: 1 },
        });
      }
      const matches = items.filter(
        (e) => filter === 'all' || filter === e.review.light || filter === (e.choice?.role ?? e.review.role),
      );
      if (paginate && !Number(searchParams.get('offset')))
        return route.fulfill({ json: { items: matches.slice(0, 1), nextOffset: 1 } });
      return route.fulfill({ json: { items: paginate ? matches.slice(1) : matches, nextOffset: null } });
    }
    const item = items.find((e) => pathname.endsWith('/' + e.id));
    if (!item) return route.fulfill({ status: 404 });
    if (request.method() === 'PUT') {
      const body = request.postDataJSON();
      writes.push(body);
      if (conflict) return route.fulfill({ status: 409, json: { message: 'Conflict' } });
      item.choice = body.choice;
    }
    const outline = [
      { x: 0.24, y: 0.26 },
      { x: 0.42, y: 0.26 },
      { x: 0.4, y: 0.78 },
      { x: 0.24, y: 0.78 },
    ];
    const heat = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=';
    return route.fulfill({
      json: { ...item, review: { ...item.review, heat, objects: [{ ...item.review.objects[0], outline }] } },
    });
  });
  return writes;
}

test('review from the photography search shows layers and only saves explicit versioned points or a reset', async ({
  page,
  context,
  data,
  api,
}) => {
  const writes = await setupReview(context, data);
  await page.goto(Route.reviewSearch('subjects'));
  await expect(page).toHaveURL(Route.reviewSearch('subjects'));
  await expect(page.getByTestId('review-tile')).toHaveCount(3);
  await page.getByTestId('review-filter-single').click();
  await page.getByTestId('review-tile').first().click();
  const photo = page.getByTestId('review-point');
  await expect(photo).toBeEnabled();
  await page.getByTestId('review-layer-heat').click();
  await expect(photo.locator('svg image')).toHaveCount(1);
  await page.getByTestId('review-layer-outline').click();
  await expect(photo.locator('polygon').first()).toBeVisible();
  await page.getByTestId('review-mode-overall').click();
  await page.getByTestId('review-mode-group').click();
  await page.getByTestId('review-object-0').click();
  await expect(page.getByTestId('review-save')).toBeDisabled();
  await photo.click();
  expect(writes).toHaveLength(0);
  await page.getByTestId('review-save').click();
  await expect(page.getByTestId('review-save')).toHaveCount(0);
  await expect.poll(() => writes.length).toBe(1);
  expect(writes[0]).toEqual({
    version: 'v0',
    choice: {
      role: 'group',
      points: [
        { x: 0.32, y: 0.53 },
        { x: expect.any(Number), y: expect.any(Number) },
      ],
    },
  });
  await page.getByTestId('review-reset').click();
  await expect.poll(() => writes[1]).toEqual({ version: 'v0', choice: null });
  await expect(page.getByTestId('review-reset')).toBeDisabled();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('review-dialog')).toHaveCount(0);
  expect(api.updateAsset).not.toHaveBeenCalled();
});

test('lighting on narrow screens shows bands and blocks a stale correction', async ({
  page,
  context,
  data,
  logger,
}) => {
  const writes = await setupReview(context, data, true);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(Route.reviewSearch('lighting'));
  await expect(page).toHaveURL(Route.reviewSearch('lighting'));
  await page.getByTestId('review-filter-dark').click();
  await expect(page.getByTestId('review-tile')).toHaveCount(1);
  await page.getByTestId('review-tile').click();
  await expect(page.getByTestId('review-layer-bands')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByTestId('review-bands')).toContainText('73');
  await page.getByTestId('review-mode-overall').click();
  await page.getByTestId('review-save').click();
  await expect(page.getByTestId('review-dialog').getByRole('alert')).toContainText('photography.changed');
  expect(logger.error).toHaveBeenCalledWith(/409/);
  await expect(page.getByTestId('review-save')).toHaveCount(0);
  expect(writes).toEqual([{ version: 'v1', choice: { role: 'overall', points: [] } }]);
});

test('a scene across two pages can be compared blindly and reviewed without submitting feedback', async ({
  page,
  context,
  data,
}) => {
  const preferences: unknown[] = [];
  const writes = await setupReview(context, data, false, false, preferences);
  await page.goto(Route.reviewSearch('scenes'));
  const more = page.getByRole('button', { name: 'framing.more', exact: true });
  await expect(more).toBeVisible();
  await expect(page.getByTestId('review-tile')).toHaveCount(0);
  await more.click();
  await expect(page.getByTestId('review-tile')).toHaveCount(1);
  await page.getByTestId('review-tile').click();
  await expect(page.getByTestId('framing-pick-B')).toBeEnabled();
  await expect(page.getByTestId('review-differences')).toHaveCount(0);
  await expect(page.getByTestId('framing-pair')).not.toContainText(/35 mm|85 mm/);
  await page.getByTestId('framing-pick-B').click();
  await expect(page.getByTestId('review-differences')).toContainText('4.8%');
  await expect(page.getByTestId('framing-results')).toContainText('85 mm');
  await expect(page.getByText('photography_research.preference_saved')).toBeVisible();
  expect(preferences).toHaveLength(1);
  await page.getByRole('button', { name: 'undo', exact: true }).click();
  await expect(page.getByTestId('framing-results')).toHaveCount(0);
  expect((preferences[1] as { winner: string }).winner).toBe('');
  await page.getByTestId('framing-pick-B').click();
  await expect(page.getByText('photography_research.preference_saved')).toBeVisible();
  await page.getByTestId('framing-review-B').click();
  await expect(page.getByTestId('review-point')).toBeEnabled();
  await expect(page.getByTestId('review-next')).toHaveCount(0);
  expect(writes).toHaveLength(0);
});

test('reviews the next page without leaving the photo and never writes while browsing', async ({
  page,
  context,
  data,
}) => {
  const writes = await setupReview(context, data, false, true);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(Route.reviewSearch('subjects'));
  await page.getByTestId('review-tile').first().click();
  const summary = page.getByTestId('review-insight');
  await expect(summary).toContainText('photography.area_bright');
  await expect(page.getByTestId('review-previous')).toBeDisabled();
  await expect(page.getByTestId('review-point').locator('[data-selected]')).toBeVisible();
  await page.getByTestId('review-point').locator('[data-selected]').click();
  await expect(page.getByTestId('review-next')).toBeEnabled();
  await expect(page.getByTestId('review-bands')).toBeHidden();
  await page.getByTestId('review-data').locator('summary').first().click();
  await expect(page.getByTestId('review-bands')).toContainText('73');
  await page.getByTestId('review-next').click();
  await expect(summary).toContainText('photography.area_dark');
  await expect(page.getByTestId('review-bands')).toBeHidden();
  await page.getByTestId('review-mode-group').click();
  await expect(page.getByTestId('review-dialog')).toContainText('photography.one_more');
  await expect(page.getByTestId('review-next')).toHaveCount(0);
  await page.getByTestId('review-reset').click();
  await page.getByTestId('review-previous').click();
  await expect(summary).toContainText('photography.area_bright');
  await page.getByTestId('review-point').click();
  await expect(summary).toContainText('photography.manual_note');
  await expect(summary).not.toContainText('photography.area_bright');
  expect(writes).toHaveLength(0);
  await page.getByTestId('review-reset').click();
  await page.getByTestId('review-next').click();
  await expect(summary).toContainText('photography.area_dark');
  await page.getByTestId('review-save').click();
  await expect.poll(() => writes[0]?.version).toBe('v1');
  await page.getByTestId('review-mode-overall').click();
  await page.getByTestId('review-reset').click();
  await expect(summary).toContainText('photography.area_dark');
  expect(writes).toHaveLength(1);
  await page.getByTestId('review-next').click();
  await expect(page.getByTestId('review-next')).toBeDisabled();
  await expect(summary).toContainText('photography.area_bright');
});

test('search previews a scene without committing a choice', async ({ page, context, data }) => {
  const preferences: unknown[] = [];
  await setupReview(context, data, false, false, preferences);
  await page.goto(Route.reviewSearch('scenes'));
  await page.getByRole('button', { name: 'framing.more', exact: true }).click();
  await expect(page.getByTestId('review-tile').locator('img')).toHaveCount(1);
  await page.getByTestId('review-tile').click();
  await expect(page.getByTestId('framing-pick-A')).toBeEnabled();
  await expect(page.getByTestId('review-differences')).toHaveCount(0);
  expect(preferences).toHaveLength(0);
});
