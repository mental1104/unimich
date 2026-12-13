import { afterEach, expect, it, vi } from 'vitest';
import { browsePreferences } from './browse-preferences.ts';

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
