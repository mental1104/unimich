import type { FramingEntry } from '#lib/queries/framing.query.ts';
import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AssetVisibility } from '@immich/sdk';

test.beforeEach(async ({ api, context, data }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders: [], presets: [] } }));
  await context.route('**/api/fork/search-presets', (r) => r.fulfill({ json: [] }));
  await context.route('**/api/fork/album-categories', (r) =>
    r.fulfill({ json: { categories: [], groups: [], timelineExclusions: [] } }),
  );
  data.addAlbums([
    factory.album({
      albumName: '人像照片',
      customGroupName: '内容主题',
      description: '2026-11-22 按画面主题自动归类。本次快照不会自动更新。',
      assetCount: 5,
    }),
  ]);
});

test('portrait sorting orders the entire theme, isolates missing points, and keeps its rule through review and comparison', async ({
  page,
  context,
  data,
}) => {
  const assets = [0.82, 0.45, 1 / 3, 0.15, 0.5].map((x, i) =>
    factory.asset({
      ownerId: data.user.id,
      width: 1000,
      height: 1000,
      originalFileName: 'Portrait-' + i + '.jpg',
      visibility: i === 4 ? AssetVisibility.Archive : AssetVisibility.Timeline,
      exifInfo: { fNumber: 2.8, exposureTime: '1/500', iso: 200, focalLength: 35 + i },
    }),
  );
  data.addAssets(assets);
  const items: FramingEntry[] = assets.slice(0, 3).map(({ id }, i) => {
    const x = [0.82, 0.45, 1 / 3][i];
    return {
      id,
      version: 'frame-' + i,
      portrait: 0.1,
      snow: 0,
      analysis: {
        width: 1000,
        height: 1000,
        points: [
          { kind: 'person', x, y: 0.5, confidence: 0.9, box: { x: x - 0.1, y: 0.1, width: 0.2, height: 0.8 } },
          { kind: 'face', x, y: 0.34, confidence: 0.9, box: { x: x - 0.08, y: 0.24, width: 0.16, height: 0.18 } },
          { kind: 'eye', x: x - 0.03, y: 0.3, confidence: 0.9 },
          { kind: 'eye', x: x + 0.03, y: 0.3, confidence: 0.9 },
        ],
      },
    };
  });
  const batches: string[][] = [];
  await context.route('**/api/fork/search/collection', (r) => {
    const { page } = r.request().postDataJSON();
    return r.fulfill({
      json: { items: page === 1 ? assets.slice(0, 2) : assets.slice(1), hasNext: page === 1, total: 5 },
    });
  });
  await context.route('**/api/fork/framing/**', (r) => {
    const req = r.request();
    if (req.url().endsWith('/batch')) {
      expect(req.method()).toBe('POST');
      batches.push(req.postDataJSON().ids);
      return r.fulfill({ json: { items: items.toReversed() } });
    }
    expect(req.method()).toBe('GET');
    return r.fulfill({ json: items.find((item) => req.url().endsWith(item.id)) });
  });
  await context.route('**/api/assets/*/thumbnail**', (r) =>
    r.fulfill({
      contentType: 'image/svg+xml',
      body: '<svg xmlns="http://www.w3.org/2000/svg" width="1000" height="1000"><rect width="1000" height="1000" fill="#467"/></svg>',
    }),
  );
  await page.goto(Route.explore('人像照片'));
  const rule = page.getByRole('combobox', { name: 'portrait_sort.title' });
  const anchor = page.getByRole('combobox', { name: 'portrait_sort.anchor' });
  const cards = page.getByTestId('portrait-results').locator('[data-portrait]');
  const flip = page.getByTestId('portrait-direction');
  await expect(rule).toHaveValue('default');
  expect(batches).toHaveLength(0);
  await rule.selectOption('thirdsLine');
  await expect(cards).toHaveCount(3);
  expect(batches).toEqual([assets.slice(0, 4).map((a) => a.id)]);
  await expect(cards.first()).toHaveAttribute('data-portrait', assets[2].id);
  await expect(page.locator('main details img')).toHaveCount(2);
  await page.getByRole('button', { name: 'portrait_sort.guides' }).click();
  await expect(cards.first().getByTestId('portrait-grid')).toBeVisible();
  await flip.click();
  await expect(cards.first()).toHaveAttribute('data-portrait', assets[0].id);
  await cards.first().click();
  await expect(page.getByTestId('composition-thirdsLine')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByTestId('composition-ranked')).toBeVisible();
  await expect(page.getByTestId('composition-measure')).toContainText('15.3%');
  await page.getByTestId('composition-align').click();
  await page.keyboard.press('Escape');
  await rule.selectOption('eyeLine');
  await expect(anchor).toBeDisabled();
  await expect(anchor).toHaveValue('eyes');
  await cards.first().click();
  await expect(page.getByTestId('composition-eyes1')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByTestId('composition-measure')).toContainText('3.3%');
  await page.keyboard.press('Escape');
  await rule.selectOption('golden');
  await expect(cards.first()).toHaveAttribute('data-portrait', assets[0].id);
  await rule.selectOption('center');
  await flip.click();
  await expect(cards.first()).toHaveAttribute('data-portrait', assets[1].id);
  await anchor.selectOption('manual');
  await expect(cards).toHaveCount(0);
  await expect(page.locator('main details img')).toHaveCount(5);
  await anchor.selectOption('body');
  await page.setViewportSize({ width: 390, height: 844 });
  const main = page.getByRole('main');
  expect(await main.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
  await page.getByRole('button', { name: 'framing.pair', exact: true }).click();
  await cards.first().click();
  await flip.click();
  await cards.first().click();
  await page.getByRole('button', { name: /framing.start/ }).click();
  await expect(page.getByTestId('framing-pick-A')).toBeEnabled();
  await expect(page.getByTestId('framing-results')).toHaveCount(0);
  await page.keyboard.press('a');
  await expect(page.getByTestId('framing-results')).toContainText('portrait_sort.rules.center');
  await page.getByTestId('framing-review-A').click();
  await expect(page.getByTestId('composition-center')).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.press('Escape');
  await rule.selectOption('default');
  await expect(cards).toHaveCount(0);
  expect(batches).toHaveLength(1);
});

test('failed portrait batch retries without losing the original theme', async ({ page, data, context, logger }) => {
  const photo = factory.asset({ ownerId: data.user.id });
  data.addAssets([photo]);
  await context.route('**/api/fork/search/collection', (r) => r.fulfill({ json: { items: [photo], hasNext: false } }));
  let calls = 0;
  await context.route('**/api/fork/framing/batch', (r) =>
    ++calls === 1 ? r.fulfill({ status: 503 }) : r.fulfill({ json: { items: [] } }),
  );
  await page.goto(Route.explore('人像照片'));
  const rule = page.getByRole('combobox', { name: 'portrait_sort.title' });
  await rule.selectOption('thirds');
  await page.getByRole('button', { name: 'retry' }).click();
  await expect(page.locator('main details img')).toHaveCount(1);
  expect(logger.error).toHaveBeenCalledWith(/503/);
  await rule.selectOption('default');
  await expect(page.locator('[data-thumbnail-focus-container][data-asset="' + photo.id + '"]')).toBeVisible();
});
