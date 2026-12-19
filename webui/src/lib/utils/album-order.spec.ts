import { AlbumSortBy, albumViewSettings, customAlbumOrders } from '#lib/stores/preferences.store.ts';
import { get } from 'svelte/store';
import { afterEach, expect, it, vi } from 'vitest';
import { loadAlbumOrder, saveAlbumOrder } from './browse-snapshot.ts';
import { moveCard } from './card-order.ts';

const user = vi.hoisted(() => ({ id: 'first' }));
vi.mock('#lib/managers/auth-manager.svelte.ts', () => ({ authManager: { authenticated: true, user } }));
vi.mock('#lib/stores/preferences.store.ts', async () => {
  const { writable } = await import('svelte/store');
  return {
    AlbumSortBy: { Custom: 'Custom', Title: 'Title' },
    customAlbumOrders: writable({}),
    albumViewSettings: writable({ sortBy: 'Title' }),
  };
});
vi.mock('@immich/sdk', () => ({ getBaseUrl: () => '/api' }));
vi.mock('@immich/ui', () => ({ toastManager: { danger: vi.fn() } }));
vi.mock('svelte-i18n', async () => {
  const { readable } = await import('svelte/store');
  return { t: readable(() => 'failed') };
});

afterEach(() => {
  vi.unstubAllGlobals();
  user.id = 'first';
  customAlbumOrders.set({});
  albumViewSettings.update((settings) => ({ ...settings, sortBy: AlbumSortBy.Title }));
});

// 仅初始化空快照，随后权威顺序来自服务端。
it('imports local order once and restores mixed albums on a fresh browser', async () => {
  const request = vi
    .fn()
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
    .mockResolvedValueOnce(Response.json({ order: 'smart:b,a' }));
  vi.stubGlobal('fetch', request);
  customAlbumOrders.set({ first: ['a', 'smart:b'] });
  await loadAlbumOrder();
  expect(request).toHaveBeenNthCalledWith(
    2,
    '/api/fork/browse-preferences/album-order?userId=first&initial=true',
    expect.objectContaining({ method: 'PATCH', body: JSON.stringify({ order: 'a,smart:b' }) }),
  );
  customAlbumOrders.set({});
  await loadAlbumOrder();
  expect(get(customAlbumOrders).first).toEqual(['smart:b', 'a']);
  expect(get(albumViewSettings).sortBy).toBe(AlbumSortBy.Custom);
  expect(request).toHaveBeenCalledTimes(3);
});

// 隐藏项保持原位，连续拖动期间到达的旧响应不得回滚顺序。
it('preserves hidden positions and serializes writes across a stale read', async () => {
  const read = Promise.withResolvers<Response>();
  const request = vi
    .fn()
    .mockReturnValueOnce(read.promise)
    .mockResolvedValue(new Response(null, { status: 204 }));
  vi.stubGlobal('fetch', request);
  const loading = loadAlbumOrder();
  await Promise.resolve();
  const next = moveCard(['a', 'hidden', 'smart:b'], ['a', 'smart:b'], 'a', 'smart:b');
  const first = saveAlbumOrder('first', next);
  const second = saveAlbumOrder('first', ['a', 'hidden', 'smart:b']);
  read.resolve(Response.json({ order: 'old' }));
  await Promise.all([loading, first, second]);
  expect(request.mock.calls.slice(1).map(([, init]) => JSON.parse(init.body).order)).toEqual([
    'smart:b,hidden,a',
    'a,hidden,smart:b',
  ]);
  expect(get(customAlbumOrders).first).toEqual(['a', 'hidden', 'smart:b']);
});

// 网络失败不能触发旧顺序上传，也不能覆盖其他账号的本机偏好。
it('keeps the local fallback on read failure and ignores account changes', async () => {
  const request = vi
    .fn()
    .mockRejectedValueOnce(new Error('offline'))
    .mockResolvedValueOnce(Response.json({ order: 'remote' }));
  vi.stubGlobal('fetch', request);
  customAlbumOrders.set({ first: ['a'], second: ['b'] });
  await loadAlbumOrder();
  const loading = loadAlbumOrder();
  user.id = 'second';
  await loading;
  expect(request).toHaveBeenCalledTimes(2);
  expect(get(customAlbumOrders)).toEqual({ first: ['a'], second: ['b'] });
});

// 队尾失败时两个视图都恢复到最近一次成功写入的顺序。
it('rolls back only the failed tail of a series of drops', async () => {
  const request = vi
    .fn()
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
    .mockRejectedValueOnce(new Error('offline'));
  vi.stubGlobal('fetch', request);
  customAlbumOrders.set({ first: ['b', 'a', 'c'] });
  const first = saveAlbumOrder('first', ['a', 'b', 'c']);
  const last = saveAlbumOrder('first', ['a', 'c', 'b']);
  expect(get(customAlbumOrders).first).toEqual(['a', 'c', 'b']);
  await Promise.all([first, last]);
  expect(get(customAlbumOrders).first).toEqual(['a', 'b', 'c']);
});
