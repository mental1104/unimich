import type { ResearchField, ResearchQuery, ResearchSample } from '#lib/queries/photography.query.ts';
import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

const fields: ResearchField[] = [
  { id: 'focal', group: 'habits', source: 'exif', unit: 'mm', version: 1, edges: [0, 24, 35, 50] },
  { id: 'aperture', group: 'habits', source: 'exif', unit: 'f', version: 1, edges: [0, 2.8, 4, 5.6] },
  { id: 'subjectArea', group: 'composition', source: 'review', unit: '%', version: 1, edges: [0, 10, 20] },
  { id: 'brightness', group: 'light', source: 'histogram', unit: '0–255', version: 1, edges: [0, 100, 200] },
  { id: 'equivalentFocal', group: 'habits', source: 'unavailable', unit: 'mm', version: 1, unavailable: true },
];

test('explore uses persisted photography research, drills buckets and restores the standard viewer', async ({
  page,
  context,
  data,
  api,
  app,
}) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  data.setPreferences(factory.preferences({ ratings: { enabled: true } }));
  const assets = [35, 50].map((focalLength) =>
    factory.asset({
      width: 1200,
      height: 800,
      exifInfo: { focalLength, fNumber: 4, exposureTime: '1/125', rating: 3 },
    }),
  );
  data.addAssets(assets);
  const queries: ResearchQuery[] = [];
  await context.route('**/api/fork/photography/**', async (route) => {
    if (route.request().url().endsWith('/fields')) return route.fulfill({ json: fields });
    const q = route.request().postDataJSON() as ResearchQuery;
    queries.push(q);
    const chosen = q.selection.length > 0 ? assets.slice(0, 1) : assets;
    const missing = q.x === 'equivalentFocal';
    const photos: ResearchSample[] = chosen.map((a, i) => ({
      id: a.id,
      version: 'v1',
      x: missing ? null : 35 + i * 15,
      y: q.y ? 12 : null,
    }));
    return route.fulfill({
      json: {
        facets: { camera: { 'test camera': 2 }, lens: { 'test lens': 2 }, year: { '2026': 2 }, rating: { '4': 1 } },
        total: 2,
        valid: missing ? 0 : 2,
        missingX: missing ? 2 : 0,
        missingY: 0,
        cells: missing
          ? [{ x: '__missing', y: '', count: 2 }]
          : [
              { x: '2', y: q.y ? '1' : '', count: 1 },
              { x: '3', y: q.y ? '1' : '', count: 1 },
            ],
        photos,
        matched: chosen.length,
        nextOffset: null,
        elapsedMs: 5,
        recipe: 1,
      },
    });
  });
  await context.route('**/api/fork/framing**', (route) => route.fulfill({ json: { items: [], nextOffset: null } }));
  await page.goto(Route.explore());
  await expect(page.getByTestId('explore-photography')).toHaveAttribute('href', Route.photography());
  await expect(page.getByTestId('research-photos')).toHaveCount(0);
  expect(queries).toHaveLength(0);
  await page.getByTestId('explore-photography').click();
  await expect(page).toHaveURL(Route.photography());
  await expect(page.getByTestId('review-analysis')).toBeVisible();
  expect(queries).toHaveLength(0);
  await page.getByTestId('review-analysis').click();
  await expect(page.getByRole('heading', { name: 'photography_research.title' })).toBeVisible();
  await expect(page.getByTestId('research-photos').locator('article')).toHaveCount(2);
  await page.getByTestId('research-cell').first().click();
  await expect(page.getByTestId('research-photos').locator('article')).toHaveCount(1);
  expect(queries.at(-1)?.selection).toEqual([{ field: 'focal', bucket: '2' }]);
  await page.getByTestId('research-photos').getByRole('button', { name: 'photography_research.open_photo' }).click();
  await expect(page.locator('#immich-asset-viewer')).toBeVisible();
  await app.viewer.openDetailPanel();
  await expect(app.viewer.rating.getByRole('radio', { checked: true })).toHaveValue('3');
  await app.viewer.rating.getByTestId('star').nth(3).click();
  await expect.poll(() => api.updateAsset.calls).toContainEqual({ params: { id: assets[0].id }, body: { rating: 4 } });
  expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: assets[0].id }, body: { rating: 4 } });
  await expect(app.viewer.rating.getByRole('radio', { checked: true })).toHaveValue('4');
  await app.viewer.favoriteButton.click();
  await expect
    .poll(() => api.updateAsset.calls)
    .toContainEqual({ params: { id: assets[0].id }, body: { isFavorite: true } });
  expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: assets[0].id }, body: { isFavorite: true } });
  await expect(app.viewer.unfavoriteButton).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.locator('#immich-asset-viewer')).toHaveCount(0);
  await expect(page.getByTestId('research-photos').locator('article')).toHaveCount(1);
  expect(queries.at(-1)?.selection).toEqual([{ field: 'focal', bucket: '2' }]);
  await page.getByRole('button', { name: 'photography_research.cross', exact: true }).click();
  await page.getByTestId('research-y').selectOption('subjectArea');
  await expect.poll(() => queries.at(-1)?.y).toBe('subjectArea');
  await page.getByTestId('research-x').selectOption('equivalentFocal');
  await expect(page.getByTestId('research-cell')).toContainText('photography_research.missing');
  await page.screenshot({ path: '../.cache/web/research-desktop.png', fullPage: true });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  await expect(page.getByTestId('research-photos').locator('article')).toHaveCount(2);
  await expect
    .poll(async () => {
      const box = await page.getByRole('navigation', { name: 'primary' }).boundingBox();
      return box ? box.x + box.width : 0;
    })
    .toBeLessThanOrEqual(5);
  const heading = page.getByRole('heading', { name: 'photography_research.title' });
  await heading.scrollIntoViewIfNeeded();
  const bounds = await heading.boundingBox();
  expect(bounds?.x).toBeGreaterThanOrEqual(0);
  expect((bounds?.x ?? 0) + (bounds?.width ?? 0)).toBeLessThanOrEqual(390);
  await page.screenshot({ path: '../.cache/web/research-mobile.png', fullPage: true });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

test('empty photography account shows real zero coverage without placeholder photographs', async ({
  page,
  context,
  api,
}) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await context.route('**/api/fork/photography/**', (route) =>
    route.fulfill({
      json: route.request().url().endsWith('/fields')
        ? fields
        : {
            facets: {},
            total: 0,
            valid: 0,
            missingX: 0,
            missingY: 0,
            cells: [],
            photos: [],
            matched: 0,
            nextOffset: null,
            elapsedMs: 1,
            recipe: 1,
          },
    }),
  );
  await page.goto(Route.photography('analysis'));
  await expect(page.getByTestId('research-photos').locator('article')).toHaveCount(0);
  await expect(page.getByText('nothing_here_yet')).toBeVisible();
});
