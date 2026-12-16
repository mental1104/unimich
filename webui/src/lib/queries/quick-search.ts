import { localizedLocationManager } from '#lib/managers/localized-location-manager.svelte.ts';
import { queryClient } from '#lib/queries/client.ts';
import { searchDirectoryPeople } from '#lib/queries/people-directory.ts';
import { getPeopleThumbnailUrl } from '#lib/utils.ts';
import { cameraLabel, deviceLabel } from '#lib/utils/capture-devices.ts';
import { SearchSuggestionType as Type, getSearchSuggestions } from '@immich/sdk';

const sources = {
  country: Type.Country,
  state: Type.State,
  city: Type.City,
  make: Type.CameraMake,
  model: Type.CameraModel,
  lensModel: Type.CameraLensModel,
};
type Field = keyof typeof sources;
export type Match = { field: Field | 'person'; value: string; label: string; image?: string; rank: number };
const normalize = (value: string) =>
  value
    .normalize('NFKD')
    .toLowerCase()
    .replaceAll('α', 'a')
    .replaceAll(/[\p{M}\s._/-]/gu, '');

function isLocation(field: Field): field is 'country' | 'state' | 'city' {
  return ['country', 'state', 'city'].includes(field);
}

function describe(field: Field, value: string) {
  if (isLocation(field)) {
    return {
      label: localizedLocationManager.display(field, value),
      terms: localizedLocationManager.searchTerms(field, value),
    };
  }
  const label = field === 'model' ? cameraLabel(deviceLabel(value)) : value;
  // 别名只参与匹配，提交时保留图库中的原始 EXIF 值。
  const alias = label
    .replace(/^sony\b/i, '索尼')
    .replace(/^nikon\b/i, '尼康')
    .replace(/^canon\b/i, '佳能')
    .replace(/^dji\b/i, '大疆');
  return { label, terms: alias === label ? [value] : [value, alias] };
}

export function suggest(user: string, text: string, signal: AbortSignal, update: (matches: Match[]) => void) {
  const needle = normalize(text);
  if (!needle) return;
  const score = (term: string) => {
    const key = normalize(term);
    return key === needle ? 0 : key.startsWith(needle) ? 1 : key.includes(needle) ? 2 : 3;
  };
  const found: Match[] = [];
  function publish(matches: Match[]) {
    if (signal.aborted || matches.length === 0) return;
    found.push(...matches.sort((a, b) => a.rank - b.rank).slice(0, 4));
    update(found.sort((a, b) => a.rank - b.rank || a.label.localeCompare(b.label)).slice(0, 8));
  }
  void searchDirectoryPeople({ name: text, withHidden: false }, { signal })
    .then((people) => {
      publish(
        people
          .filter((p) => p.name && !p.isHidden)
          .map((p) => ({
            field: 'person',
            value: p.id,
            label: p.name,
            image: getPeopleThumbnailUrl(p),
            rank: score(p.name),
          })),
      );
    })
    .catch(() => undefined);

  // 各来源独立返回。按用户缓存图库字段值，键入下一个字符时只重新匹配。
  const names = localizedLocationManager.load();
  for (const field of Object.keys(sources) as Field[]) {
    void queryClient
      .fetchQuery({
        queryKey: ['quick-search', user, field],
        queryFn: ({ signal }) => getSearchSuggestions({ $type: sources[field] }, { signal }),
        staleTime: 60_000,
        retry: false,
      })
      .then(async (values) => {
        if (isLocation(field)) await names;
        if (signal.aborted) return;
        const matches: Match[] = [];
        for (const value of new Set(values)) {
          if (!value?.trim()) continue;
          const { label, terms } = describe(field, value);
          const rank = Math.min(score(label), ...terms.map((term) => score(term)));
          if (rank < 3) matches.push({ field, value, label, rank });
        }
        publish(matches);
      })
      .catch(() => undefined);
  }
}
