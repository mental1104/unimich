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
    if (route.request().url().endsWith('/gear')) return route.fulfill({ json: { revision: 'r', cameras: [] } });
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
  await context.route('**/api/fork/search/explore', (route) => route.fulfill({ json: { themes: {} } }));
  await page.goto(Route.explore());
  await expect(page.getByTestId('explore-rediscover')).toBeVisible();
  await expect(page.getByTestId('research-photos')).toHaveCount(0);
  expect(queries).toHaveLength(0);
  await page.locator('a[href="/studio"]').first().click();
  await page.getByTestId('studio-analysis').click();
  await expect(page).toHaveURL(Route.photography());
  await expect(page.getByTestId('review-analysis')).toBeVisible();
  await expect(page.getByTestId('enroll')).toBeVisible();
  expect(queries).toHaveLength(0);
  await context.route('**/api/fork/photography/gear', (route) =>
    route.fulfill({ json: { revision: 'r', cameras: [{ model: 'Alpha' }] } }),
  );
  await context.route('**/api/fork/photography/report', (route) =>
    route.fulfill({ json: { revision: 'r', reports: {} } }),
  );
  await page.getByTestId('review-analysis').click();
  await page.getByTestId('advanced').click();
  await expect(page.getByRole('heading', { name: 'photography_research.title' })).toBeVisible();
  await expect(page.getByTestId('archive-example').locator('img')).toHaveCount(1);
  await expect(page.getByTestId('research-photos')).toHaveCount(0);
  await page.getByTestId('research-cell').first().click();
  await expect(page.getByTestId('archive-example').locator('img')).toHaveCount(1);
  expect(queries.at(-1)?.selection).toEqual([{ field: 'focal', bucket: '2' }]);
  await page.getByTestId('archive-example').getByRole('button', { name: 'photography_research.open_photo' }).click();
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
  await expect(page.getByTestId('archive-example').locator('img')).toHaveCount(1);
  expect(queries.at(-1)?.selection).toEqual([{ field: 'focal', bucket: '2' }]);
  await page.getByTestId('archive-custom').click();
  await page.getByRole('button', { name: 'photography_research.cross', exact: true }).click();
  await page.getByTestId('research-y').selectOption('subjectArea');
  await expect.poll(() => queries.at(-1)?.y).toBe('subjectArea');
  await page.getByTestId('research-x').selectOption('equivalentFocal');
  await expect(page.getByTestId('research-cell')).toContainText('photography_research.missing');
  await page.screenshot({ path: '../.cache/web/research-desktop.png', fullPage: true });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  await page.getByTestId('advanced').click();
  await expect(page.getByTestId('archive-example').locator('img')).toHaveCount(1);
  await expect(page.getByTestId('research-photos')).toHaveCount(0);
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
  await context.route('**/api/fork/photography/gear', (route) =>
    route.fulfill({ json: { revision: 'r', cameras: [{ model: 'Alpha' }] } }),
  );
  await context.route('**/api/fork/photography/report', (route) =>
    route.fulfill({ json: { revision: 'r', reports: {} } }),
  );
  await page.goto(Route.photography('analysis'));
  await page.getByTestId('advanced').click();
  await expect(page.getByTestId('research-photos').locator('article')).toHaveCount(0);
  await expect(page.getByText('nothing_here_yet')).toBeVisible();
});

test('archive scopes, saved comparisons and spatial heatmap use matching photos', async ({ page, context, api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const queries: ResearchQuery[] = [];
  const axes = ['subjectX', 'subjectY'].map((id) => ({
    id,
    group: 'composition',
    version: 1,
    unit: '%',
    source: 'review',
    edges: [0, 50],
  }));
  await context.route('**/api/fork/photography/**', (route) => {
    if (route.request().url().endsWith('/fields')) return route.fulfill({ json: [...fields, ...axes] });
    const q = route.request().postDataJSON() as ResearchQuery;
    queries.push(q);
    const total = q.filters.some((f) => f.field === 'favorite') ? 3 : 8;
    return route.fulfill({
      json: {
        facets: { year: { 2025: total }, camera: { Alpha: total } },
        total,
        valid: total,
        missingX: 0,
        missingY: 0,
        cells: [{ x: '1', y: q.y ? '0' : '', count: total }],
        matched: total,
        photos: [],
        nextOffset: null,
        elapsedMs: 1,
        recipe: 1,
      },
    });
  });
  await context.route('**/api/fork/photography/gear', (route) =>
    route.fulfill({ json: { revision: 'r', cameras: [{ model: 'Alpha' }] } }),
  );
  await context.route('**/api/fork/photography/report', (route) =>
    route.fulfill({ json: { revision: 'r', reports: {} } }),
  );
  await page.goto(Route.photography('analysis'));
  await page.getByTestId('advanced').click();
  await expect(page.getByTestId('archive-years')).toContainText('2025');
  expect(queries[0]).toMatchObject({ from: '', to: '', filters: [] });
  await page.getByTestId('scope-').click();
  await page.getByTestId('period-month').click();
  const dates = await page
    .locator('input[type=date]')
    .evaluateAll((nodes) => nodes.map((node) => (node as HTMLInputElement).value));
  expect(Date.parse(dates[1]) - Date.parse(dates[0])).toEqual(29 * 86_400_000);
  await page.locator('input[type=date]').first().fill('2025-03-10');
  await page.locator('input[type=date]').last().fill('2025-03-07');
  const apply = page.getByRole('button', { name: 'photography_research.apply' });
  await expect(apply).toBeDisabled();
  await page.locator('input[type=date]').last().fill('2025-03-10');
  await page.getByTestId('filter-camera').selectOption('Alpha');
  await apply.click();
  await expect.poll(() => queries.at(-1)?.from).toEqual('2025-03-10');
  expect(queries.at(-1)).toMatchObject({ to: '2025-03-10', filters: [{ field: 'camera', bucket: 'Alpha' }] });
  await page.getByTestId('archive-compare').click();
  await expect(page.getByTestId('research-cell')).toContainText('3 · 100.0%');
  expect(queries.at(-1)).toMatchObject({ filters: [{ field: 'favorite', bucket: 'yes' }] });
  await page.getByTestId('samples-B').click();
  await expect(page.getByRole('heading', { name: 'photography_research.photos · 3' })).toBeVisible();
  await page.getByText('photography_research.saved', { exact: false }).click();
  await page.getByPlaceholder('photography_research.study_name').fill('Example');
  await page.getByRole('button', { name: 'photography_research.save_local' }).click();
  await page.reload();
  await page.getByTestId('advanced').click();
  await page.getByText('photography_research.saved', { exact: false }).click();
  await page.getByRole('button', { name: 'Example', exact: true }).click();
  await expect(page.getByTestId('scope-A')).toContainText('Alpha');
  await expect(page.getByTestId('scope-B')).toContainText('photography_research.liked');
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByTestId('archive-visual').click();
  await expect(page.getByRole('table')).toBeVisible();
  await page.getByLabel('photography_research.scale').selectOption('row');
  await expect(page.getByTestId('research-cell')).toContainText('100.0%');
  await page.getByTestId('research-cell').click();
  await expect
    .poll(() => queries.at(-1)?.selection)
    .toEqual([
      { field: 'subjectX', bucket: '1' },
      { field: 'subjectY', bucket: '0' },
    ]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

test('camera insights require explicit registration and never enroll new models', async ({ page, context, api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.setViewportSize({ width: 390, height: 844 });
  let gear = { revision: '', cameras: [] as { model: string }[] };
  const calls: string[] = [];
  const counts = { total: 42, favorites: 21, rated: 20, high: 15 };
  await context.route('**/api/fork/photography/**', (route) => {
    const path = route.request().url().split('/').at(-1)!;
    calls.push(path);
    if (path === 'gear') {
      if (route.request().method() === 'PUT') {
        const body = route.request().postDataJSON();
        expect(body.revision).toBe(gear.revision);
        gear = { revision: gear.revision + '1', cameras: body.cameras };
      }
      return route.fulfill({ json: gear });
    }
    if (path === 'candidates')
      return route.fulfill({
        json: ['Camera', 'Old phone'].map((model) => ({
          model,
          lenses: ['Zoom'],
          count: 42,
          first: '2024-01-01',
          last: '2025-01-01',
        })),
      });
    if (path === 'fields') return route.fulfill({ json: fields });
    if (path === 'query') {
      expect(route.request().postDataJSON()).toMatchObject({
        x: 'focal',
        selection: [{ field: 'focal', bucket: '2' }],
      });
      return route.fulfill({
        json: {
          facets: {},
          total: 42,
          valid: 42,
          missingX: 0,
          missingY: 0,
          cells: [],
          photos: [],
          matched: 0,
          nextOffset: null,
          elapsedMs: 1,
          recipe: 1,
        },
      });
    }
    if (path === 'report')
      return route.fulfill({
        json: {
          revision: gear.revision,
          reports: {
            Camera: {
              years: {
                2025: { days: { '2025-01-01': true }, rows: { camera: { Camera: counts }, focal: { 2: counts } } },
              },
            },
          },
        },
      });
    return route.abort();
  });
  await page.goto(Route.photography('analysis'));
  await expect(page.getByTestId('enroll')).toBeVisible();
  expect(calls).toEqual(['gear']);
  await page.getByTestId('enroll').click();
  const camera = page.getByRole('checkbox', { name: /Camera/ });
  await expect(camera).not.toBeChecked();
  await expect(page.getByTestId('save-gear')).toBeDisabled();
  await camera.check();
  await page.locator('summary').filter({ hasText: 'gear.options' }).click();
  await page.getByLabel('gear.alias').fill('Studio');
  await page.getByRole('checkbox', { name: 'Zoom' }).check();
  await page.getByTestId('save-gear').click();
  await expect(page.getByRole('option', { name: 'Studio' })).toHaveCount(1);
  expect(gear.cameras).toEqual([expect.objectContaining({ model: 'Camera', exclude: ['Zoom'], name: 'Studio' })]);
  await expect(page.getByText('75%', { exact: true }).first()).toBeVisible();
  await page.reload();
  await expect(page.getByText('50%', { exact: true }).first()).toBeVisible();
  await expect(page.getByTestId('report-group')).toHaveAttribute('href', /^\/search\?photography=/);
  await expect(page.getByTestId('research-photos')).toHaveCount(0);
  await page.getByTestId('manage').click();
  await expect(page.getByRole('checkbox', { name: /Old phone/ })).not.toBeChecked();
  await camera.uncheck();
  await page.getByTestId('save-gear').click();
  await expect(page.getByTestId('enroll')).toBeVisible();
  expect(gear.cameras).toEqual([]);
});

test('one chart at a time, normalized favorites, spatial evidence and one example per group', async ({
  page,
  context,
  data,
  api,
}) => {
  // 窄屏下详情栏会覆盖工具栏，隔离此前用例保存的侧栏偏好。
  await page.addInitScript(() => {
    if (location.protocol.startsWith('http')) localStorage.removeItem('asset-viewer-state');
  });
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const assets = [
    factory.asset({ width: 1200, height: 800, exifInfo: { focalLength: 40 } }),
    factory.asset({ width: 1200, height: 800 }),
  ];
  data.addAssets(assets);
  const c = { total: 40, rated: 10, high: 6, favorites: 10 },
    d = { ...c, total: 60, favorites: 10 };
  const rows = {
    camera: { Body: { ...c, total: 100, favorites: 20 } },
    focal: { 1: c, 2: d },
    aperture: { 1: d, 2: c },
    iso: { 0: c, 1: d },
    shutter: { 1: c },
    hour: { '08': c },
    position: { '7:2': c },
    placement: {
      bottomCenter: d,
      bottomRight: { ...c, total: 35, favorites: 8 },
      transition: { ...c, total: 5, favorites: 2 },
    },
    placementSpace: { 'bottomCenter:marginRight': c, 'bottomCenter:balanced': { ...c, total: 20, favorites: 0 } },
    thirdLeft: { near: c, topLeft: d },
    thirdLeftSpace: { 'topLeft:marginRight': c, 'topLeft:balanced': { ...c, total: 20, favorites: 0 } },
    thirdRight: {
      topRight: { ...c, total: 30, favorites: 6 },
      both: { ...c, total: 10, favorites: 2 },
      near: { ...d, favorites: 12 },
    },
    thirdTop: { line: d },
    thirdBottom: { far: d },
    coverage: { __valid: d, '7:2': c, '6:2': c },
    outlineCross: { 0: c },
    marginLeft: { 1: c },
    outlineLine: { 0: c },
    subjectArea: { 0: { ...d, total: 9999 }, 6: { total: 1, favorites: 0, rated: 0, high: 0 } },
    thirdsLine: { 1: c },
    thirds: { 1: c },
    light: { bright: c, dark: d },
    subjectDelta: { 1: c },
  };
  const point = { x: 0.72, y: 0.29 },
    queries: ResearchQuery[] = [];
  await context.route('**/api/fork/framing/subjects/*', (route) =>
    route.fulfill({
      json: {
        id: route.request().url().split('/').at(-1),
        version: 'v',
        review: {
          picks: [0],
          bands: [],
          objects: [{ ...point, delta: -23, outline: [point, { x: 0.66, y: 0.58 }, { x: 0.81, y: 0.56 }] }],
        },
      },
    }),
  );
  const sourceRows = Object.entries(rows);
  for (const prefix of ['portrait/all/all/', 'portrait/waist/all/', 'portrait/full/all/', 'portrait/waist/2/']) {
    for (const [key, values] of sourceRows) Object.assign(rows, { [prefix + key]: values });
  }
  Object.assign(rows, {
    'portrait/group/all/portraitLayout': { pointBR: d },
    'portrait/group/all/portraitPattern': { pointLow: c, pointNatural: d },
    'portrait/full/all/portraitLayout': { axisLeft: d, axisCenter: c },
    'portrait/full/all/portraitJoint': { axisLeftOn: c },
    'portrait/full/all/portraitLesson': { axisGap: d },
  });
  await context.route('**/api/fork/framing/*', (route) =>
    route.fulfill({
      json: {
        id: route.request().url().split('/').at(-1),
        portraitGuide: {
          layout: 'axisCenter',
          target: { x: 0.48, y: 0.45 },
          reference: { x: 0.5, y: 0.5 },
          body: { from: { x: 0.45, y: 0.3 }, to: { x: 0.51, y: 0.62 } },
        },
      },
    }),
  );
  let generating = true;
  await context.route('**/api/fork/photography/**', (route) => {
    const path = route.request().url().split('/').at(-1);
    if (path === 'gear') return route.fulfill({ json: { revision: 'v', cameras: [{ model: 'Body' }] } });
    if (path === 'report' && generating) {
      generating = false;
      return route.fulfill({ status: 202, json: { pending: true } });
    }
    if (path === 'report')
      return route.fulfill({ json: { revision: 'v', reports: { Body: { years: { 2026: { days: {}, rows } } } } } });
    if (path === 'fields')
      return route.fulfill({
        json: [
          ...['placement', 'thirdLeft', 'thirdRight', 'thirdTop', 'thirdBottom'].map((id) => ({
            id,
            group: 'composition',
            source: 'review',
            version: 1,
          })),
          ...fields.map((f) => (f.id === 'subjectArea' ? { ...f, edges: [0, 10, 20, 30, 40, 50, 60, 70, 80, 90] } : f)),
          ...[
            'iso',
            'shutter',
            'thirds',
            'thirdsLine',
            'subjectDelta',
            'outlineCross',
            'outlineLine',
            'marginLeft',
          ].map((id) => ({
            id,
            edges: id === 'iso' ? [0, 100, 200] : [0, 5, 10],
          })),
        ],
      });
    const q = route.request().postDataJSON() as ResearchQuery;
    queries.push(q);
    const fav = q.filters.find((f) => f.field === 'favorite')?.bucket;
    if (q.portraitSummary && q.filters.some((f) => f.bucket === 'full'))
      return route.fulfill({
        json: {
          covers: { axisLeft: { id: assets[1].id, version: 'v' }, axisCenter: { id: assets[0].id, version: 'v' } },
          facets: {
            portraitLayout: { axisLeft: 60, axisCenter: 40 },
            portraitLesson: { axisGap: 60 },
            portraitJoint: { axisLeftOn: 40 },
            portraitZone: { farLeft: 5, heat33: 8, grid4: 8, gold0: 8 },
            portraitLens: { Zoom: 100 },
            focalRange: { 73: 5, 155: 8, 200: 1 },
          },
          photos: [],
        },
      });
    const center = q.filters.some((f) => f.bucket === 'axisCenter');
    return route.fulfill({
      json: {
        facets: {},
        total: 10_000,
        valid: 10_000,
        missingX: 0,
        missingY: 0,
        cells: [],
        nextOffset: null,
        elapsedMs: 1,
        recipe: 1,
        matched: q.x === 'iso' ? 40 : 1,
        photos: [
          ...((q.x === 'iso' && !fav) || q.x === 'portraitLayout'
            ? [{ id: assets[center ? 0 : 1].id, x: 100, version: 'v' }]
            : []),
          {
            id: assets[
              center ||
              fav === 'yes' ||
              q.filters.some((f) => f.field === 'scene') ||
              q.filters.some((f) => f.field === 'rating')
                ? 1
                : 0
            ].id,
            scene: 'one',
            version: 'v',
            x: ['placement', 'thirdLeft', 'thirdRight', 'thirdTop', 'thirdBottom'].includes(q.x)
              ? q.filters.some((f) => f.field === 'scene')
                ? 'bottomRight'
                : (q.filters.find((f) => f.field === q.x)?.bucket ?? q.selection[0]?.bucket)
              : q.x === 'subjectDelta'
                ? -23
                : 5.33,
            evidence: {
              portraitGuide:
                q.x === 'portraitLayout'
                  ? {
                      point: true,
                      layout: 'pointBR',
                      target: { x: 0.67, y: 0.65 },
                      reference: { x: 2 / 3, y: 2 / 3 },
                      body: { from: { x: 0.62, y: 0.5 }, to: { x: 0.72, y: 0.8 } },
                    }
                  : undefined,
              anchor: point,
              subject: point,
              review: true,
              outlines: [
                [
                  { x: 0.6, y: 0.2 },
                  { x: 0.8, y: 0.2 },
                  { x: 0.7, y: 0.4 },
                ],
              ],
              guide: { from: point, to: { x: 2 / 3, y: 1 / 3 } },
            },
          },
        ],
      },
    });
  });
  // 首次打开光影页就会加载同一张样片，提前注册竖图，避免复用横图缩略图。
  await page.route('**/api/assets/*/thumbnail**', (route) =>
    route.fulfill({
      contentType: 'image/svg+xml',
      body: '<svg xmlns="http://www.w3.org/2000/svg" width="600" height="900"><rect width="600" height="900" fill="teal"/></svg>',
    }),
  );
  await page.goto(Route.explore('lighting'));
  await expect(page.getByTestId('distribution')).toHaveAttribute('data-field', 'light');
  await expect(page.getByTestId('samples').getByTestId('evidence')).toHaveCount(1);
  await expect(page.getByTestId('review-tile')).toHaveCount(0);
  await page.goto(Route.photography());
  await expect(page.getByTestId('portrait-study')).toBeVisible();
  await expect(page.getByTestId('review-subjects')).toBeVisible();
  await expect(page.getByTestId('third-lines')).toHaveCount(0);
  await page.getByTestId('shot-waist').click();
  await page.getByTestId('portrait-focal').selectOption('2');
  await expect
    .poll(() => queries.at(-1)?.filters)
    .toEqual([
      { field: 'topic', bucket: 'portrait' },
      { field: 'shot', bucket: 'waist' },
      { field: 'focal', bucket: '2' },
      { field: 'placement', bucket: 'bottomCenter' },
    ]);
  await expect(page.getByTestId('sample-focal')).toHaveText('40 mm');
  await page.getByTestId('shot-group').click();
  await page.getByTestId('zone-lines').click();
  await expect(page.getByTestId('layout-pointLow')).toHaveAttribute('href', /pointLow/);
  await page.getByTestId('zone-precision').click();
  await expect(page.getByTestId('layout-pointNatural')).toHaveAttribute('href', /pointNatural/);
  await page.getByTestId('shot-full').click();
  const hero = page.getByTestId('portrait-cover');
  await expect(hero).toBeVisible();
  await expect(page.getByTestId('portrait-stats')).toHaveCount(0);
  const oldSrc = await hero.locator('img').last().getAttribute('src');
  const oldSeed = queries.at(-1)?.seed;
  await page.getByTestId('portrait-shuffle').click();
  await expect(hero).toBeVisible();
  const src = await hero.locator('img').last().getAttribute('src');
  expect(src).not.toBe(oldSrc);
  const seed = queries.at(-1)?.seed;
  expect(seed).toBeTruthy();
  expect(seed).not.toBe(oldSeed);
  await hero.click();
  await expect(page.getByTestId('portrait-frame').locator('img').first()).toHaveAttribute('src', src!);
  expect(queries.at(-1)).toMatchObject({ seed, sort: 'random' });
  await expect(page.getByTestId('layout-farLeft')).toHaveAttribute('href', /farLeft/);
  await expect(page.getByTestId('layout-axisLeft')).toHaveAttribute('href', /forkPlacement.*axisLeft/);
  const reviewUrl = page.url();
  await page.getByTestId('layout-farLeft').click();
  await expect(page).toHaveURL(/search.*farLeft/);
  await expect
    .poll(() => api.searchAssets.calls.map((c) => c.body.filter))
    .toContainEqual(expect.objectContaining({ forkPlacement: { in: ['farLeft'] }, forkShot: { in: ['full'] } }));
  await page.getByRole('button', { name: 'close', exact: true }).first().click();
  await expect(page).toHaveURL(reviewUrl);
  await expect(page.getByTestId('shot-full')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByTestId('portrait-frame').locator('img').first()).toHaveAttribute('src', src!);
  await page.goForward();
  await expect(page).toHaveURL(/search.*farLeft/);
  await page.goBack();
  await expect(page.getByTestId('portrait-frame')).toBeVisible();
  await page.getByText('photoStudy.backCase').click();
  await expect(hero.locator('img').last()).toHaveAttribute('src', src!);
  await hero.click();
  const film = page.getByTestId('portrait-film').getByRole('button');
  await film.nth(1).click();
  await expect(page.getByTestId('portrait-bounds')).toBeVisible();
  await expect
    .poll(() =>
      page.getByTestId('portrait-frame').evaluate((el) => {
        const frame = el.getBoundingClientRect(),
          img = el.querySelector('img')!.getBoundingClientRect();
        return (
          img.height > 0 &&
          img.width < img.height &&
          img.top >= frame.top - 1 &&
          img.bottom <= frame.bottom + 1 &&
          img.bottom <= document.querySelector('[data-testid="portrait-film"]')!.getBoundingClientRect().top
        );
      }),
    )
    .toBe(true);
  await page.getByTestId('evidence').click();
  await expect(page.locator('#immich-asset-viewer')).toBeVisible();
  const toggle = page.getByTestId('viewer-thirds');
  await expect(toggle).toBeInViewport({ ratio: 1 });
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  const overlay = page.locator('#immich-asset-viewer').getByTestId('portrait-distances');
  await expect(overlay).toBeVisible();
  await expect(page.locator('#immich-asset-viewer').getByTestId('portrait-readout')).toContainText('1.7%');
  await toggle.click();
  await expect(overlay).toHaveCount(0);
  await page.goBack();
  await expect(page.locator('#immich-asset-viewer')).toHaveCount(0);
  await expect(film.nth(1)).toHaveAttribute('aria-pressed', 'true');
  await page.goForward();
  await expect(overlay).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.locator('#immich-asset-viewer')).toHaveCount(0);
  await expect(film.nth(1)).toHaveAttribute('aria-pressed', 'true');
  await film.first().dblclick();
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('#immich-asset-viewer').getByTestId('portrait-readout')).toContainText('2.0%');
  await expect(page.locator('#immich-asset-viewer')).toBeVisible();
  await page.keyboard.press('Escape');
  const expand = page.getByRole('button', { name: 'photoStudy.expand' });
  await expand.click();
  const fullscreen = page.getByTestId('portrait-fullscreen');
  await expect(fullscreen).toBeVisible();
  // 检查顶栏和侧栏位置的真实命中元素，仅检查浮层尺寸不能发现遮挡。
  await expect
    .poll(() =>
      fullscreen.evaluate((el) =>
        [
          [5, 5],
          [5, innerHeight / 2],
          [innerWidth - 5, 5],
        ].every(([x, y]) => el.contains(document.elementFromPoint(x, y))),
      ),
    )
    .toBe(true);
  await fullscreen.getByRole('button', { name: 'previous', exact: true }).click();
  await fullscreen.getByTestId('evidence').click();
  await expect(page.locator('#immich-asset-viewer')).toBeVisible();
  await expect(fullscreen).toBeHidden();
  await page.keyboard.press('Escape');
  await expect(fullscreen).toBeVisible();
  await fullscreen.getByRole('button', { name: 'close', exact: true }).click();
  await expect(film.nth(1)).toHaveAttribute('aria-pressed', 'true');
  await expand.click();
  await page.keyboard.press('Escape');
  await expect(fullscreen).toHaveCount(0);
  await page.getByTestId('zone-heat').click();
  await expect(page.getByTestId('layout-heat33')).toHaveAttribute('href', /heat33/);
  await page.getByTestId('review-lighting').click();
  await expect(page).toHaveURL(/theme=lighting/);
  await page.goBack();
  await expect(page.getByTestId('zone-heat')).toHaveAttribute('aria-pressed', 'true');
  await expect(film.nth(1)).toHaveAttribute('aria-pressed', 'true');
  await page.getByTestId('zone-standings').click();
  await page.locator('summary').filter({ hasText: 'photoStudy.zoom' }).click();
  await page.getByLabel('photoStudy.allLenses').selectOption('Zoom');
  const exact = page.getByLabel('photoStudy.exact');
  await expect(page.getByTestId('layout-axisLeft')).toHaveAttribute('href', /Zoom/);
  const count = () => queries.filter((q) => q.portraitSummary && q.filters.some((f) => f.bucket === '155:155')).length;
  await exact.selectOption('155');
  await expect
    .poll(() => queries.at(-1)?.filters)
    .toEqual(
      expect.arrayContaining([
        { field: 'lens', bucket: 'Zoom' },
        { field: 'focalRange', bucket: '155:155' },
      ]),
    );
  await page.getByRole('spinbutton', { name: 'photoStudy.minZoom' }).fill('105');
  await page.getByRole('spinbutton', { name: 'photoStudy.maxZoom' }).fill('180');
  await page.getByText('photoStudy.applyZoom').click();
  await expect(page.getByTestId('layout-axisLeftOn')).toHaveAttribute('href', /axisLeftOn/);
  await expect(page.getByTestId('layout-axisLeftOn')).toHaveAttribute('href', /105/);
  await expect(page.getByTestId('layout-axisLeftOn')).toHaveAttribute('href', /180/);
  await expect(page.getByTestId('layout-axisLeftOn')).toHaveAttribute('href', /Zoom/);
  await page.getByTestId('layout-axisLeftOn').click();
  await expect(page).toHaveURL(/search.*axisLeftOn/);
  await page.goBack();
  await expect(page.getByTestId('layout-axisLeftOn')).toHaveAttribute('href', /105.*180/);
  await expect(page.getByLabel('photoStudy.allLenses')).toHaveValue('Zoom');
  await expect(page.getByRole('spinbutton', { name: 'photoStudy.maxZoom' })).toHaveValue('180');
  await exact.selectOption('155');
  await expect(page.getByTestId('layout-axisLeftOn')).toHaveAttribute('href', /155/);
  expect(count()).toBe(1);
  await page.getByText('photoStudy.reviewCases').click();
  await expect(page.getByTestId('layout-axisGap')).toHaveAttribute('href', /photography=.*portraitLesson.*axisGap/);
  await expect(page.getByText('photoStudy.axisGapTip')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(hero).toBeVisible();
  await page.goForward();
  await expect(page.getByTestId('layout-axisGap')).toBeVisible();
  await page.goto(Route.photography('analysis'));
  const chart = page.getByTestId('distribution');
  await expect(chart).toHaveCount(1);
  await page.getByRole('button', { name: 'gear.equipment', exact: true }).click();
  await page.getByTestId('metric-iso').click();
  await page.getByRole('button', { name: 'photoStudy.overlay', exact: true }).click();
  await expect(chart).toContainText('60% / ♥ 50%');
  await expect(page.getByText('photoStudy.shares')).toBeVisible();
  await chart.getByRole('button').first().hover();
  await expect(chart.getByRole('tooltip')).toContainText('40%');
  await chart.getByRole('button').first().click();
  await expect.poll(() => queries.at(-1)?.selection).toEqual([{ field: 'iso', bucket: '0' }]);
  const samples = page.getByTestId('samples');
  await expect(samples.getByTestId('evidence')).toHaveCount(1);
  await expect(samples.getByRole('button', { name: 'next', exact: true })).toHaveCount(0);
  expect(queries.at(-1)).toMatchObject({ limit: 1, sort: 'typical' });
  const url = await page.getByTestId('report-group').getAttribute('href');
  expect(JSON.parse(new URL(url!, page.url()).searchParams.get('photography')!)).toMatchObject({
    selection: [{ field: 'iso', bucket: '0' }],
  });
  await page.getByRole('button', { name: 'photoStudy.favorites', exact: true }).click();
  await expect(chart.getByRole('button').first()).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByTestId('liked-count')).toContainText('10');
  await page.getByRole('button', { name: 'photoStudy.all', exact: true }).click();
  await page.getByTestId('metric-shutter').click();
  await expect(chart).toHaveAttribute('data-field', 'shutter');
  await page.getByTestId('metric-hour').click();
  await expect(chart.getByRole('button')).toHaveCount(24);
  await page.getByRole('button', { name: 'gear.visual', exact: true }).click();
  await expect(chart).toHaveAttribute('data-field', 'placement');
  await expect(page.getByTestId('third-space')).toContainText('66.7%');
  await expect(page.getByTestId('third-map').getByRole('button')).toHaveCount(9);
  await expect(page.getByTestId('place-bottomCenter')).toHaveAttribute('title', /60 \/ 100/);
  await expect(page.getByTestId('portrait-search')).toHaveAttribute('href', /forkPlacement/);
  await expect(page.getByTestId('scene-review')).toHaveCount(0);
  await expect(page.getByTestId('third-guides')).toHaveCount(1);
  await page.getByRole('button', { name: 'photoStudy.taste' }).click();
  await expect(page.getByTestId('third-map')).toHaveCount(2);
  await expect(page.getByTestId('third-insight')).toContainText('photoStudy.less');
  await expect(page.getByTestId('samples')).toHaveCount(0);
  await page.getByRole('button', { name: 'photoStudy.stars' }).click();
  await expect(page.getByTestId('third-map')).toHaveCount(2);
  await page.getByRole('button', { name: 'photoStudy.habit' }).click();
  for (const key of ['bottomRight', 'transition', 'bottomCenter']) {
    await page.getByTestId('place-' + key).click();
    await expect.poll(() => queries.at(-1)?.filters).toContainEqual({ field: 'placement', bucket: key });
  }
  await expect(page.getByTestId('third-guides')).toHaveCount(1);
  await expect(page.getByTestId('report-group')).toHaveAttribute('href', /^\/search\?photography=/);
  await expect(page.getByTestId('research-photos')).toHaveCount(0);
  await page.getByRole('button', { name: /photoStudy.precise/ }).click();
  await expect(page.getByTestId('third-margin')).toHaveCount(2);
  await page.getByTestId('third-lines').getByRole('button').last().click();
  await expect.poll(() => queries.at(-1)?.filters).toContainEqual({ field: 'thirdBottom', bucket: 'far' });
  await expect(page.getByTestId('third-gap')).toHaveCount(1);
  await expect(page.getByTestId('report-group')).toHaveAttribute('href', /^\/search\?photography=/);
  await expect(page.getByTestId('research-photos')).toHaveCount(0);
  await expect(chart).toHaveAttribute('data-field', 'thirdBottom');
  await page.getByTestId('metric-coverage').click();
  await expect(chart).toHaveAttribute('data-field', 'coverage');
  await expect(chart.getByRole('button')).toHaveCount(100);
  await chart.getByRole('button').nth(27).click();
  await expect(chart).toContainText('66.7%');
  await expect.poll(() => queries.at(-1)?.selection).toEqual([{ field: 'coverage', bucket: '7:2' }]);
  await expect(page.getByTestId('subject-outline')).toHaveCount(1);
  await expect(page.getByTestId('covered-cell')).toHaveCount(1);
  await expect(page.getByTestId('guides').locator('circle')).toHaveCount(0);
  await expect(page.getByTestId('report-group')).toHaveAttribute('href', /^\/search\?photography=/);
  await expect(page.getByTestId('research-photos')).toHaveCount(0);
  await page.getByTestId('metric-outlineCross').click();
  await expect(page.getByTestId('outline-gap')).toHaveCount(1);
  await page.getByTestId('metric-marginLeft').click();
  await expect(page.getByTestId('subject-outline')).toHaveCount(1);
  await page.getByRole('button', { name: 'gear.landmarks' }).click();
  await expect
    .poll(() => queries.at(-1)?.selection)
    .toEqual([
      { field: 'subjectX', bucket: '7' },
      { field: 'subjectY', bucket: '2' },
    ]);
  await page.getByTestId('metric-subjectArea').click();
  const tiny = chart.getByRole('button').nth(6);
  await tiny.getByText('60%', { exact: true }).click();
  await expect(tiny).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(() => queries.at(-1)?.selection).toEqual([{ field: 'subjectArea', bucket: '6' }]);
  await expect(chart).toContainText('<0.1%');
  await expect(page.getByTestId('report-group')).toHaveAttribute('href', /^\/search\?photography=/);
  await expect(page.getByTestId('research-photos')).toHaveCount(0);
  await expect(tiny).toHaveAttribute('aria-pressed', 'true');
  await page.getByRole('button', { name: 'photoStudy.favorites', exact: true }).click();
  await expect(page.getByText('photoStudy.emptyLikes')).toBeVisible();
  await page.getByRole('button', { name: 'photoStudy.all', exact: true }).click();
  await expect(tiny).toHaveAttribute('aria-pressed', 'true');
  await chart.getByRole('button').nth(7).click();
  await expect(page.getByText('photoStudy.emptyBin')).toBeVisible();
  await expect(page.getByTestId('report-group')).toHaveCount(0);
  await tiny.click({ position: { x: 10, y: 12 } });
  await expect(page.getByTestId('report-group')).toBeVisible();
  await expect(page.getByTestId('metric-thirdsLine')).toHaveText('photoStudy.thirdsLine');
  await expect(page.getByTestId('metric-thirdsLine')).toHaveAttribute(
    'title',
    'photography_research.fields.thirdsLine',
  );
  await page.getByTestId('metric-thirdsLine').click();
  await expect(page.getByTestId('guides').locator('line')).toHaveCount(1);
  await expect(page.getByTestId('samples')).toContainText('photoStudy.right →5.3%');
  await page.getByTestId('evidence').hover();
  await page.mouse.down();
  await expect(page.getByTestId('guides')).toHaveCount(0);
  await page.mouse.up();
  await expect(page.getByTestId('guides')).toHaveCount(1);
  await page.getByTestId('metric-thirds').click();
  await expect(page.getByTestId('guides').locator('line')).toHaveCount(2);
  await page.getByRole('button', { name: 'gear.visual', exact: true }).click();
  await page.getByTestId('metric-subjectDelta').click();
  await expect(page.getByTestId('outline')).toHaveCount(1);
  await page.getByRole('button', { name: 'photoStudy.map', exact: true }).click();
  await expect(page.getByTestId('evidence').locator('canvas')).toBeVisible();
  await expect(page.getByRole('button', { name: 'photoStudy.compare' })).toHaveCount(0);
  await expect(page.getByTestId('outline')).toHaveCount(1);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

test('subjects, snow and scenes focus a single example and only search expands the exact group', async ({
  page,
  context,
  data,
  api,
}) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const assets = [factory.asset({ ownerId: data.user.id }), factory.asset({ ownerId: data.user.id })];
  data.addAssets(assets);
  const queries: ResearchQuery[] = [];
  await context.route('**/api/fork/photography/**', (route) => {
    if (route.request().url().endsWith('/fields')) return route.fulfill({ json: fields });
    const q = route.request().postDataJSON() as ResearchQuery;
    queries.push(q);
    const values = q.x === 'scene' ? ['group-a', 'group-b'] : q.x === 'role' ? ['single', 'group'] : ['dark', 'bright'];
    return route.fulfill({
      json: {
        facets: {},
        total: 7,
        valid: 7,
        missingX: 0,
        missingY: 0,
        cells: values.map((x, i) => ({ x, y: '', count: i ? 2 : 5 })),
        photos: assets.map((a) => ({ id: a.id, version: 'v', x: values[0] })),
        matched: 5,
        nextOffset: null,
      },
    });
  });
  for (const theme of ['subjects', 'scenes', 'snow']) {
    await page.goto(Route.explore(theme));
    await expect(page.getByTestId('evidence')).toHaveCount(1);
    await expect(page.getByTestId('review-tile')).toHaveCount(0);
    await expect(page.getByTestId('research-photos')).toHaveCount(0);
    await expect(page.getByTestId('samples').getByRole('button', { name: /^(previous|next)$/ })).toHaveCount(0);
    if (theme === 'scenes') await expect(page.getByTestId('scene-summary')).toBeVisible();
  }
  expect(queries.every((q) => q.limit === 1 && q.sort === 'typical')).toBe(true);
  const link = page.getByTestId('report-group');
  await expect(link).not.toHaveAttribute('target', '_blank');
  await page.goto((await link.getAttribute('href'))!);
  await expect(page.getByTestId('research-photos').locator('article')).toHaveCount(2);
  expect(queries.at(-1)).toMatchObject({
    limit: 48,
    filters: [{ field: 'topic', bucket: 'snow' }],
    selection: [{ field: 'light', bucket: 'dark' }],
  });
});
