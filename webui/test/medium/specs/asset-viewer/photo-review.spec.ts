import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { createHash } from 'node:crypto';

const bins = Array.from({ length: 256 }, () => 1);
const histogram = {
  pixelSource: 'embedded',
  colorSpace: 'p3',
  algorithmVersion: 1,
  width: 16,
  height: 16,
  pixelCount: 256,
  lumaBins: bins,
  redBins: bins,
  greenBins: bins,
  blueBins: bins,
};
const box = {
  kind: 'af_box',
  referenceWidth: 1200,
  referenceHeight: 800,
  centerX: 450,
  centerY: 240,
  width: 90,
  height: 80,
};
const capture = {
  focusMode: 'af_c',
  afAreaMode: 'wide_s',
  focusAcquired: false,
  autoIso: false,
  compensationEv: 0,
  temperatureK: 5500,
  regions: [box],
};

test.beforeEach(async ({ context, api }) => {
  await context.route('**/api/fork/photo-edit-advice', (route) => route.fulfill({ json: { projects: [] } }));
  await context.route('**/api/assets/*/edits', (route) =>
    route.fulfill({ json: { assetId: route.request().url().split('/').at(-2), edits: [] } }),
  );
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await context.route('**/api/fork/scene-stacks/query', (route) => route.fulfill({ json: { groups: [] } }));
});
test.afterEach(async ({ page }) => {
  await page.evaluate(() => localStorage.removeItem('asset-viewer-state'));
});

test('camera coordinates, preview sampling and pinned exposure follow the displayed asset', async ({
  page,
  app,
  data,
  api,
}) => {
  const portrait = factory.asset({
    fileCreatedAt: '2024-03-03T00:00:00Z',
    width: 800,
    height: 1200,
    exifInfo: { orientation: '8', exifImageWidth: 1200, exifImageHeight: 800 },
  });
  const points = factory.asset({ fileCreatedAt: '2024-03-02T00:00:00Z', width: 1200, height: 800 });
  const edited = factory.asset({ fileCreatedAt: '2024-03-01T00:00:00Z', width: 1200, height: 800, isEdited: true });
  data.addAssets([portrait, points, edited]);
  api.on({
    getAssetInfo: ({ params }) => {
      const asset = data.getAsset(params.id)!;
      const info =
        asset.id === points.id
          ? { compensationEv: 0.7, temperatureK: 4800, regions: [{ kind: 'af_point', pointCode: 'C3' }] }
          : capture;
      return { json: { ...asset, exifInfo: { ...asset.exifInfo, capture: info, histogram } } };
    },
  });
  await page.goto(Route.viewAsset({ id: portrait.id }));
  await app.viewer.waitForAsset(portrait);
  await app.viewer.openDetailPanel();
  await page.getByTestId('capture-tab').click();
  const panel = page.getByTestId('photo-review');
  const region = page.getByTestId('review-region');
  await expect(panel).toContainText('photo_review.missed');
  await expect(region).toBeVisible();
  await expect(region).toHaveAttribute('style', /left: 30%/);
  await expect(region).toHaveAttribute('style', /top: 62.5%/);
  await page.getByTestId('review-zoom').click();
  await expect(app.viewer.image('original')).toBeVisible();
  await expect(page.getByTestId('review-zoom')).toHaveText('photo_review.reset');
  // 原图替换预览时对焦框会重新挂载，按最终可见的框核对两个方向的位置。
  await expect(async () => {
    const bounds = await region.boundingBox();
    const frame = await page.getByTestId('viewer-content').boundingBox();
    if (!bounds || !frame) throw new Error('Waiting for focus overlay');
    expect(Math.abs(bounds.x + bounds.width / 2 - frame.x - frame.width / 2)).toBeLessThan(2);
    expect(Math.abs(bounds.y + bounds.height / 2 - frame.y - frame.height / 2)).toBeLessThan(2);
  }).toPass({ timeout: 5000 });
  await page.getByTestId('review-zoom').click();
  await expect(page.getByTestId('review-zoom')).toHaveText('photo_review.zoom_focus');
  await page.getByTestId('review-pin').click();
  await expect(page.getByTestId('review-source')).toHaveText('photo_review.embedded · Display P3');
  await page.getByTestId('review-band-5').click();
  await expect(page.getByTestId('review-mask')).toHaveAttribute('height', '768');
  await expect(page.getByTestId('review-source')).toHaveText('photo_review.embedded · Display P3');
  await expect(page.getByTestId('review-mark')).toContainText('16.8%');
  await expect(page.getByTestId('review-mark')).toContainText('photo_review.sample · Display P3');
  await page.getByTestId('review-clear').click();
  await expect(page.getByTestId('review-mask')).toHaveCount(0);
  await page.getByTestId('review-band-0').click();
  await expect(page.getByTestId('review-mask')).toBeVisible();
  await page.getByTestId('review-rgb').click();
  await expect(page.getByTestId('review-mask')).toHaveCount(0);
  await app.viewer.nextButton.click();
  await app.viewer.waitForAsset(points);
  await expect(page.getByTestId('review-rgb')).toHaveAttribute('aria-pressed', 'true');
  await expect(region).toHaveCount(0);
  await expect(page.getByTestId('viewer-focus-toggle')).toHaveCount(0);
  await expect(page.getByTestId('review-point')).toHaveCount(0);
  await expect(page.getByTestId('review-focus')).toHaveCount(0);
  await page.getByTestId('review-codes').click();
  await expect(panel).toContainText('C3');
  await expect(panel.locator('dl[aria-label="white_balance"] dd')).toHaveText(['4800 K', '5500 K', '+0.7 EV', '0 EV']);
  await page.getByTestId('review-pin').click();
  await expect(panel).not.toContainText('5500 K');
  await app.viewer.nextButton.click();
  await app.viewer.waitForAsset(edited);
  await expect(panel).toContainText('photo_review.edited');
  await page.getByTestId('review-luma').click();
  await expect(region).toHaveCount(0);
  await expect(page.getByTestId('viewer-focus-toggle')).toHaveCount(0);
  await expect(page.getByTestId('review-band-5')).toHaveCount(0);
});

test('focus boxes are visible without details and the toggle lasts until closing the viewer', async ({
  page,
  app,
  data,
  api,
}) => {
  const first = factory.asset({ fileCreatedAt: '2024-03-03T00:00:00Z', width: 1200, height: 800 });
  const second = factory.asset({ fileCreatedAt: '2024-03-02T00:00:00Z', width: 1200, height: 800 });
  data.addAssets([first, second]);
  api.on({
    getAssetInfo: ({ params }) => {
      const asset = data.getAsset(params.id)!;
      return { json: { ...asset, exifInfo: { ...asset.exifInfo, capture, histogram } } };
    },
  });
  await page.route('**/api/fork/framing/' + first.id, (route) =>
    route.fulfill({
      json: {
        id: first.id,
        portraitGuide: {
          body: { from: { x: 0.6, y: 0.6 }, to: { x: 0.7, y: 0.7 } },
          point: true,
          target: { x: 0.65, y: 0.65 },
          reference: { x: 2 / 3, y: 2 / 3 },
        },
      },
    }),
  );
  const toggle = page.getByTestId('viewer-focus-toggle');
  const region = page.getByTestId('review-region');
  const focus = page.getByTestId('review-focus');
  const mask = page.getByTestId('review-mask');
  await page.goto(Route.photos());
  await app.timeline.thumbnail(first).click();
  await app.viewer.waitForAsset(first);
  await expect(app.viewer.detailPanel).toHaveCount(0);
  await expect(region).toBeVisible();
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  const thirds = page.getByTestId('viewer-thirds');
  await expect(thirds).toHaveText('photoStudy.compositionInfo');
  const viewport = page.viewportSize()!;
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(thirds).toBeInViewport({ ratio: 1 });
  await expect(page.getByTestId('portrait-distances')).toHaveCount(0);
  await expect(thirds).toHaveAttribute('aria-pressed', 'false');
  await thirds.click();
  await expect(thirds).toHaveAttribute('aria-pressed', 'true');
  await expect(app.viewer.detailPanel).toHaveCount(0);
  await expect(page.getByTestId('portrait-readout')).toContainText('1.7%');
  await thirds.click();
  await expect(page.getByTestId('portrait-distances')).toHaveCount(0);
  await page.setViewportSize(viewport);

  await app.viewer.infoButton.click();
  await page.getByTestId('capture-tab').click();
  await expect(focus).toHaveAttribute('aria-checked', 'true');
  await page.getByTestId('review-band-5').click();
  await expect(mask).toBeVisible();
  await app.viewer.infoButton.click();
  await expect(app.viewer.detailPanel).toHaveCount(0);
  await expect(mask).toHaveCount(0);
  await expect(region).toBeVisible();

  await toggle.click();
  await expect(region).toHaveCount(0);
  await expect(toggle).toHaveAttribute('aria-pressed', 'false');
  await app.viewer.nextButton.click();
  await app.viewer.waitForAsset(second);
  await expect(toggle).toHaveAttribute('aria-pressed', 'false');
  await expect(region).toHaveCount(0);
  await app.viewer.infoButton.click();
  await expect(focus).toHaveAttribute('aria-checked', 'false');
  await focus.click();
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  await expect(region).toBeVisible();
  await toggle.click();
  await expect(focus).toHaveAttribute('aria-checked', 'false');
  await app.viewer.infoButton.click();
  await expect(app.viewer.detailPanel).toHaveCount(0);
  await expect(region).toHaveCount(0);
  await expect(toggle).toHaveAttribute('aria-pressed', 'false');

  await app.viewer.backButton.click();
  await expect(app.viewer.root).toHaveCount(0);
  await app.timeline.thumbnail(second).click();
  await app.viewer.waitForAsset(second);
  await expect(app.viewer.detailPanel).toHaveCount(0);
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  await expect(region).toBeVisible();
});

test('Canon 7D II single-point AF and a standalone subject distance use separate labels', async ({
  page,
  app,
  data,
  api,
}) => {
  const canon = factory.asset({
    width: 1200,
    height: 800,
    fileCreatedAt: '2025-02-02T00:00:00Z',
    exifInfo: { make: 'Canon', model: 'Canon EOS 7D Mark II', orientation: '1' },
  });
  const distance = factory.asset({ fileCreatedAt: '2025-02-01T00:00:00Z', exifInfo: {} });
  data.addAssets([canon, distance]);
  api.on({
    getAssetInfo: ({ params }) => {
      const asset = data.getAsset(params.id)!;
      const capture =
        asset.id === canon.id
          ? {
              focusMode: 'one_shot',
              afAreaMode: 'single',
              focusDistanceM: 4.5,
              focusAcquired: true,
              regions: [{ ...box, source: 'Canon:AFPointsInFocus', ordinal: 1 }],
            }
          : { focusDistanceM: 1.25 };
      return { json: { ...asset, exifInfo: { ...asset.exifInfo, capture } } };
    },
  });
  await page.goto(Route.viewAsset({ id: canon.id }));
  await app.viewer.waitForAsset(canon);
  const panel = page.getByTestId('photo-review');
  const region = page.getByTestId('review-region');
  await expect(app.viewer.detailPanel).toHaveCount(0);
  await expect(region).toBeVisible();
  await app.viewer.openDetailPanel();
  await page.getByTestId('capture-tab').click();
  await expect(panel).toContainText('ONE-SHOT · photo_review.single · photo_review.distance 4.5 m');
  await expect(panel).toContainText('photo_review.captured');
  await app.viewer.nextButton.click();
  await app.viewer.waitForAsset(distance);
  await expect(panel.getByRole('heading', { name: 'photo_review.distance' })).toBeVisible();
  await expect(panel.getByText('1.25 m', { exact: true })).toBeVisible();
  await expect(panel).not.toContainText(/photo_review\.(focus|captured|missed)/);
  await expect(page.getByTestId('viewer-focus-toggle')).toHaveCount(0);
  await expect(region).toHaveCount(0);
});

test('Canon focus boxes rotate together and zoom to the entire group with details open', async ({
  page,
  app,
  data,
  api,
}) => {
  const photo = factory.asset({
    width: 800,
    height: 1200,
    exifInfo: {
      make: 'Canon',
      model: 'Canon EOS 200D II',
      orientation: '6',
      exifImageWidth: 1200,
      exifImageHeight: 800,
    },
  });
  const regions = [
    [300, 300],
    [480, 420],
    [900, 500],
  ].map(([centerX, centerY], i) => ({ ...box, centerX, centerY, source: 'Canon:AFPointsInFocus', ordinal: i + 1 }));
  const canon = {
    focusMode: 'one_shot',
    afAreaMode: 'face_tracking',
    focusNearM: 1.25,
    regions: [...regions, { ...box, kind: 'subject' }, { ...box, centerX: -1 }],
  };
  data.addAssets(photo);
  api.on({ getAssetInfo: () => ({ json: { ...photo, exifInfo: { ...photo.exifInfo, capture: canon } } }) });
  await page.goto(Route.viewAsset({ id: photo.id }));
  await app.viewer.waitForAsset(photo);
  const boxes = page.getByTestId('review-region');
  const toggle = page.getByTestId('viewer-focus-toggle');
  const zoom = page.getByTestId('review-zoom');
  const panel = page.getByTestId('photo-review');
  await expect(app.viewer.detailPanel).toHaveCount(0);
  await expect(boxes).toHaveCount(3);
  await expect(boxes.first()).toHaveAttribute('style', /left: 62.5%/);
  await expect(boxes.first()).toHaveAttribute('style', /top: 25%/);
  await expect(boxes.last()).toHaveAttribute('style', /left: 37.5%/);
  await expect(boxes.last()).toHaveAttribute('style', /top: 75%/);
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  await toggle.click();
  await expect(boxes).toHaveCount(0);
  await app.viewer.openDetailPanel();
  await page.getByTestId('capture-tab').click();
  await expect(panel).toContainText('ONE-SHOT · photo_review.face_tracking');
  await expect(panel).toContainText('photo_review.boxes');
  await expect(panel).not.toContainText('photo_review.mismatch');
  await panel.getByText('photo_review.more').click();
  await expect(panel).toContainText('1.25 m');
  await expect(panel).not.toContainText('photo_review.far');
  await page.getByTestId('review-focus').click();
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  await expect(boxes).toHaveCount(3);
  await expect(zoom).toHaveText('photo_review.zoom_boxes');
  const before = (await boxes.first().boundingBox())!;
  await zoom.click();
  await expect(app.viewer.image('original')).toBeVisible();
  await expect(zoom).toHaveText('photo_review.reset');
  await expect(async () => {
    const frame = (await page.getByTestId('viewer-content').boundingBox())!;
    const first = (await boxes.first().boundingBox())!;
    const last = (await boxes.last().boundingBox())!;
    expect(first.width).toBeGreaterThan(before.width * 1.4);
    expect(first.y).toBeGreaterThan(frame.y);
    expect(last.y + last.height).toBeLessThan(frame.y + frame.height);
    expect(Math.abs((first.y + last.y + last.height) / 2 - frame.y - frame.height / 2)).toBeLessThan(2);
  }).toPass({ timeout: 2500 });
  await app.viewer.infoButton.click();
  await expect(app.viewer.detailPanel).toHaveCount(0);
  await expect(boxes).toHaveCount(3);
});

test('Canon shows dense focus boxes and clears them for edited or hidden metadata', async ({
  page,
  app,
  data,
  api,
}) => {
  const options = {
    width: 1200,
    height: 800,
    exifInfo: {
      make: 'Canon',
      model: 'Canon EOS M6 Mark II',
      orientation: '1',
      exifImageWidth: 1200,
      exifImageHeight: 800,
    },
  };
  const photo = factory.asset({ ...options, fileCreatedAt: '2025-02-03T00:00:00Z' });
  const edited = factory.asset({ ...options, fileCreatedAt: '2025-02-02T00:00:00Z', isEdited: true });
  const hidden = factory.asset({ ...options, fileCreatedAt: '2025-02-01T00:00:00Z', hasMetadata: false });
  data.addAssets([photo, edited, hidden]);
  const regions = Array.from({ length: 60 }, (_, i) => ({
    ...box,
    source: 'Canon:AFPointsInFocus',
    ordinal: i + 1,
    centerX: 60 + (i % 10) * 120,
    centerY: 100 + Math.floor(i / 10) * 120,
  }));
  const canon = { focusMode: 'ai_focus', afAreaMode: 'auto', regions };
  api.on({
    getAssetInfo: ({ params }) => {
      const asset = data.getAsset(params.id)!;
      return { json: { ...asset, exifInfo: { ...asset.exifInfo, capture: canon } } };
    },
  });
  await page.goto(Route.viewAsset({ id: photo.id }));
  await app.viewer.waitForAsset(photo);
  const boxes = page.getByTestId('review-region');
  const toggle = page.getByTestId('viewer-focus-toggle');
  const panel = page.getByTestId('photo-review');
  await expect(boxes).toHaveCount(60);
  await expect(boxes.first()).toHaveCSS('border-top-width', '1px');
  await expect(boxes.last()).toBeVisible();
  await app.viewer.openDetailPanel();
  await page.getByTestId('capture-tab').click();
  await expect(panel).toContainText('AI-FOCUS · photo_review.auto');
  await expect(panel).not.toContainText('photo_review.mismatch');
  await expect(page.getByTestId('review-zoom')).toHaveCount(0);
  await app.viewer.nextButton.click();
  await app.viewer.waitForAsset(edited);
  await expect(panel).toContainText('photo_review.edited');
  await expect(boxes).toHaveCount(0);
  await expect(toggle).toHaveCount(0);
  await app.viewer.nextButton.click();
  await app.viewer.waitForAsset(hidden);
  await expect(boxes).toHaveCount(0);
  await expect(toggle).toHaveCount(0);
  await expect(panel).toHaveCount(0);
});

test('Sony eye tracking shows the AF box without inferring focus confirmation', async ({ page, app, data, api }) => {
  const photo = factory.asset({
    width: 1200,
    height: 800,
    exifInfo: { make: 'SONY', model: 'ILCE-7M5', orientation: '1', exifImageWidth: 1200, exifImageHeight: 800 },
  });
  const sony = {
    focusMode: 'af_c',
    afAreaMode: 'animal_eye_tracking',
    regions: [{ ...box, source: 'Sony:FocusLocation+FocusFrameSize' }],
    wbMode: 'auto',
    wbVariant: 'Auto',
    wbShiftLayout: 'sony_ab_gm',
    wbShift1: 0,
    wbShift2: 0,
    wbFineTuneRaw: 'A-B 0 / G-M 0',
  };
  data.addAssets(photo);
  api.on({ getAssetInfo: () => ({ json: { ...photo, exifInfo: { ...photo.exifInfo, capture: sony } } }) });
  await page.goto(Route.viewAsset({ id: photo.id }));
  await app.viewer.waitForAsset(photo);
  await expect(app.viewer.detailPanel).toHaveCount(0);
  const region = page.getByTestId('review-region');
  await expect(region).toBeVisible();
  await expect(region).toHaveCSS('border-top-color', 'rgb(103, 255, 220)');
  await expect(region).toHaveAttribute('style', /left: 37.5%/);
  await expect(region).toHaveAttribute('style', /top: 30%/);
  await expect(page.getByTestId('review-point')).toHaveCount(0);

  await app.viewer.openDetailPanel();
  await page.getByTestId('capture-tab').click();
  const panel = page.getByTestId('photo-review');
  await expect(panel).toContainText('AF-C · photo_review.animal_eye_tracking');
  await expect(panel).not.toContainText('photo_review.captured');
  await expect(panel).not.toContainText('photo_review.missed');
  await expect(panel.locator('dl[aria-label="white_balance"] dd')).toHaveText(['white_balance_auto', 'A-B 0 / G-M 0']);
  await expect(region).toBeVisible();
});

test('Nikon 0301 projects FX points directly, keeps real boxes separate and withholds unsafe overlays', async ({
  page,
  app,
  data,
  api,
}) => {
  const z6 = {
    width: 4024,
    height: 6048,
    exifInfo: {
      make: 'NIKON CORPORATION',
      model: 'NIKON Z 6_2',
      orientation: '8',
      exifImageWidth: 6048,
      exifImageHeight: 4024,
    },
  };
  const portrait = factory.asset({ ...z6, fileCreatedAt: '2025-01-05T00:00:00Z' });
  const area = factory.asset({ ...z6, fileCreatedAt: '2025-01-04T00:00:00Z' });
  const z5 = factory.asset({
    width: 6016,
    height: 4016,
    fileCreatedAt: '2025-01-03T00:00:00Z',
    exifInfo: { ...z6.exifInfo, model: 'NIKON Z 5', orientation: '1', exifImageWidth: 6016, exifImageHeight: 4016 },
  });
  const crop = factory.asset({
    width: 2012,
    height: 3024,
    fileCreatedAt: '2025-01-02T00:00:00Z',
    exifInfo: { ...z6.exifInfo, exifImageWidth: 3024, exifImageHeight: 2012 },
  });
  const hidden = factory.asset({ ...z6, fileCreatedAt: '2025-01-01T00:00:00Z', hasMetadata: false });
  data.addAssets([portrait, area, z5, crop, hidden]);
  const source = 'Nikon:AFInfo2/0301';
  api.on({
    getAssetInfo: ({ params }) => {
      const asset = data.getAsset(params.id)!;
      const capture =
        asset.id === area.id
          ? {
              afAreaMode: 'auto_people',
              regions: [{ ...box, source, referenceWidth: 6048, referenceHeight: 4024, centerX: 3024, centerY: 2012 }],
            }
          : {
              afAreaMode: asset.id === z5.id ? 'auto_animal' : 'auto',
              regions: (asset.id === z5.id ? ['E5'] : ['A1', 'E5', 'I9']).map((pointCode) => ({
                kind: 'af_point',
                source,
                pointCode,
              })),
            };
      return { json: { ...asset, exifInfo: { ...asset.exifInfo, capture } } };
    },
  });
  const points = page.getByTestId('review-point');
  const region = page.getByTestId('review-region');
  const panel = page.getByTestId('photo-review');
  const toggle = page.getByTestId('viewer-focus-toggle');
  await page.goto(Route.viewAsset({ id: portrait.id }));
  await app.viewer.waitForAsset(portrait);
  await expect(app.viewer.detailPanel).toHaveCount(0);
  await expect(points).toHaveCount(3);
  await expect(points.first()).toBeVisible();
  await expect(points.first()).toHaveAttribute('style', /left: 14\.61/);
  await expect(points.first()).toHaveAttribute('style', /top: 85\.44/);
  await expect(region).toHaveCount(0);
  await app.viewer.openDetailPanel();
  await page.getByTestId('capture-tab').click();
  await expect(panel).toContainText('photo_review.point_hint');
  await expect(page.getByTestId('review-zoom')).toHaveCount(0);
  await app.viewer.nextButton.click();
  await app.viewer.waitForAsset(area);
  await expect(panel).toContainText('photo_review.auto_people');
  await expect(region).toBeVisible();
  await expect(points).toHaveCount(0);
  await app.viewer.nextButton.click();
  await app.viewer.waitForAsset(z5);
  await expect(panel).toContainText('photo_review.auto_animal');
  await expect(points).toHaveAttribute('style', /left: 50%/);
  await expect(region).toHaveCount(0);
  await toggle.click();
  await expect(points).toHaveCount(0);
  await page.getByTestId('review-zoom').click();
  await expect(points).toBeVisible();
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  await app.viewer.nextButton.click();
  await app.viewer.waitForAsset(crop);
  await expect(panel).toContainText('photo_review.codes_only');
  await expect(panel).toContainText('I9');
  await expect(points).toHaveCount(0);
  await expect(toggle).toHaveCount(0);
  await app.viewer.nextButton.click();
  await app.viewer.waitForAsset(hidden);
  await expect(panel).toHaveCount(0);
  await expect(points).toHaveCount(0);
  await expect(toggle).toHaveCount(0);
});

test('Nikon Z5 II point IDs follow portrait rotation, zoom and the current photo', async ({ page, app, data, api }) => {
  const portrait = {
    width: 4032,
    height: 6048,
    exifInfo: {
      make: 'NIKON CORPORATION',
      model: 'NIKON Z5_2',
      orientation: '8',
      exifImageWidth: 6048,
      exifImageHeight: 4032,
    },
  };
  const single = factory.asset({ ...portrait, fileCreatedAt: '2026-04-03T00:00:00Z' });
  const multiple = factory.asset({ ...portrait, fileCreatedAt: '2026-04-02T00:00:00Z' });
  const edited = factory.asset({ ...portrait, fileCreatedAt: '2026-04-01T00:00:00Z', isEdited: true });
  data.addAssets([single, multiple, edited]);
  api.on({
    getAssetInfo: ({ params }) => {
      const asset = data.getAsset(params.id)!;
      const codes = asset.id === multiple.id ? ['F10', 'F11', 'G10'] : ['G11'];
      const regions = codes.map((pointCode) => ({ kind: 'af_point', source: 'Nikon:AFInfo2/0402', pointCode }));
      return { json: { ...asset, exifInfo: { ...asset.exifInfo, capture: { afAreaMode: 'auto', regions } } } };
    },
  });

  await page.goto(Route.viewAsset({ id: single.id }));
  await app.viewer.waitForAsset(single);
  const panel = page.getByTestId('photo-review');
  const points = page.getByTestId('review-point');
  const focus = page.getByTestId('review-focus');
  const zoom = page.getByTestId('review-zoom');
  const toggle = page.getByTestId('viewer-focus-toggle');
  // 侧栏开合会改变图片的水平偏移，待同一布局下的圆心与图片位置对齐后再检查。
  const expectFocusPosition = () =>
    expect(async () => {
      const marker = (await points.boundingBox())!;
      const image = (await app.viewer.image('preview').boundingBox())!;
      expect((marker.x + marker.width / 2 - image.x) / image.width).toBeCloseTo(0.5, 2);
      expect((marker.y + marker.height / 2 - image.y) / image.height).toBeCloseTo(0.543, 2);
    }).toPass({ timeout: 2500 });
  await expect(app.viewer.detailPanel).toHaveCount(0);
  await expect(points).toBeVisible();
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  await expectFocusPosition();
  await app.viewer.openDetailPanel();
  await page.getByTestId('capture-tab').click();
  await expect(points).toBeVisible();
  await expect(page.getByTestId('review-region')).toHaveCount(0);
  await expect(panel.getByText('G11')).toBeVisible();
  await expectFocusPosition();
  await focus.click();
  await expect(toggle).toHaveAttribute('aria-pressed', 'false');
  await expect(points).toHaveCount(0);
  await toggle.click();
  await expect(focus).toHaveAttribute('aria-checked', 'true');
  await expect(points).toBeVisible();
  await zoom.click();
  await expect(app.viewer.image('original')).toBeVisible();
  await expect(zoom).toHaveText('photo_review.reset');
  await expect(points).toBeVisible();
  await zoom.click();

  await app.viewer.nextButton.click();
  await app.viewer.waitForAsset(multiple);
  await expect(points).toHaveCount(3);
  for (const point of await points.all()) {
    await expect(point).toBeVisible();
  }
  await app.viewer.nextButton.click();
  await app.viewer.waitForAsset(edited);
  await expect(panel.getByText('G11')).toBeVisible();
  await expect(points).toHaveCount(0);
  await expect(toggle).toHaveCount(0);
});

test('a version fetch distinguishes a phone subject from a camera AF box', async ({ page, app, data, api }) => {
  const first = factory.asset({ width: 1200, height: 800 });
  const second = factory.asset({ width: 1200, height: 800 });
  const stack = factory.stack({ assets: [first, second] });
  data.addStacks(stack);
  await page.route('**/api/fork/photo-versions/query', (route) => route.fulfill({ json: [stack.id] }));
  api.on({
    getAssetInfo: ({ params }) => {
      const asset = data.getAsset(params.id)!;
      const info = asset.id === first.id ? capture : { afStable: true, regions: [{ ...box, kind: 'subject' }] };
      return { json: { ...asset, exifInfo: { ...asset.exifInfo, capture: info } } };
    },
  });
  await page.goto(Route.viewAsset({ id: first.id }));
  await app.viewer.waitForAsset(first);
  await app.viewer.openDetailPanel();
  await page.getByTestId('capture-tab').click();
  const region = page.getByTestId('review-region');
  await expect(region).toBeVisible();
  await expect(page.getByText('scene_ui.version_title', { exact: false })).toBeVisible();
  await app.viewer.stackThumbnail(second).click();
  await app.viewer.waitForAsset(second);
  await expect(page.getByTestId('photo-review')).toContainText('photo_review.stable');
  await expect(region).toHaveCount(0);
  await expect(page.getByTestId('viewer-focus-toggle')).toHaveCount(0);
  await page.getByTestId('review-focus').click();
  await expect(region).toHaveCSS('border-top-style', 'dashed');
  await page.keyboard.press('i');
  await expect(app.viewer.detailPanel).toHaveCount(0);
  await expect(region).toHaveCount(0);
  await expect(page.getByTestId('viewer-focus-toggle')).toHaveCount(0);
});

test('closing details clears the review session and focus zoom, preserving manual zoom', async ({
  page,
  app,
  data,
  api,
}) => {
  const photo = factory.asset({ width: 1200, height: 800 });
  data.addAssets(photo);
  api.on({ getAssetInfo: () => ({ json: { ...photo, exifInfo: { ...photo.exifInfo, capture, histogram } } }) });
  await page.goto(Route.viewAsset({ id: photo.id }));
  await app.viewer.waitForAsset(photo);
  await app.viewer.openDetailPanel();
  await page.getByTestId('capture-tab').click();
  const panel = page.getByTestId('photo-review');
  const focus = page.getByTestId('review-focus');
  const zoom = page.getByTestId('review-zoom');
  const pin = page.getByTestId('review-pin');
  await pin.click();
  await zoom.click();
  await expect(zoom).toHaveText('photo_review.reset');
  await focus.click();
  await page.getByTestId('review-rgb').click();
  await app.viewer.infoButton.click();
  await expect(panel).toHaveCount(0);
  await app.viewer.infoButton.click();
  await expect(pin).toHaveAttribute('aria-pressed', 'false');
  await expect(page.getByTestId('review-luma')).toHaveAttribute('aria-pressed', 'true');
  await expect(focus).toHaveAttribute('aria-checked', 'false');
  await expect(page.getByTestId('viewer-focus-toggle')).toHaveAttribute('aria-pressed', 'false');
  await expect(zoom).toHaveText('photo_review.zoom_focus');
  await page.keyboard.press('z');
  await expect(zoom).toHaveText('photo_review.reset');
  await app.viewer.infoButton.click();
  await expect(panel).toHaveCount(0);
  await app.viewer.infoButton.click();
  await expect(zoom).toHaveText('photo_review.reset');
});

for (const cropped of [false, true]) {
  test('focus follows saved mirror with crop outside ' + cropped, async ({ page, app, api, data }) => {
    const asset = factory.asset({
      width: 1200,
      height: 800,
      isEdited: true,
      exifInfo: { orientation: '1', exifImageWidth: 1200, exifImageHeight: 800, fNumber: 4, exposureTime: '1/500' },
    });
    data.addAssets(asset);
    api.on({ getAssetInfo: () => ({ json: { ...asset, exifInfo: { ...asset.exifInfo, capture } } }) });
    await page.route('**/api/assets/*/edits', (route) =>
      route.fulfill({
        json: {
          assetId: asset.id,
          edits: [
            ...(cropped ? [{ action: 'crop', parameters: { x: 600, y: 400, width: 600, height: 400 } }] : []),
            { action: 'mirror', parameters: { axis: 'horizontal' } },
          ],
        },
      }),
    );
    await page.goto(Route.viewAsset({ id: asset.id }));
    await app.viewer.waitForAsset(asset);
    const region = page.getByTestId('review-region');
    if (cropped) {
      await app.viewer.openDetailPanel();
      await page.getByTestId('capture-tab').click();
      await expect(app.viewer.detailPanel).toContainText('version_picker.outside');
      await expect(region).toHaveCount(0);
    } else {
      await expect(region).toBeVisible();
      await expect(region).toHaveAttribute('style', /left: 62.5%/);
      await expect(region).toHaveAttribute('style', /top: 30%/);
    }
  });
}

test('reads a cumulative transform without a parent, rejects stale source and retains the current manual point', async ({
  page,
  api,
  app,
  data,
}) => {
  const root = factory.asset({ width: 1200, height: 800 });
  const child = factory.asset({
    id: '22c66551-87f8-4c63-801b-2d09ab94ce4c',
    originalFileName: 'crop-22c66551-87f8-4c63-801b-2d09ab94ce4c.jpg',
    width: 600,
    height: 400,
  });
  data.addAssets([child]);
  const hash = (v: string) => createHash('sha256').update(v).digest('hex');
  const snapshot = {
    source: hash(child.id + ':' + root.id),
    sourceChecksum: hash(root.checksum),
    checksum: hash(child.checksum),
    sourceWidth: 1200,
    sourceHeight: 800,
    width: 600,
    height: 400,
    matrix: [-1, 0, 0, 1, 700, -100],
  };
  await page.route('**/api/fork/photo-edit-advice', (r) => r.fulfill({ json: { projects: [{ assetId: root.id }] } }));
  await page.route('**/api/assets/' + child.id + '/metadata', (r) =>
    r.fulfill({ json: [{ key: 'fork.crop-geometry-v1', value: snapshot }] }),
  );
  for (const asset of [root, child])
    await page.route('**/api/fork/framing/' + asset.id, (r) =>
      r.fulfill({
        json: {
          id: asset.id,
          version: '1',
          snow: 0,
          portrait: 0,
          manual: asset === child ? { x: 0.3, y: 0.2 } : { x: 0.25, y: 0.25 },
        },
      }),
    );
  api.on({
    getAssetInfo: ({ params }) => ({
      json: params.id === child.id ? child : { ...root, exifInfo: { ...root.exifInfo, capture } },
    }),
  });
  await page.goto(Route.viewAsset({ id: child.id }));
  await app.viewer.waitForAsset(child);
  const region = page.getByTestId('review-region');
  await expect(region).toHaveAttribute('style', /left: 41.66/);
  await expect(region).toHaveAttribute('style', /top: 35%/);
  await page.getByRole('button', { name: 'composition_review.title' }).click();
  await expect(page.getByTestId('composition-focus1')).toBeVisible();
  await expect(page.getByTestId('composition-manual1')).toHaveText('composition_review.manual');
  snapshot.sourceChecksum = 'changed';
  const done = page.waitForResponse('**/api/assets/' + root.id);
  await page.reload();
  await done;
  await app.viewer.waitForAsset(child);
  await expect(region).toHaveCount(0);
});
