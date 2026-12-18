import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AssetTypeEnum } from '@immich/sdk';

const response = (items: unknown[], nextCursor: string | null, phase = 'text', semanticStatus = 'pending') => ({
  albums: { items: [] },
  assets: { items, nextCursor },
  phase,
  semanticStatus,
});

test.beforeEach(async ({ api, context }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await context.addInitScript(() => {
    if (location.protocol.startsWith('http')) localStorage.setItem('immich.scene-stacks', 'false');
  });
});

test('wheel scrolls search results independently of the document', async ({ page, context, data, app }) => {
  const items = Array.from({ length: 100 }, (_, i) =>
    factory.asset({ ownerId: data.user.id, originalFileName: 'wheel-' + i + '.jpg' }),
  );
  data.addAssets(items);
  await context.route('**/api/fork/search/unified', (r) =>
    r.fulfill({ json: response(items, null, 'text', 'disabled') }),
  );
  await page.goto(Route.photos());
  const input = page.locator('#main-search-bar:visible');
  await input.fill('wheel');
  await input.press('Enter');
  const first = page.locator(`#search-content [data-asset="${items[0].id}"]`).first();
  await expect(first).toBeInViewport();
  await page.evaluate(() => {
    document.documentElement.style.overflow = 'hidden';
    document.body.style.overflow = 'hidden';
  });
  await page.mouse.move(500, 430);
  await page.mouse.wheel(0, 850);
  await expect(first).not.toBeInViewport();
  const thumbnails = page.locator('#search-content [data-thumbnail-focus-container]');
  const index = await thumbnails.evaluateAll((nodes) =>
    nodes.findIndex((node) => {
      const rect = node.getBoundingClientRect();
      return rect.top > 150 && rect.bottom < innerHeight;
    }),
  );
  expect(index).toBeGreaterThanOrEqual(0);
  const id = await thumbnails.nth(index).getAttribute('data-asset');
  await thumbnails.nth(index).click();
  await expect(page).toHaveURL(/search\/photos\//);
  await expect(page.locator('#search-content')).toBeHidden();
  await app.viewer.waitForAsset(items.find((item) => item.id === id)!);
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(/search\?/);
  await expect(input).toBeVisible();
  await expect
    .poll(() => page.locator('#search-content').evaluate((el) => el.getBoundingClientRect().top))
    .toBeLessThan(-300);
  await expect(first).not.toBeInViewport();
  await page.mouse.wheel(0, -850);
  await expect(first).toBeInViewport();
  await page.mouse.wheel(0, 850);
  await expect(first).not.toBeInViewport();
  await input.fill('second');
  await input.press('Enter');
  await expect(first).toBeInViewport();
});

test('pages through all text before appending delayed semantic results', async ({ page, context, data }, info) => {
  const assets = Array.from({ length: 104 }, (_, i) =>
    factory.asset({ ownerId: data.user.id, originalFileName: `Unified-${i}.jpg` }),
  );
  data.addAssets(assets);
  const calls: string[] = [];
  let ready = false;
  await context.route('**/api/fork/search/unified', async (route) => {
    if (route.request().method() === 'DELETE') {
      await route.fulfill({ status: 204 });
      return;
    }
    const body = route.request().postDataJSON();
    expect(body.query).toBe('needle');
    const cursor = body.unifiedCursor ?? 'first';
    calls.push(cursor);
    const result =
      cursor === 'first'
        ? response(assets.slice(0, 100), 'text-tail')
        : cursor === 'text-tail'
          ? response(assets.slice(100, 102), 'semantic-zero')
          : ready
            ? response(assets.slice(102), null, 'semantic', 'ready')
            : response([], 'semantic-zero', 'semantic');
    await route.fulfill({ json: result });
  });
  await page.goto(Route.search({ originalFileName: 'needle' }));
  const thumbnail = (id: string) => page.locator(`[data-thumbnail-focus-container][data-asset="${id}"]`);
  await expect(thumbnail(assets[0].id)).toBeVisible();
  await expect.poll(() => calls.includes('first')).toBe(true);
  await page.mouse.move(500, 430);
  await page.mouse.wheel(0, 30_000);
  await expect.poll(() => calls.includes('text-tail')).toBe(true);
  await expect.poll(() => calls.includes('semantic-zero')).toBe(true);
  await expect(page.getByRole('status').filter({ hasText: 'search_semantic_pending' })).toBeVisible();
  await page.screenshot({ path: info.outputPath('semantic-pending.png') });
  ready = true;
  await expect.poll(() => calls.filter((value) => value === 'semantic-zero').length).toBeGreaterThan(1);
  await page.mouse.move(500, 430);
  await page.mouse.wheel(0, 30_000);
  await expect(thumbnail(assets[103].id)).toBeVisible();
  await expect(page.getByRole('status').filter({ hasText: 'search_semantic_pending' })).toHaveCount(0);
  const visibleIDs = await page
    .locator('#search-content [data-thumbnail-focus-container]')
    .evaluateAll((nodes) => nodes.map((node) => (node as HTMLElement).dataset.asset));
  expect(new Set(visibleIDs).size).toBe(visibleIDs.length);
  expect(calls.indexOf('text-tail')).toBeLessThan(calls.indexOf('semantic-zero'));
});

test('new text cancels stale results and offers no selectable text modes', async ({ page, context, data }) => {
  const old = factory.asset({ ownerId: data.user.id });
  const current = factory.asset({ ownerId: data.user.id });
  data.addAssets(old, current);
  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  await context.route('**/api/fork/search/unified', async (route) => {
    if (route.request().method() === 'DELETE') {
      await route.fulfill({ status: 204 });
      return;
    }
    const body = route.request().postDataJSON();
    if (body.query === 'old-query') {
      await gate;
      await route.fulfill({ json: response([old], null, 'text', 'disabled') }).catch(() => {});
    } else await route.fulfill({ json: response([current], null, 'text', 'disabled') });
  });
  await page.goto(Route.search({ originalFileName: 'old-query' }));
  const input = page.getByRole('combobox', { name: 'search_your_photos' });
  await input.fill('new-query');
  for (const mode of ['file_name_text', 'search_photo_note', 'full_path_or_folder', 'ocr', 'search_smart_visual']) {
    await expect(page.getByRole('button', { name: mode, exact: true })).toHaveCount(0);
  }
  await input.press('Enter');
  await expect(page.locator(`[data-thumbnail-focus-container][data-asset="${current.id}"]`)).toBeVisible();
  release();
  await expect(page.locator(`[data-thumbnail-focus-container][data-asset="${old.id}"]`)).toHaveCount(0);
});

test('filter-only search stays on metadata and preserves exposure bounds', async ({ page, context, api, data }) => {
  const asset = factory.asset({ ownerId: data.user.id });
  data.addAssets(asset);
  let unifiedCalls = 0;
  await context.route('**/api/fork/search/unified', async (route) => {
    if (route.request().method() === 'DELETE') {
      await route.fulfill({ status: 204 });
      return;
    }
    unifiedCalls++;
    await route.fulfill({ status: 500 });
  });
  await page.goto(Route.search({ filter: { iso: { gte: 800, lte: 1600 } } }));
  await expect(page.locator(`[data-thumbnail-focus-container][data-asset="${asset.id}"]`)).toBeVisible();
  expect(api.searchAssets).toHaveBeenCalledWith({
    body: expect.objectContaining({ filter: expect.objectContaining({ iso: { gte: 800, lte: 1600 } }) }),
  });
  expect(unifiedCalls).toBe(0);
});

test('semantic failure keeps text visible and retries only on request', async ({ page, context, data }) => {
  const text = factory.asset({ ownerId: data.user.id });
  const visual = factory.asset({ ownerId: data.user.id });
  data.addAssets(text, visual);
  let retries = 0;
  await context.route('**/api/fork/search/unified', async (route) => {
    if (route.request().method() === 'DELETE') {
      await route.fulfill({ status: 204 });
      return;
    }
    const body = route.request().postDataJSON();
    if (!body.unifiedCursor) return route.fulfill({ json: response([text], 'retry-cursor') });
    if (body.retrySemantic) {
      retries++;
      return route.fulfill({ json: response([visual], null, 'semantic', 'ready') });
    }
    return route.fulfill({ json: response([], 'retry-cursor', 'semantic', 'failed') });
  });
  await page.goto(Route.search({ query: 'trip' }));
  await expect(page.getByRole('alert').filter({ hasText: 'search_semantic_failed' })).toBeVisible();
  await expect(page.locator(`[data-asset="${text.id}"]`)).toBeVisible();
  expect(retries).toBe(0);
  await page.getByRole('button', { name: 'retry', exact: true }).click();
  await expect(page.locator(`[data-asset="${visual.id}"]`)).toBeVisible();
  await expect(page.locator(`[data-asset="${text.id}"]`)).toBeVisible();
  expect(retries).toBe(1);
});

test('expiry preserves photos until an explicit new search', async ({ page, context, data, logger }) => {
  const old = factory.asset({ ownerId: data.user.id });
  const fresh = factory.asset({ ownerId: data.user.id });
  data.addAssets(old, fresh);
  let starts = 0;
  await context.route('**/api/fork/search/unified', async (route) => {
    if (route.request().method() === 'DELETE') {
      await route.fulfill({ status: 204 });
      return;
    }
    const body = route.request().postDataJSON();
    if (body.unifiedCursor) return route.fulfill({ status: 409, json: { message: 'Search expired' } });
    starts++;
    return route.fulfill({
      json: starts === 1 ? response([old], 'expired') : response([fresh], null, 'text', 'disabled'),
    });
  });
  await page.goto(Route.search({ query: 'trip' }));
  await expect(page.getByRole('alert').filter({ hasText: 'search_expired' })).toBeVisible();
  expect(logger.error).toHaveBeenCalledWith(/409/);
  await expect(page.locator(`[data-asset="${old.id}"]`)).toBeVisible();
  expect(starts).toBe(1);
  await page.getByRole('button', { name: 'search_restart', exact: true }).click();
  await expect(page.locator(`[data-asset="${fresh.id}"]`)).toBeVisible();
  await expect(page.locator(`[data-asset="${old.id}"]`)).toHaveCount(0);
  expect(starts).toBe(2);
});

test('dialogue previews load more matches and seek once', async ({ page, context, data }) => {
  const video = factory.asset({ ownerId: data.user.id, type: AssetTypeEnum.Video });
  data.addAssets([video]);
  const cue = { ordinal: 2, startMs: 3000, endMs: 4200, text: 'test dialogue' };
  await context.route('**/api/fork/search/unified', (r) =>
    r.fulfill({
      json: { ...response([video], null, 'text', 'disabled'), speech: { [video.id]: { total: 2, cues: [cue] } } },
    }),
  );
  await context.route('**/api/fork/search/transcript/' + video.id + '?after=2', (r) =>
    r.fulfill({
      json: { total: 1, cues: [{ ...cue, ordinal: 4, startMs: 12_340, endMs: 15_000, text: 'test again' }] },
    }),
  );
  await page.goto(Route.photos());
  const input = page.locator('#main-search-bar:visible');
  await input.fill('test');
  await input.press('Enter');
  await expect(page.getByTitle('test dialogue')).toBeVisible();
  await page.getByText('+1', { exact: true }).click();
  await page.getByText('test again').click();
  await expect(page).toHaveURL(/search\/photos\//);
  const player = page.locator('video:visible,hls-video:visible').first();
  await expect(player).toBeVisible();
  await player.evaluate((el) => {
    Object.defineProperty(el, 'currentTime', { value: 0, writable: true });
    el.dispatchEvent(new Event('loadedmetadata'));
  });
  await expect.poll(() => player.evaluate((el) => (el as HTMLVideoElement).currentTime)).toBe(12.34);
  await player.evaluate((el) => {
    (el as HTMLVideoElement).currentTime = 20;
    el.dispatchEvent(new Event('loadedmetadata'));
  });
  await expect.poll(() => player.evaluate((el) => (el as HTMLVideoElement).currentTime)).toBe(20);
});
