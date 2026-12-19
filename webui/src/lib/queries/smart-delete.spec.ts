import { deleteSmartAlbum } from '#lib/queries/search-preset.query.ts';
import { test } from '#test/unit/fixtures.ts';
import { afterEach, expect, vi } from 'vitest';

afterEach(() => vi.restoreAllMocks());

function stub(status = 409, retry = 204) {
  let sharedAlbumId = 'snapshot';
  const original = fetch;
  let attempts = 0;
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const request = new Request(input, init);
    const path = new URL(request.url).pathname;
    if (path === '/api/fork/search-presets/catalog') {
      return Response.json({ folders: [], presets: [{ id: 'rule', name: 'Trip', sharedAlbumId }] });
    }
    if (request.method === 'DELETE' && path === '/api/fork/search-presets/rule') {
      return new Response(null, { status: attempts++ === 0 ? status : retry });
    }
    return original(input, init);
  });
  return { attempts: () => attempts, replace: () => (sharedAlbumId = 'other') };
}

test('unshared rule deletes without touching albums', async ({ api }) => {
  stub(204);
  const confirm = vi.fn();
  expect(await deleteSmartAlbum('rule', confirm)).toBe('deleted');
  expect(confirm).not.toHaveBeenCalled();
  expect(api.deleteAlbum).not.toHaveBeenCalled();
});

test('cancelling a shared deletion leaves both albums intact', async ({ api }) => {
  const state = stub();
  expect(await deleteSmartAlbum('rule', () => Promise.resolve(false))).toBe('cancelled');
  expect(state.attempts()).toBe(1);
  expect(api.deleteAlbum).not.toHaveBeenCalled();
});

test('changing the snapshot invalidates consent', async ({ api }) => {
  const state = stub();
  expect(
    await deleteSmartAlbum('rule', () => {
      state.replace();
      return Promise.resolve(true);
    }),
  ).toBe('stale');
  expect(api.deleteAlbum).not.toHaveBeenCalled();
});

for (const retry of [204, 500]) {
  test('confirmed snapshot deletion with rule retry ' + retry, async ({ api }) => {
    const state = stub(409, retry);
    api.on({ deleteAlbum: () => ({ status: 204 }) });
    const confirm = vi.fn(() => Promise.resolve(true));
    expect(await deleteSmartAlbum('rule', confirm)).toBe(retry === 204 ? 'deleted' : 'partial');
    expect(confirm).toHaveBeenCalledWith('Trip');
    expect(api.deleteAlbum).toHaveBeenCalledWith({ params: { id: 'snapshot' } });
    expect(state.attempts()).toBe(2);
  });
}
