import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

// 测试夹具在同一工作进程复用页面，场景结束后撤销本组的网络拦截。
test.afterEach(async ({ page }) => {
  await page.unroute('**/api/fork/browse-preferences/**');
  await page.unroute('**/api/fork/timeline/bucket?*');
  await page.unroute('**/api/fork/search-presets/catalog');
});

for (const kind of ['album', 'person']) {
  test(kind + ' restores independent snapshots after clearing local storage', async ({ page, data, api, app }) => {
    const first = factory.album();
    const second = factory.album();
    const person = factory.person({ id: first.id });
    const other = factory.person({ id: second.id });
    const photo = factory.asset({ ownerId: data.user.id });
    data
      .addPeople([person, other])
      .addAssets(photo)
      .addAlbums([first, second])
      .addToAlbum(first.id, [photo])
      .addToAlbum(second.id, [photo]);
    api.on({
      getForkLocalizedNames: () => ({ json: [] }),
      getPerson: ({ params }) => ({ json: params.id === person.id ? person : other }),
      getPersonStatistics: () => ({ json: { assets: 1 } }),
    });
    const snapshots: Record<string, Record<string, string>> = { [kind + ':' + second.id]: { sort: 'latest' } };
    const requests: string[] = [];
    await page.route('**/api/fork/browse-preferences/**', async (route) => {
      const url = new URL(route.request().url());
      expect(url.searchParams.get('userId')).toBe(data.user.id);
      const key = url.pathname.split('/').at(-1)!;
      if (route.request().method() === 'GET') return route.fulfill({ json: snapshots[key] ?? {} });
      expect(route.request().method()).toBe('PATCH');
      requests.push(key);
      const patch = route.request().postDataJSON();
      if (patch.sort === 'oldest') await new Promise((resolve) => setTimeout(resolve, 100));
      snapshots[key] = { ...snapshots[key], ...patch };
      await route.fulfill({ status: 204 });
    });
    await page.route('**/api/fork/timeline/bucket?*', (r) => r.fulfill({ json: data.timeBucket(photo.fileCreatedAt) }));
    const target = (id: string) => (kind === 'album' ? Route.viewAlbum({ id }) : Route.viewPerson({ id }));
    const sort = page.getByRole('combobox', { name: 'display_order' });
    await page.goto(target(first.id));
    await sort.selectOption('oldest');
    await sort.selectOption('random');
    await expect.poll(() => snapshots[kind + ':' + first.id]?.sort).toBe('random');
    expect(requests).toEqual([kind + ':' + first.id, kind + ':' + first.id]);
    await page.goto(target(second.id));
    await expect(sort).toHaveValue('latest');
    await page.evaluate(() => {
      for (const key of Object.keys(localStorage)) if (key.startsWith('immich.browse.')) localStorage.removeItem(key);
    });
    await page.goto(target(first.id));
    await expect(sort).toHaveValue('random');
    await expect(app.timeline.thumbnail(photo)).toBeVisible();
    expect(snapshots[kind + ':' + first.id]).toEqual({ sort: 'random' });
  });
}

test('smart album imports its local options once and uses the server on subsequent visits', async ({
  page,
  data,
  api,
}) => {
  const id = crypto.randomUUID();
  const preset = { id, name: 'Smart', folderId: null, conditions: { city: 'Kyoto' } };
  const scope = 'album:smart:' + id;
  const prefix = 'immich.browse.' + data.user.id + '.' + scope + '.';
  await page.addInitScript((prefix) => {
    if (location.protocol.startsWith('http')) {
      localStorage.setItem(prefix + 'sort', 'oldest');
      localStorage.setItem(prefix + 'media', 'VIDEO');
      localStorage.setItem(prefix + 'albumFilter', 'favorite');
      localStorage.setItem(prefix + 'ratings', '5,0');
    }
  }, prefix);
  await page.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset] } }),
  );
  const saves: unknown[] = [];
  let saved: Record<string, string> = {};
  await page.route('**/api/fork/browse-preferences/**', (r) => {
    const url = new URL(r.request().url());
    if (url.pathname.endsWith('/people-timeline')) return r.fulfill({ json: {} });
    expect(url.pathname).toBe('/api/fork/browse-preferences/' + scope);
    if (r.request().method() === 'GET') return r.fulfill({ json: saved });
    expect(url.searchParams.get('initial')).toBe('true');
    saved = r.request().postDataJSON();
    saves.push(saved);
    return r.fulfill({ status: 204 });
  });
  api.on({ getForkLocalizedNames: () => ({ json: [] }), searchAssets: () => ({ json: data.searchAssets({}) }) });
  await page.goto(Route.savedSearches({ ruleId: id }));
  const order = page.getByRole('combobox', { name: 'display_order' });
  await expect(order).toHaveValue('oldest');
  await expect.poll(() => saves).toEqual([{ sort: 'oldest', media: 'VIDEO', ratings: '5,0', albumFilter: 'favorite' }]);
  saved = { sort: 'latest', media: 'IMAGE', ratings: '4,0', albumFilter: 'all' };
  await page.reload();
  await expect(order).toHaveValue('latest');
  await expect
    .poll(() => api.searchAssets.calls.at(-1)?.body)
    .toMatchObject({ forkAlbumBrowse: { order: 'latest', media: 'IMAGE', favorites: false, ratings: '4,0' } });
  expect(saves).toHaveLength(1);
});
