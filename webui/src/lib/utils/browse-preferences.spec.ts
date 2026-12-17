import { afterEach, expect, it, vi } from 'vitest';
import { browsePreferences, loadBrowsePreferences } from './browse-preferences.ts';

const user = vi.hoisted(() => ({ id: 'first' }));
vi.mock('#lib/managers/auth-manager.svelte.ts', () => ({ authManager: { authenticated: true, user } }));

afterEach(() => {
  vi.unstubAllGlobals();
  user.id = 'first';
});

it('isolates accounts and album IDs and distinguishes clearing ratings from selecting all', () => {
  const values = new Map<string, string>();
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => values.get(key),
    setItem: (key: string, value: string) => values.set(key, value),
  });
  browsePreferences('album:a').saveRatings([]);
  expect(browsePreferences('album:a').ratings()).toEqual([]);
  expect(browsePreferences('album:b').ratings()).toEqual([5, 4, 3, null]);
  user.id = 'second';
  expect(browsePreferences('album:a').ratings()).toEqual([5, 4, 3, null]);
  browsePreferences('album:a').saveRatings([5, 4, 3, 2, 1, null]);
  expect(browsePreferences('album:a').ratings()).toEqual([5, 4, 3, 2, 1, null]);
  user.id = 'first';
  expect(browsePreferences('album:a').ratings()).toEqual([]);
});

it('keeps working when storage is blocked', () => {
  vi.stubGlobal('localStorage', undefined);
  const preferences = browsePreferences('photos');
  expect(preferences.ratings()).toEqual([5, 4, 3, null]);
  expect(preferences.saveRatings([1])).toEqual([1]);
});

it('initializes only category order and respects an existing account order on reload', async () => {
  const values = new Map([
    ['immich.browse.first.albums.categoryOrder', 'b,a'],
    ['immich.browse.first.albums.square', 'true'],
  ]);
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => values.get(key),
    setItem: (key: string, value: string) => values.set(key, value),
  });
  const request = vi
    .fn()
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
    .mockResolvedValueOnce(Response.json({ categoryOrder: 'a,b' }))
    .mockResolvedValue(new Response(null, { status: 204 }));
  vi.stubGlobal('fetch', request);
  await loadBrowsePreferences('albums');
  await loadBrowsePreferences('albums');
  expect(request).toHaveBeenNthCalledWith(
    2,
    expect.stringContaining('albums?userId=first&initial=true'),
    expect.objectContaining({ method: 'PATCH', body: JSON.stringify({ categoryOrder: 'b,a' }) }),
  );
  const prefs = browsePreferences('albums');
  expect(prefs.read('categoryOrder')).toBe('a,b');
  expect(prefs.read('square')).toBe('true');
  prefs.save('square', 'false');
  prefs.save('categoryOrder', 'b,a');
  await vi.waitFor(() => expect(request).toHaveBeenCalledTimes(4));
  expect(request.mock.calls[3][1].body).toBe(JSON.stringify({ categoryOrder: 'b,a' }));
});
