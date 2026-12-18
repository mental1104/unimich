import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import type { BrowserContext, Page } from '@playwright/test';

const [first, second, third, smartId] = Array.from({ length: 4 }, () => crypto.randomUUID());
const smart = 'smart:' + smartId;
const folder = { id: crypto.randomUUID(), name: 'Region' };
const endpoint = '**/api/fork/album-categories/heading';
const orderEndpoint = '**/api/fork/album-categories/heading-order';

test.beforeEach(async ({ api, context, data }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const cover = factory.asset();
  data.addAssets(cover);
  data.addAlbums([
    factory.album({ id: first, albumName: 'Garden', customGroupName: folder.name }),
    factory.album({ id: second, albumName: 'Museum', customGroupName: folder.name }),
    factory.album({ id: third, albumName: 'Lake', customGroupName: folder.name }),
    factory.album({ albumName: 'Other trip', customGroupName: 'Elsewhere' }),
  ]);
  const rule = {
    id: smartId,
    name: 'Walks',
    folderId: folder.id,
    conditions: { make: 'Camera' },
    coverAssetId: cover.id,
  };
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [folder], presets: [rule] } }),
  );
});

async function openGroup(
  page: Page,
  context: BrowserContext,
  headings: Record<string, string> = {},
  headingOrders: Record<string, string[]> = {},
) {
  type Change = { groupName: string; keys: string[]; heading: string };
  type Order = { groupName: string; headings: string[] };
  const changes: Change[] = [];
  const orders: Order[] = [];
  await context.route('**/api/fork/album-categories', (route) =>
    route.fulfill({
      json: {
        categories: [],
        groups: [],
        ...(Object.keys(headings).length > 0 && { headings }),
        ...(Object.keys(headingOrders).length > 0 && { headingOrders }),
      },
    }),
  );
  await context.route(orderEndpoint, (route) => {
    expect(route.request().method()).toBe('PUT');
    const order: Order = route.request().postDataJSON();
    orders.push(order);
    headingOrders[order.groupName] = order.headings;
    return route.fulfill({ status: 204 });
  });
  await context.route(endpoint, (route) => {
    expect(route.request().method()).toBe('PUT');
    const { groupName, keys, heading }: Change = route.request().postDataJSON();
    changes.push({ groupName, keys: [...keys].sort(), heading });
    for (const key of keys) {
      if (heading) headings[key] = heading;
      else delete headings[key];
    }
    return route.fulfill({ status: 204 });
  });

  await page.goto(Route.albums());
  const nav = page.getByRole('navigation', { name: 'album_group_navigation' });
  await nav.getByRole('button', { name: /Region/ }).click();
  const main = page.getByRole('main');
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  const card = (name: string) => main.getByRole('link', { name, exact: true });
  const dialog = page.getByRole('dialog');
  const handles = main.locator('[data-heading-handle]');
  await expect(card('Walks')).toBeVisible();
  return {
    changes,
    orders,
    handles,
    order: () => handles.evaluateAll((nodes) => nodes.map((node) => (node as HTMLElement).dataset.headingHandle)),
    nav,
    button,
    card,
    dialog,
    titles: page.locator('main h3:not(a h3)'),
    input: dialog.getByRole('textbox'),
    save: dialog.locator('button[type=submit]'),
  };
}

test('sets one heading for mixed albums, edits the whole section and clears it without a fallback label', async ({
  page,
  context,
  api,
}) => {
  const { changes, nav, button, card, dialog, titles, input, save } = await openGroup(page, context);
  await expect(titles).toHaveCount(0);
  await button('select_albums').click();
  await card('Garden').click();
  await card('Walks').click();
  await button('album_heading_set').click();
  await input.fill('East');
  await save.click();
  await expect(dialog).toHaveCount(0);
  await expect(titles).toHaveText(['East']);
  await button('cancel_album_selection').click();
  await page.reload();
  await expect(titles).toHaveText(['East']);
  const cards = page.locator('[data-testid="album-card"],[data-testid="smart-album-card"]');
  await expect(cards).toHaveCount(4);
  await expect(cards.nth(0)).toContainText(/Museum|Lake/);
  await expect(cards.nth(1)).toContainText(/Museum|Lake/);
  await button('list').click();
  await expect(titles).toHaveText(['East']);
  await expect(page.getByRole('row').filter({ hasText: 'Garden' })).toBeVisible();
  await button('covers').click();
  await nav.getByRole('button', { name: /Elsewhere/ }).click();
  await expect(card('Other trip')).toBeVisible();
  await expect(titles).toHaveCount(0);
  await nav.getByRole('button', { name: /album_all_groups/ }).click();
  await expect(cards).toHaveCount(5);
  await expect(titles).toHaveCount(0);
  await nav.getByRole('button', { name: /Region/ }).click();
  await button('album_heading_edit').click();
  await expect(input).toHaveValue('East');
  await input.fill('West');
  await save.click();
  await expect(titles).toHaveText(['West']);
  await button('album_heading_edit').click();
  await dialog.getByRole('button', { name: 'album_heading_clear' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(titles).toHaveCount(0);
  await expect(cards).toHaveCount(4);
  expect(changes).toEqual(
    ['East', 'West', ''].map((heading) => ({ groupName: folder.name, keys: [first, smart].sort(), heading })),
  );
  expect(api.updateAlbumInfo).not.toHaveBeenCalled();
});

test('a rejected heading change keeps the original heading and the draft available for retry', async ({
  page,
  context,
  logger,
}) => {
  const { changes, button, titles, input, save } = await openGroup(page, context, { [first]: 'Before' });
  await context.route(endpoint, (r) => r.fulfill({ status: 409, json: {} }), { times: 1 });
  await button('album_heading_edit').click();
  await input.fill('After');
  const rejection = page.waitForResponse(
    (response) => response.url().endsWith('/album-categories/heading') && response.status() === 409,
  );
  await save.click();
  await rejection;
  await expect(save).toBeEnabled();
  await expect(input).toHaveValue('After');
  await expect(titles).toHaveText(['Before']);
  expect(logger.error).toHaveBeenCalledWith(/409/);
  await save.click();
  await expect(titles).toHaveText(['After']);
  expect(changes).toEqual([{ groupName: folder.name, keys: [first], heading: 'After' }]);
});

test('reorders within a heading and inserts before another cover across headings', async ({ page, context }) => {
  // 两段同时在视窗内，防止浏览器在拖动开始前滚动到下一行并选中错误的源卡片。
  await page.setViewportSize({ width: 1440, height: 1100 });
  const { changes, titles, button } = await openGroup(page, context, {
    [first]: 'North',
    [second]: 'South',
    [third]: 'North',
    [smart]: 'South',
  });
  if (!(await button('sort_custom').isVisible())) {
    await button('sort_recent').click();
    await button('sort_custom').click();
  }
  const cards = page.locator('[data-order-id]');
  const ids = () => cards.evaluateAll((nodes) => nodes.map((node) => (node as HTMLElement).dataset.orderId ?? ''));
  await expect(cards).toHaveCount(4);
  await expect(titles).toHaveCount(2);
  const [a, b, c, d] = await ids();
  const membership = new Map([
    [first, 'North'],
    [second, 'South'],
    [third, 'North'],
    [smart, 'South'],
  ]);
  expect(membership.get(a)).toBe(membership.get(b));
  expect(membership.get(a)).not.toBe(membership.get(c));
  await cards.first().dragTo(cards.nth(1));
  await expect.poll(ids).toEqual([b, a, c, d]);
  expect(changes).toEqual([]);
  await page.reload();
  await expect.poll(ids).toEqual([b, a, c, d]);
  await cards.first().dragTo(cards.last(), { targetPosition: { x: 30, y: 40 } });
  await expect.poll(ids).toEqual([a, c, b, d]);
  expect(changes).toEqual([{ groupName: folder.name, keys: [b], heading: membership.get(d) }]);
  await page.reload();
  await expect.poll(ids).toEqual([a, c, b, d]);
  await button('sort_custom').click();
  await button('sort_recent').click();
});

test('drags whole headings in covers and list while keeping unlabelled albums first', async ({
  page,
  context,
  api,
}) => {
  await page.setViewportSize({ width: 1440, height: 1100 });
  const { changes, orders, handles, order, button, nav, card } = await openGroup(
    page,
    context,
    { [first]: 'North', [smart]: 'North', [second]: 'South' },
    { Region: ['North', 'South'] },
  );
  const ids = () =>
    page
      .locator('main [data-group-album-id]')
      .evaluateAll((nodes) => nodes.map((node) => (node as HTMLElement).dataset.groupAlbumId ?? ''));
  await expect.poll(order).toEqual(['North', 'South']);
  // 使用稳定的标题顺序，避免复用的自定义偏好和异步照片日期改变组内顺序。
  await page.getByRole('button', { name: /^sort_(recent|custom)$/ }).click();
  await button('sort_title').click();
  await expect(page.locator('main [data-order-id]')).toHaveCount(4);
  const before = await ids();
  expect(before).toEqual([third, expect.any(String), expect.any(String), second]);
  expect(before.slice(1, 3).sort()).toEqual([first, smart].sort());
  await handles.first().dragTo(handles.last());
  const reversed = [third, second, ...before.slice(1, 3)];
  await expect.poll(order).toEqual(['South', 'North']);
  await expect.poll(ids).toEqual(reversed);
  await page.reload();
  await expect.poll(order).toEqual(['South', 'North']);
  await button('list').click();
  await expect(page.getByRole('row').filter({ hasText: 'Garden' })).toBeVisible();
  await expect.poll(ids).toEqual(reversed);
  await handles.last().dragTo(handles.first());
  await expect.poll(order).toEqual(['North', 'South']);
  await expect.poll(ids).toEqual(before);
  await button('covers').click();
  await nav.getByRole('button', { name: /Elsewhere/ }).click();
  await expect(card('Other trip')).toBeVisible();
  await expect(handles).toHaveCount(0);
  await nav.getByRole('button', { name: /album_all_groups/ }).click();
  await expect(card('Garden')).toBeVisible();
  await expect(handles).toHaveCount(0);
  await button('sort_title').click();
  await button('sort_recent').click();
  expect(orders).toEqual([
    { groupName: folder.name, headings: ['South', 'North'] },
    { groupName: folder.name, headings: ['North', 'South'] },
  ]);
  expect(changes).toEqual([]);
  expect(api.updateAlbumInfo).not.toHaveBeenCalled();
});

test('keyboard reorder can retry a failed first save without losing the original order', async ({
  page,
  context,
  logger,
}) => {
  const { handles, order, orders } = await openGroup(page, context, { [first]: 'North', [second]: 'South' });
  await expect(handles).toHaveCount(2);
  const initial = await order();
  await context.route(orderEndpoint, (r) => r.fulfill({ status: 409, json: {} }), { times: 1 });
  const rejection = page.waitForResponse(
    (response) => response.url().endsWith('/album-categories/heading-order') && response.status() === 409,
  );
  await handles.first().press('Alt+ArrowDown');
  await rejection;
  await expect.poll(order).toEqual(initial);
  expect(logger.error).toHaveBeenCalledWith(/409/);
  await handles.last().press('Alt+ArrowUp');
  await expect.poll(() => orders).toEqual([{ groupName: folder.name, headings: [...initial].reverse() }]);
  await expect.poll(order).toEqual([...initial].reverse());
});

test('a filtered move preserves the slot of a hidden heading and a single heading has no handle', async ({
  page,
  context,
}) => {
  await page.setViewportSize({ width: 1440, height: 1100 });
  const { handles, order, orders } = await openGroup(
    page,
    context,
    { [first]: 'North', [second]: 'South', [third]: 'West', [smart]: 'North' },
    { Region: ['North', 'South', 'West'] },
  );
  const search = page.getByPlaceholder('search_albums_and_groups');
  await search.fill('Museum');
  await expect(handles).toHaveCount(0);
  await search.fill('k'); // Walks、Lake，不匹配分组及默认分区。
  await expect.poll(order).toEqual(['North', 'West']);
  await handles.first().dragTo(handles.last());
  await expect.poll(order).toEqual(['West', 'North']);
  await search.fill('');
  await expect.poll(order).toEqual(['West', 'South', 'North']);
  expect(orders).toEqual([{ groupName: folder.name, headings: ['West', 'South', 'North'] }]);
});

test('drops a smart album after a list row and keeps automatic sorting on rejection', async ({
  page,
  context,
  logger,
}) => {
  await page.setViewportSize({ width: 1440, height: 1100 });
  const { button, changes } = await openGroup(
    page,
    context,
    { [first]: 'North', [smart]: 'North', [second]: 'South', [third]: 'South' },
    { Region: ['North', 'South'] },
  );
  await page.getByRole('button', { name: /^sort_(recent|custom)$/ }).click();
  await button('sort_title').click();
  await button('list').click();
  const rows = page.locator('tr[data-order-id]');
  const ids = () => rows.evaluateAll((nodes) => nodes.map((node) => (node as HTMLElement).dataset.orderId));
  await expect(rows).toHaveCount(4);
  const before = await ids();
  const target = rows.nth(2);
  const box = await target.boundingBox();
  const drop = () =>
    page.locator('tr[data-order-id="' + smart + '"]').dragTo(target, { targetPosition: { x: 40, y: box!.height - 9 } });
  await context.route(endpoint, (r) => r.fulfill({ status: 409, json: {} }), { times: 1 });
  const rejection = page.waitForResponse(
    (response) => response.url().endsWith('/album-categories/heading') && response.status() === 409,
  );
  await drop();
  await rejection;
  await expect(button('sort_title')).toHaveCount(2);
  expect(await ids()).toEqual(before);
  await drop();
  const after = [first, before[2], smart, before[3]];
  await expect.poll(ids).toEqual(after);
  expect(changes).toEqual([{ groupName: folder.name, keys: [smart], heading: 'South' }]);
  expect(logger.error).toHaveBeenCalledWith(/409/);
  await page.reload();
  await expect.poll(ids).toEqual(after);
  await button('covers').click();
  await button('sort_custom').click();
  await button('sort_recent').click();
});
