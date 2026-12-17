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

test('Search themes open composition review with deduplicated pagination', async ({ page, context, data }) => {
  const { assets, requests } = await gallery(context, data);
  const main = page.getByRole('main');
  await page.goto(Route.themeSearch('雪山'));
  const reviewLink = main.getByRole('link', { name: 'composition_review.title', exact: true });
  await expect(reviewLink).toHaveAttribute('href', Route.themeSearch('雪山') + '&review=1');
  await reviewLink.click();
  await expect(page).toHaveURL(Route.themeSearch('雪山') + '&review=1');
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
  await main.locator('a[href="' + Route.themeSearch('雪山') + '"]').click();
  await expect(page).toHaveURL(Route.themeSearch('雪山'));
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
  await page.goto(Route.themeSearch('雪山') + '&review=1');
  await expect(page).toHaveURL(Route.themeSearch('雪山') + '&review=1');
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
  await page.goto(Route.themeSearch('人像照片') + '&review=1');
  await expect(page).toHaveURL(Route.themeSearch('人像照片') + '&review=1');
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

test('search links open the matching composition review and return to its theme', async ({ page, context, data }) => {
  await gallery(context, data);
  const main = page.getByRole('main');
  for (const [_, theme] of [
    ['snow', '雪山'],
    ['portrait', '人像照片'],
  ]) {
    await page.goto(Route.themeSearch(theme) + '&review=1');
    await expect(page).toHaveURL(Route.themeSearch(theme) + '&review=1');
    await expect(main.getByRole('button', { name: 'framing.pair', exact: true })).toBeVisible();
    await main.locator('a[href="' + Route.themeSearch(theme) + '"]').click();
    await expect(page).toHaveURL(Route.themeSearch(theme));
    await expect(main.getByRole('link', { name: 'composition_review.title', exact: true })).toBeVisible();
  }
});

test('legacy Explore links isolate the selected photo and return to aggregate counts', async ({
  page,
  context,
  data,
  app,
}) => {
  const { assets } = await gallery(context, data);
  const photo = assets[0];
  for (const [legacy, theme] of [
    ['latest', 'all'],
    ['山川与雪山', '山川'],
  ]) {
    await page.goto(Route.explore(legacy, photo.id));
    await expect(page).toHaveURL(Route.explore(legacy, photo.id));
    await app.viewer.waitForAsset(photo);
    await page.keyboard.press('Escape');
    await expect(page).toHaveURL(Route.explore(theme));
  }
});

test('semantic topics show aggregate counts and load photos only through search', async ({ page, context, data }) => {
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
    if (input.mode === 'covers') return route.fulfill({ json: { themes: { all: { total: assets.length, ids: [] } } } });
    pages.push(input.theme);
    return route.fulfill({ json: { items: assets, total: assets.length, hasNext: false } });
  });
  await page.goto(Route.explore('semantic:dog'));
  const block = page.getByTestId('explore-topics');
  await expect(block).toContainText('dog');
  await expect(block).toContainText(String(assets.length));
  await expect(block.locator('img')).toHaveCount(0);
  const card = block.getByRole('link');
  await expect(card).toHaveAttribute('href', Route.themeSearch('semantic:dog'));
  expect(seeds).toHaveLength(1);
  expect(pages).toHaveLength(0);
  await page.goto(Route.themeSearch('semantic:dog'));
  await expect.poll(() => pages).toEqual(['semantic:dog']);
  await expect(page.getByRole('main').getByText('dog', { exact: true }).first()).toBeVisible();
});

test('explore home rotates featured photos, shuffles eight topics and reuses search', async ({
  page,
  context,
  data,
}) => {
  const { assets } = await gallery(context, data);
  const keys = [
    'lake',
    'forest',
    'milky_way',
    'golden_sunlit_snow_peaks',
    'cat',
    'dog',
    'food',
    'bridge',
    'waterfall',
    'flowers',
    'snow_covered_mountains',
    'mountains',
    'starry_sky',
    'blue_sky',
    'moon',
    'sunset',
  ];
  const themes = Object.fromEntries(
    keys.map((key, i) => [
      'semantic:' + key,
      { zh: key, en: key, total: 3, ids: [assets[i % 3].id, assets[(i + 1) % 3].id] },
    ]),
  );
  const requests: string[] = [];
  await context.route('**/api/fork/search/explore', (route) => {
    const { mode, theme } = route.request().postDataJSON();
    requests.push(theme ?? mode);
    return route.fulfill({
      json: mode === 'topics' ? { themes } : { items: assets, total: assets.length, hasNext: false },
    });
  });
  await page.goto(Route.explore());
  const hero = page
    .getByRole('main')
    .locator('section')
    .filter({ has: page.getByTestId('explore-rediscover') });
  await expect(hero).toContainText('golden_sunlit_snow_peaks');
  await hero.getByRole('button').last().click();
  await expect(hero).toContainText('lake');
  const block = page.getByTestId('explore-topics');
  const links = block.getByRole('link');
  await expect(links).toHaveCount(8);
  const first = await links.allTextContents();
  await block.getByRole('button').first().click();
  await expect
    .poll(async () => {
      const visible = await links.allTextContents();
      return visible.filter((x) => first.includes(x));
    })
    .toHaveLength(0);
  await block.getByRole('button').last().click();
  await expect(links).toHaveCount(16);
  expect(requests.sort()).toEqual(['stories', 'topics']);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await block.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
  await page.setViewportSize({ width: 1280, height: 800 });
  await links.filter({ hasText: 'dog' }).click();
  await expect(page).toHaveURL(Route.themeSearch('semantic:dog'));
  await expect.poll(() => requests.includes('semantic:dog')).toBe(true);
});

test('explore follows the server story order and walks from a selected photo', async ({ page, context, data }) => {
  const { assets } = await gallery(context, data);
  const photos = assets.slice(0, 3).map(({ id }, i) => ({ id, day: `202${i}-03-01`, revision: 1 }));
  await context.route('**/api/fork/search/explore', (route) => {
    const { mode, anchor } = route.request().postDataJSON();
    if (mode !== 'stories') return route.fulfill({ json: { themes: {} } });
    const items = anchor ? [photos.find((p) => p.id === anchor), ...photos.filter((p) => p.id !== anchor)] : photos;
    return route.fulfill({
      json: { stories: [{ kind: 'walk', zh: '画面漫游', en: 'Visual journey', photos: items }] },
    });
  });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(Route.explore());
  const home = page.getByTestId('explore-stories');
  await home.getByText(photos[1].day).click();
  const modal = page.getByRole('dialog');
  await expect(modal.getByRole('link')).toHaveText(photos[1].day);
  await modal.getByText(photos[0].day).click();
  await expect(modal.getByRole('link')).toHaveText(photos[0].day);
  await modal.getByRole('button', { name: 'Back' }).click();
  await expect(modal.getByRole('link')).toHaveText(photos[1].day);
  await page.keyboard.press('Escape');
  await expect(modal).toBeHidden();
});

test('explore opens pending albums on demand and returns even with no topics', async ({ page, context }) => {
  await context.route('**/api/fork/search/explore', (route) => route.fulfill({ json: { themes: {}, stories: [] } }));
  let requests = 0;
  await context.route('**/api/fork/search/collection', (route) => {
    requests++;
    return route.fulfill({ json: { items: [], total: 0, hasNext: false } });
  });

  await page.goto(Route.explore());
  const entry = page.getByRole('link', { name: 'pending_albums', exact: true });
  await expect(entry).toBeVisible();
  expect(requests).toBe(0);
  await entry.click();
  await expect(page).toHaveURL(Route.pendingAlbums());
  await expect(page.getByRole('heading', { name: 'pending_albums' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'pending_groups' })).toBeVisible();
  await expect.poll(() => requests).toBeGreaterThan(0);
  await page.getByRole('main').getByRole('link', { name: 'explore', exact: true }).click();
  await expect(page).toHaveURL(Route.explore());
  await expect(entry).toBeVisible();
});
