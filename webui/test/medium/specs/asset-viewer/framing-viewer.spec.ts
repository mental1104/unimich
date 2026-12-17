import type { Correction, FramingEntry } from '#lib/queries/framing.query.ts';
import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test.beforeEach(async ({ context, api }) => {
  await context.route('**/api/assets/*/edits', (route) =>
    route.fulfill({ json: { assetId: route.request().url().split('/').at(-2), edits: [] } }),
  );
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await context.route('**/api/fork/scene-stacks/query', (route) => route.fulfill({ json: { groups: [] } }));
});

test('saves manual corrections in original coordinates, restores them and closes only the review on Escape', async ({
  page,
  app,
  data,
  context,
  api,
}) => {
  const asset = factory.asset({
    width: 1200,
    height: 800,
    exifInfo: {
      exifImageWidth: 1200,
      exifImageHeight: 800,
      orientation: '1',
      fNumber: 4,
      exposureTime: '1/500',
      iso: 200,
    },
  });
  data.addAssets(asset);
  const entry: FramingEntry = {
    id: asset.id,
    version: 'version-1',
    snow: 0.8,
    portrait: 0.1,
    analysis: {
      width: 1200,
      height: 800,
      points: [
        { kind: 'peak', x: 0.28, y: 0.33, confidence: 0.8 },
        { kind: 'saliency', x: 0.3, y: 0.5, confidence: 0.7 },
      ],
    },
  };
  const writes: Correction[] = [];
  await context.route('**/api/fork/framing/' + asset.id, async (route) => {
    if (route.request().method() === 'PUT') {
      const body = route.request().postDataJSON() as Correction;
      writes.push(body);
      entry.manual = body.manual ?? undefined;
    }
    await route.fulfill({ json: entry });
  });
  await page.goto(Route.viewAsset({ id: asset.id }));
  await app.viewer.waitForAsset(asset);
  const open = page.getByRole('button', { name: 'composition_review.title', exact: true });
  const review = page.getByTestId('composition-review');
  await open.click();
  await expect(page.getByTestId('composition-peak1')).toHaveAttribute('aria-pressed', 'true');
  await expect(review).toContainText('1/500 s');
  await page.getByTestId('composition-align').click();
  await expect(page.getByTestId('composition-reset')).toBeEnabled();
  const versions: unknown[] = [];
  const child = factory.asset({
    id: '12c66551-87f8-4c63-801b-2d09ab94ce4c',
    originalFileName: 'crop-12c66551-87f8-4c63-801b-2d09ab94ce4c.jpg',
    width: 720,
    height: 540,
  });
  const snapshots: unknown[] = [];
  await page.route('**/api/assets/' + asset.id + '/metadata', (r) => r.fulfill({ json: [] }));
  await page.route('**/api/assets/' + child.id, (r) => r.fulfill({ json: child }));
  await page.route('**/api/assets/' + child.id + '/metadata', (r) => {
    if (r.request().method() === 'GET') return r.fulfill({ json: [] });
    expect(r.request().method()).toBe('PUT');
    const { items } = r.request().postDataJSON();
    snapshots.push(...items);
    return r.fulfill({ json: items });
  });
  await context.route('**/api/fork/assets/' + asset.id + '/crop-version', async (route) => {
    versions.push(route.request().postDataJSON());
    const freshStack = factory.stack({ assets: [asset, { ...child, width: 0, height: 0 }] });
    await page.route('**/api/assets/' + asset.id, (r) =>
      r.fulfill({ json: { ...asset, stack: { id: freshStack.id, primaryAssetId: asset.id, assetCount: 2 } } }),
    );
    await page.route('**/api/stacks/' + freshStack.id, (r) => r.fulfill({ json: freshStack }));
    await page.route('**/api/fork/photo-versions/query', (r) => r.fulfill({ json: [freshStack.id] }));
    await page.route('**/api/fork/photo-edit-advice', (r) => r.fulfill({ json: { enabled: true, projects: [] } }));
    await route.fulfill({ json: { id: child.id } });
  });
  expect(versions).toHaveLength(0);
  await page.getByTestId('composition-save').click();
  await expect.poll(() => versions.length).toBe(1);
  await expect.poll(() => snapshots.length).toBe(1);
  expect(snapshots[0]).toMatchObject({
    key: 'fork.crop-geometry-v1',
    value: { sourceWidth: 1200, sourceHeight: 800, matrix: [1, 0, 0, 1, expect.any(Number), expect.any(Number)] },
  });
  expect(JSON.stringify(snapshots)).not.toContain(asset.id);
  expect(versions[0]).toMatchObject({
    checksum: asset.checksum,
    edits: [{ action: 'crop', parameters: { width: expect.any(Number), height: expect.any(Number) } }],
  });
  await expect(review).toHaveCount(0);
  await app.viewer.waitForAsset(child);
  const tree = page.getByTestId('version-panel');
  await expect(tree.getByTitle(child.originalFileName, { exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(tree.getByTitle(child.originalFileName, { exact: true })).toContainText('4:3');
  await expect(tree).toContainText('720 × 540');
  await tree.getByTitle(asset.originalFileName, { exact: true }).click();
  await page.getByTestId('viewer-versions').click();
  await open.click();
  await page.getByTestId('composition-align').click();
  await page.getByTestId('composition-photo').click();
  await expect(review).toContainText('framing.saved');
  expect(writes).toHaveLength(1);
  expect(writes[0]).toMatchObject({ topic: 'snow', version: entry.version });
  expect(writes[0].manual?.x).toBeCloseTo(0.42);
  expect(writes[0].manual?.y).toBeCloseTo(0.47);
  await page.keyboard.press('Escape');
  await expect(review).toHaveCount(0);
  await app.viewer.waitForAsset(asset);
  await open.click();
  await expect(page.getByTestId('composition-manual1')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByTestId('composition-measure')).toContainText('42% · 47%');
  await page.getByTestId('composition-clear').click();
  await expect(review).toContainText('framing.saved');
  expect(writes[1]).toEqual({ topic: 'snow', version: entry.version, manual: null });
  await page.keyboard.press('Escape');
  await expect(review).toHaveCount(0);
  await app.viewer.waitForAsset(asset);
  await page.getByTestId('viewer-versions').click();
  await expect(page.getByTestId('version-panel').getByTitle(child.originalFileName, { exact: true })).toBeVisible();
  expect(api.updateAsset).not.toHaveBeenCalled();
});

test('keeps a cropped preview read-only, including drag, and withholds unedited focus boxes', async ({
  page,
  app,
  data,
  context,
  api,
}) => {
  const asset = factory.asset({ width: 900, height: 1200, isEdited: true, exifInfo: { orientation: '1' } });
  data.addAssets(asset);
  const box = {
    kind: 'af_box',
    referenceWidth: 900,
    referenceHeight: 1200,
    centerX: 300,
    centerY: 450,
    width: 80,
    height: 50,
  };
  api.on({
    getAssetInfo: () => ({ json: { ...asset, exifInfo: { ...asset.exifInfo, capture: { regions: [box] } } } }),
  });
  const methods: string[] = [];
  await context.route('**/api/fork/framing/' + asset.id, async (route) => {
    methods.push(route.request().method());
    await route.fulfill({
      json: {
        id: asset.id,
        version: 'edited',
        snow: 0,
        portrait: 0.8,
        analysis: { width: 900, height: 1200, points: [{ kind: 'eye', x: 0.3, y: 0.28, confidence: 0.89 }] },
      },
    });
  });
  await page.goto(Route.viewAsset({ id: asset.id }));
  await app.viewer.waitForAsset(asset);
  await page.getByRole('button', { name: 'composition_review.title', exact: true }).click();
  const review = page.getByTestId('composition-review');
  await expect(review).toContainText('photo_review.edited');
  await expect(page.getByTestId('composition-focus1')).toHaveCount(0);
  await page.getByTestId('composition-align').click();
  const measure = page.getByTestId('composition-measure');
  await expect(measure).toContainText('33.3% · 33.3%');
  const bounds = (await page.getByTestId('composition-photo').boundingBox())!;
  const x = bounds.x + bounds.width / 2;
  const y = bounds.y + bounds.height / 2;
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x - bounds.width * 0.05, y, { steps: 5 });
  await page.mouse.up();
  await expect(measure).toContainText('28.3% · 33.3%');
  await page.getByTestId('composition-reset').click();
  await expect(measure).toContainText('30% · 28%');
  await expect(page.getByTestId('composition-manual1')).toHaveCount(0);
  expect(methods).toEqual(['GET']);
  expect(api.updateAsset).not.toHaveBeenCalled();
});

test('hides composition review for a screenshot and for partial or invalid capture settings', async ({
  page,
  app,
  data,
}) => {
  const screenshots = [
    { fNumber: null, exposureTime: null },
    { fNumber: 2.8, exposureTime: null },
    { fNumber: null, exposureTime: '1/250' },
    { fNumber: 4, exposureTime: '1/0' },
  ].map((exifInfo) => factory.asset({ exifInfo }));
  data.addAssets(screenshots);
  for (const asset of screenshots) {
    await page.goto(Route.viewAsset(asset));
    await app.viewer.waitForAsset(asset);
    await expect(page.getByRole('button', { name: 'composition_review.title', exact: true })).toHaveCount(0);
  }
});
