import type { CompositionAnalysis } from '#lib/components/asset-viewer/composition-geometry.ts';
import type { FramingEntry } from '#lib/queries/framing.query.ts';
import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import type { Mock } from '#test/medium/mocks/mock.ts';
import type { Page } from '@playwright/test';

const size = { width: 1000, height: 1000 };
const box = { x: 0.22, y: 0.09, width: 0.24, height: 0.82 };
const face: CompositionAnalysis['points'] = [
  { kind: 'face', x: 0.35, y: 0.18, confidence: 0.95, box: { x: 0.31, y: 0.13, width: 0.08, height: 0.1 } },
  { kind: 'eye', x: 0.34, y: 0.17, confidence: 0.93, box: { x: 0.33, y: 0.165, width: 0.02, height: 0.01 } },
  { kind: 'eye', x: 0.37, y: 0.17, confidence: 0.91, box: { x: 0.36, y: 0.165, width: 0.02, height: 0.01 } },
];
const standing: CompositionAnalysis['points'] = [
  ...face,
  { kind: 'person', x: 0.34, y: 0.5, confidence: 0.99, box },
  { kind: 'saliency', x: 0.42, y: 0.36, confidence: 0.8 },
  { kind: 'silhouette', x: 0.325, y: 0.45, confidence: 0.94, box },
  { kind: 'shoulders', x: 0.33, y: 0.27, confidence: 0.92 },
  { kind: 'hips', x: 0.32, y: 0.52, confidence: 0.93 },
  { kind: 'knees', x: 0.33, y: 0.7, confidence: 0.87 },
  { kind: 'ankles', x: 0.34, y: 0.87, confidence: 0.82 },
];

async function openPortrait(page: Page, mock: Mock, points = standing, manual?: FramingEntry['manual']) {
  const asset = factory.asset({ ...size, exifInfo: { orientation: '1' } });
  mock.data.addAssets(asset);
  mock.api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const entry: FramingEntry = {
    id: asset.id,
    version: 'portrait-1',
    snow: 0.1,
    portrait: 0.95,
    analysis: { ...size, points },
    manual,
  };
  const methods: string[] = [];
  await page.context().route('**/api/fork/scene-stacks/query', (route) => route.fulfill({ json: { groups: [] } }));
  await page.context().route('**/api/fork/framing/' + asset.id, (route) => {
    methods.push(route.request().method());
    return route.fulfill({ json: entry });
  });
  await page.goto(Route.viewAsset(asset));
  await page.getByRole('button', { name: 'composition_review.title', exact: true }).click();
  await expect(page.getByTestId('composition-photo')).toBeVisible();
  return methods;
}

test('a standing portrait distinguishes silhouette centroid, eye midpoint and body box center', async ({
  page,
  mock,
}) => {
  const methods = await openPortrait(page, mock);
  const measure = page.getByTestId('composition-measure');
  await expect(page.getByTestId('composition-silhouette1')).toHaveAttribute('aria-pressed', 'true');
  await expect(measure).toContainText('32.5% · 45%');
  const summary = page.getByTestId('composition-portrait-summary');
  await expect(summary).toBeVisible();
  await expect(summary.locator('details')).not.toHaveAttribute('open');
  await expect(page.getByTestId('composition-offsets')).toContainText('portrait_readout.left');
  await expect(page.getByTestId('composition-align')).toBeInViewport();
  await expect(page.getByTestId('composition-feedback')).not.toHaveAttribute('open');
  await page.getByTestId('composition-coordinates').locator('summary').click();
  await expect(measure.locator('dl')).toBeVisible();
  await summary.locator('summary').click();
  await expect(page.getByTestId('composition-axes')).toBeVisible();
  await expect(summary).toContainText('portrait_readout.full');
  await expect(summary).toContainText('32.5% · 45%');
  await expect(summary).toContainText('35.5% · 17%');
  await expect(summary).toContainText('9% · 9%');
  const pose = page.getByTestId('composition-pose');
  const labels = page.getByTestId('composition-photo').locator('svg text');
  await pose.check();
  await expect(labels).toHaveText([
    'composition_review.shoulders',
    'composition_review.hips',
    'composition_review.knees',
    'composition_review.ankles',
  ]);
  await pose.uncheck();
  await expect(labels).toHaveCount(0);
  const eyes = page.getByTestId('composition-eyes1');
  await eyes.click();
  await expect(eyes).toHaveAttribute('aria-pressed', 'true');
  await expect(measure).toContainText('35.5% · 17%');
  await page.getByTestId('composition-align').click();
  await expect(summary).toContainText('portrait_readout.cut');
  await page.getByTestId('composition-reset').click();
  await expect(summary).toContainText('portrait_readout.full');
  const body = page.getByTestId('composition-person1');
  await body.click();
  await expect(body).toHaveAttribute('aria-pressed', 'true');
  await expect(measure).toContainText('34% · 50%');
  expect(methods).toEqual(['GET']);
  expect(mock.api.updateAsset).not.toHaveBeenCalled();
});

test('an ambiguous face in overlapping body boxes leaves the group selected until a person is chosen', async ({
  page,
  mock,
}) => {
  await openPortrait(page, mock, [
    ...face,
    { kind: 'person', x: 0.28, y: 0.5, confidence: 0.96, box: { ...box, x: 0.16 } },
    { kind: 'person', x: 0.42, y: 0.5, confidence: 0.95, box: { ...box, x: 0.3 } },
  ]);
  const group = page.getByTestId('composition-group1');
  await expect(group).toHaveAttribute('aria-pressed', 'true');
  const summary = page.getByTestId('composition-portrait-summary');
  await expect(summary).toContainText('portrait_readout.multiple');
  await expect(summary).not.toContainText('composition_review.eyes');
  const second = page.getByTestId('composition-person2');
  await second.click();
  await expect(second).toHaveAttribute('aria-pressed', 'true');
  await expect(group).toHaveAttribute('aria-pressed', 'false');
  await expect(page.getByTestId('composition-measure')).toContainText('42% · 50%');
  await expect(summary).toContainText('composition_review.person');
  await expect(summary).not.toContainText(/composition_review\.(eyes|face)/);
});

test('a saved manual point takes priority over automatic portrait markers', async ({ page, mock }) => {
  const methods = await openPortrait(page, mock, standing, { x: 0.41, y: 0.26 });
  await expect(page.getByTestId('composition-manual1')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByTestId('composition-silhouette1')).toHaveAttribute('aria-pressed', 'false');
  await expect(page.getByTestId('composition-measure')).toContainText('41% · 26%');
  expect(methods).toEqual(['GET']);
});
