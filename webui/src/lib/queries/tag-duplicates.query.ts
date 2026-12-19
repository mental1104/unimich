import { getSearchPresetQuery } from '#lib/managers/search-manager.svelte.ts';
import { withTimelineVisibility } from '#lib/queries/collection.query.ts';
import { personExclusionIds } from '#lib/queries/people-preferences.ts';
import type { SearchPresetConditions } from '#lib/utils/search-presets.ts';
import { getAllTags, searchAssetStatistics } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

export const duplicateTagsQuery = () =>
  queryOptions({
    queryKey: ['duplicate-check-tags'],
    queryFn: ({ signal }) => getAllTags({ signal }),
    retry: false,
    gcTime: 0,
  });

// 只比较“单标签 + 类型”这个子集，不从任意两个相同的计数推断集合相同。
export async function compareTagMedia(id: string, conditions: SearchPresetConditions, signal: AbortSignal) {
  const excluded = personExclusionIds();
  const count = async (c: SearchPresetConditions) => {
    const statisticsSearchDto = withTimelineVisibility({ ...getSearchPresetQuery(c, excluded) });
    const stats = await searchAssetStatistics({ statisticsSearchDto }, { signal });
    return stats.total;
  };
  const [total, subset] = await Promise.all([count({ tagIds: [id] }), count(conditions)]);
  if (subset > total) throw new Error('Inconsistent counts');
  return { total, subset };
}
