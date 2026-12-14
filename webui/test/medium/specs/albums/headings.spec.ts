import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import type { BrowserContext, Page } from '@playwright/test';

const [first, second, third, smartId] = Array.from({ length: 4 }, () => crypto.randomUUID());
const smart = 'smart:' + smartId;
const folder = { id: crypto.randomUUID(), name: 'Region' };
const endpoint = '**/api/fork/album-categories/heading';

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

async function openGroup(page: Page, context: BrowserContext, headings: Record<string, string> = {}) {
  type Change = { groupName: string; keys: string[]; heading: string };
  const changes: Change[] = [];
  await context.route('**/api/fork/album-categories', (route) =>
    route.fulfill({
      json: { categories: [], groups: [], ...(Object.keys(headings).length > 0 && { headings }) },
    }),
  );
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
  await expect(card('Walks')).toBeVisible();
  return {
    changes,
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

test('preserves the custom order inside headings and does not drag an album into another heading', async ({
  page,
  context,
}) => {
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
  await cards.first().dragTo(cards.last());
  await expect.poll(ids).toEqual([b, a, c, d]);
  await page.reload();
  await expect.poll(ids).toEqual([b, a, c, d]);
  expect(changes).toEqual([]);
  await button('sort_custom').click();
  await button('sort_recent').click();
});
