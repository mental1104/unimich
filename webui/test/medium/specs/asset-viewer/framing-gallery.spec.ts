import type { Correction, FramingEntry } from '#lib/queries/framing.query.ts';
import { Route } from '#lib/route.ts';
import type { MockData } from '#test/common/data.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import type { BrowserContext } from '@playwright/test';

test.beforeEach(async ({ api, context }) => {
  await context.route('**/api/fork/photography/**', (route) =>
    route.fulfill({
      json: route.request().url().endsWith('/fields')
        ? []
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
  await context.route('**/api/fork/photography/preference', (route) => route.fulfill({ status: 204 }));
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders: [], presets: [] } }));
  await context.route('**/api/fork/search-presets', (r) => r.fulfill({ json: [] }));
  await context.route('**/api/fork/album-categories', (r) =>
    r.fulfill({ json: { categories: [], groups: [], timelineExclusions: [] } }),
  );
});

async function gallery(context: BrowserContext, data: MockData, rejectFirst = false) {
  const assets = [35, 85, 50].map((focalLength, i) =>
    factory.asset({
      width: 1200,
      height: 800,
      originalFileName: 'Sample-' + i + '.jpg',
      exifInfo: { fNumber: 2.8, exposureTime: '1/500', iso: 200, focalLength },
    }),
  );
  data.addAssets(assets);
  const items: FramingEntry[] = assets.map(({ id }, i) => ({
    id,
    version: 'sample-' + i,
    snow: 0.7,
    portrait: 0.8,
    analysis: {
      width: 1200,
      height: 800,
      points: [
        { kind: 'peak', x: 0.31, y: 0.24, confidence: 0.64 },
        { kind: 'eye', x: 0.66, y: 0.41, confidence: 0.79 },
      ],
    },
  }));
  const requests: string[] = [];
  const writes: Correction[] = [];
  await context.route('**/api/fork/search/explore', (route) => {
    const { mode } = route.request().postDataJSON();
    if (mode === 'topics') return route.fulfill({ json: { themes: {} } });
    if (mode === 'covers') {
      const cover = { ids: assets.map((asset) => asset.id), total: assets.length };
      return route.fulfill({ json: { themes: { all: cover, snow: cover, portrait: cover } } });
    }
    expect(mode).toBe('page');
    return route.fulfill({ json: { items: assets, total: assets.length, hasNext: false } });
  });
  await context.route('**/api/fork/framing**', async (route) => {
    const req = route.request();
    const { pathname, searchParams } = new URL(req.url());
    if (pathname === '/api/fork/framing/subjects') return route.fulfill({ json: { items: [], nextOffset: null } });
    if (pathname === '/api/fork/framing') {
      const topic = searchParams.get('topic');
      const mode = searchParams.get('mode');
      const offset = Number(searchParams.get('offset'));
      const limit = Number(searchParams.get('limit'));
      requests.push([topic, mode, offset, limit].join('/'));
      const list = items.filter((item) => item.snowLabel !== 'no' || topic !== 'snow');
      // 模拟两页之间排序变化，第二页含上页最后一张。
      if (mode === 'all')
        return route.fulfill({
          json: offset === 0 ? { items: list.slice(0, 2), nextOffset: 2 } : { items: list.slice(1), nextOffset: null },
        });
      return route.fulfill({ json: { items: mode === 'review' ? list.slice(-1) : list, nextOffset: null } });
    }
    const item = items.find((entry) => pathname.endsWith('/' + entry.id));
    if (!item) return route.fulfill({ status: 404 });
    if (req.method() === 'PUT') {
      const body = req.postDataJSON() as Correction;
      writes.push(body);
      if (rejectFirst && writes.length === 1) return route.fulfill({ status: 409, json: { message: 'Conflict' } });
      item[body.topic === 'snow' ? 'snowLabel' : 'portraitLabel'] = body.label === 'reset' ? undefined : body.label;
    }
    return route.fulfill({ json: item });
  });
  return { assets, requests, writes };
}

test('Photo review keeps its three activities while Explore themes open composition review with deduplicated pagination', async ({
  page,
  context,
  data,
}) => {
  const { assets, requests } = await gallery(context, data);
  await page.goto(Route.explore());
  const main = page.getByRole('main');
  await expect(main.getByTestId('explore-photography')).toBeVisible();
  await expect.poll(() => requests).toEqual(['portrait/featured/0/8']);
  const nav = page.getByRole('navigation', { name: 'primary' });
  await expect(nav.getByRole('link', { name: 'photography.title', exact: true })).toHaveCount(0);
  await context.route('**/api/fork/photography/gear', (route) =>
    route.fulfill({ json: { revision: 'v', cameras: [] } }),
  );
  await main.getByTestId('explore-photography').click();
  await expect(main.getByTestId('enroll')).toBeVisible();
  await expect(page).toHaveURL(Route.photography());
  await expect(main.getByTestId('review-subjects')).toHaveCount(0);
  await page.goto(Route.photography('discovery'));
  await expect(main.getByTestId('featured-photo')).toBeVisible();
  await expect(main.getByTestId('review-subjects')).toHaveAttribute('href', Route.photography('subjects'));
  await main.getByRole('button', { name: 'next', exact: true }).click();
  await expect(main.getByTestId('featured-photo').locator('img').first()).toHaveAttribute(
    'src',
    new RegExp(assets[1].id),
  );
  await main.getByTestId('featured-photo').click();
  await expect(page.getByTestId('composition-review')).toBeVisible();
  await page.keyboard.press('Escape');
  await main.getByRole('button', { name: 'framing.portrait', exact: true }).click();
  await expect(main.getByRole('link', { name: 'photography_research.series' })).toHaveAttribute(
    'href',
    Route.explore('人像照片') + '&review=1',
  );
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(main.getByTestId('featured-photo')).toBeInViewport();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.setViewportSize({ width: 1280, height: 900 });

  await page.goto(Route.explore('雪山'));
  const reviewLink = main.getByRole('link', { name: 'composition_review.title', exact: true });
  await expect(reviewLink).toHaveAttribute('href', Route.explore('雪山') + '&review=1');
  await reviewLink.click();
  await expect(page).toHaveURL(Route.explore('雪山') + '&review=1');
  const cards = main.getByRole('button', { name: /^composition_review\.title \d+$/ });
  await expect(cards).toHaveCount(3);
  await main.getByRole('button', { name: 'framing.all', exact: true }).click();
  await expect(cards).toHaveCount(2);
  const more = main.getByRole('button', { name: 'framing.more' });
  await more.click();
  await expect(cards).toHaveCount(3);
  await expect(cards.last().locator('img')).toHaveAttribute('src', new RegExp(assets[2].id));
  await expect(more).toHaveCount(0);
  await main.getByRole('button', { name: 'framing.review', exact: true }).click();
  await expect(cards).toHaveCount(1);
  await expect(cards.first().locator('img')).toHaveAttribute('src', new RegExp(assets[2].id));
  expect(requests.slice(-4)).toEqual(['snow/featured/0/48', 'snow/all/0/48', 'snow/all/2/48', 'snow/review/0/48']);
  await main.locator('a[href="' + Route.explore('雪山') + '"]').click();
  await expect(page).toHaveURL(Route.explore('雪山'));
  await expect(reviewLink).toBeVisible();
});

test('snow review preserves the old label on conflict then refreshes the gallery on success', async ({
  page,
  context,
  data,
  logger,
  api,
}) => {
  const { requests, writes, assets } = await gallery(context, data, true);
  await page.goto(Route.explore('snow'));
  await expect(page).toHaveURL(Route.explore('雪山') + '&review=1');
  const first = page.getByRole('button', { name: 'composition_review.title 1', exact: true });
  await first.click();
  const review = page.getByTestId('composition-review');
  await expect(page.getByTestId('composition-peak1')).toHaveAttribute('aria-pressed', 'true');
  const reject = review.getByRole('button', { name: 'framing.snow · framing.no', exact: true });
  await reject.click();
  await expect(review).toContainText('framing.write_failed');
  await expect(reject).toHaveAttribute('aria-pressed', 'false');
  expect(logger.error).toHaveBeenCalledWith(/409/);
  await reject.click();
  await expect(review).toContainText('framing.saved');
  await expect(reject).toHaveAttribute('aria-pressed', 'true');
  expect(writes).toEqual(Array.from({ length: 2 }, () => ({ topic: 'snow', label: 'no', version: 'sample-0' })));
  await page.keyboard.press('Escape');
  await expect(review).toHaveCount(0);
  await expect(first.locator('img')).toHaveAttribute('src', new RegExp(assets[1].id));
  expect(requests).toEqual(['snow/featured/0/48', 'snow/featured/0/48']);
  expect(api.updateAsset).not.toHaveBeenCalled();
});

test('portrait blind comparison reveals settings after a choice and opens the correct photo for review', async ({
  page,
  context,
  data,
}) => {
  const { writes, requests, assets } = await gallery(context, data);
  await page.goto(Route.explore('portrait'));
  await expect(page).toHaveURL(Route.explore('人像照片') + '&review=1');
  const main = page.getByRole('main');
  await main.getByRole('button', { name: 'framing.pair', exact: true }).click();
  const start = main.getByRole('button', { name: /^framing\.start/ });
  const card = (n: number) => main.getByRole('button', { name: 'composition_review.title ' + n, exact: true });
  await card(2).click();
  await expect(card(2)).toHaveAttribute('aria-pressed', 'true');
  await expect(card(2)).toContainText('A');
  await expect(start).toBeDisabled();
  await card(1).click();
  await expect(card(3)).toBeDisabled();
  await expect(card(1)).toContainText('B');
  await expect(card(2)).toBeEnabled();
  await start.click();
  const pair = page.getByTestId('framing-pair');
  await expect(page.getByTestId('framing-pick-B')).toBeEnabled();
  await expect(pair).not.toContainText(/35 mm|85 mm|Sample-/);
  await expect(page.getByTestId('framing-results')).toHaveCount(0);
  await page.keyboard.press('b');
  await expect(page.getByTestId('framing-pick-B')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByTestId('framing-results')).toContainText('85 mm');
  await expect(page.getByTestId('framing-results')).toContainText('35 mm');
  await expect(page.getByTestId('framing-results')).toContainText('framing_pair.focal');
  await page.getByTestId('framing-review-B').click();
  await expect(pair).toHaveCount(0);
  const review = page.getByTestId('composition-review');
  await expect(review).toContainText(assets[0].originalFileName);
  await expect(page.getByTestId('composition-eye1')).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.press('Escape');
  await expect(review).toHaveCount(0);
  await expect(main.getByRole('button', { name: 'framing.pair', exact: true })).toBeVisible();
  expect(requests).toEqual(['portrait/featured/0/48']);
  expect(writes).toHaveLength(0);
});

test('legacy photography links open the matching composition review and return to its theme', async ({
  page,
  context,
  data,
}) => {
  await gallery(context, data);
  const main = page.getByRole('main');
  for (const [legacy, theme] of [
    ['snow', '雪山'],
    ['portrait', '人像照片'],
  ]) {
    await page.goto(Route.photography(legacy));
    await expect(page).toHaveURL(Route.explore(theme) + '&review=1');
    await expect(main.getByRole('button', { name: 'framing.pair', exact: true })).toBeVisible();
    await main.locator('a[href="' + Route.explore(theme) + '"]').click();
    await expect(page).toHaveURL(Route.explore(theme));
    await expect(main.getByRole('link', { name: 'composition_review.title', exact: true })).toBeVisible();
  }
});

test('legacy Explore themes preserve their selected photo across redirect', async ({ page, context, data, app }) => {
  const { assets } = await gallery(context, data);
  const photo = assets[0];
  for (const [legacy, theme] of [
    ['latest', 'all'],
    ['山川与雪山', '山川'],
  ]) {
    await page.goto(Route.explore(legacy, photo.id));
    await expect(page).toHaveURL(Route.explore(theme, photo.id));
    await app.viewer.waitForAsset(photo);
    await page.keyboard.press('Escape');
    await expect(page).toHaveURL(Route.explore(theme));
  }
});

test('semantic topics shuffle independently and open the shared explore gallery', async ({ page, context, data }) => {
  const { assets } = await gallery(context, data);
  const seeds: number[] = [];
  const pages: string[] = [];
  await context.route('**/api/fork/search/explore', (route) => {
    const input = route.request().postDataJSON();
    if (input.mode === 'topics') {
      seeds.push(input.seed);
      return route.fulfill({
        json: {
          themes: { 'semantic:dog': { zh: '狗', en: 'dog', total: assets.length, ids: assets.map((a) => a.id) } },
        },
      });
    }
    pages.push(input.theme);
    return route.fulfill({ json: { items: assets, total: assets.length, hasNext: false } });
  });
  await page.goto(Route.explore());
  const block = page.getByTestId('explore-topics');
  const card = block.getByRole('link', { name: 'dog' });
  await expect(card).toHaveAttribute('href', Route.explore('semantic:dog'));
  await expect(block).toContainText(String(assets.length));
  await block.getByRole('button').click();
  await expect.poll(() => new Set(seeds).size).toBe(2);
  await card.click();
  await expect(page).toHaveURL(Route.explore('semantic:dog'));
  await expect.poll(() => pages).toEqual(['semantic:dog']);
  await expect(page.getByRole('main').getByText('dog', { exact: true }).first()).toBeVisible();
  await page.goBack();
  await expect(card).toBeVisible();
  await expect.poll(() => new Set(seeds).size).toBeGreaterThan(2);
});
