import type { browsePreferences } from '#lib/utils/browse-preferences.ts';
import { AssetOrder } from '@immich/sdk';

export function photoOrder(preferences: ReturnType<typeof browsePreferences>, fallback = AssetOrder.Desc) {
  const saved = preferences.read('sort');
  let value = $state(
    saved && ['random', 'oldest', 'latest'].includes(saved) ? saved : fallback === AssetOrder.Asc ? 'oldest' : 'latest',
  );
  let seed = $state(saved === 'random' ? crypto.getRandomValues(new Uint32Array(1))[0] : undefined);
  return {
    get value() {
      return value;
    },
    get seed() {
      return seed;
    },
    get timeline() {
      return { order: value === 'oldest' ? AssetOrder.Asc : AssetOrder.Desc, shuffleSeed: seed };
    },
    select(next: string) {
      value = next;
      seed = next === 'random' ? crypto.getRandomValues(new Uint32Array(1))[0] : undefined;
      preferences.save('sort', next);
    },
  };
}
