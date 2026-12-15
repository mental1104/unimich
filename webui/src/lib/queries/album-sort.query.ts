import { getSearchPresetQuery } from '#lib/managers/search-manager.svelte.ts';
import { withTimelineVisibility, type SearchTerms } from '#lib/queries/collection.query.ts';
import { personExclusionIds } from '#lib/queries/people-preferences.ts';
import { cancelUnifiedSearch, fetchUnifiedSearch, unifiedTextQuery } from '#lib/queries/unified-search.query.ts';
import { AlbumSortBy } from '#lib/stores/preferences.store.ts';
import type { SmartAlbum } from '#lib/utils/album-utils.ts';
import { searchAssetStatistics, searchAssets } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

// 排名查询按相关性返回，必须合并全部游标页才能得到数量和日期边界。
async function rankedValue(query: SearchTerms, sort: string, signal: AbortSignal) {
  let cursor: string | undefined;
  let total = 0,
    first = Infinity,
    last = -Infinity,
    pending = 0;
  try {
    do {
      signal.throwIfAborted();
      const result = await fetchUnifiedSearch({ ...query, size: 100 }, cursor, signal);
      cursor = result.assets.nextCursor ?? undefined;
      if (result.semanticStatus === 'failed') throw new Error('Album ranking failed');
      for (const item of result.assets.items) {
        total++;
        const time = Date.parse(item.fileCreatedAt);
        if (!Number.isFinite(time)) {
          continue;
        }

        first = Math.min(first, time);
        last = Math.max(last, time);
      }
      if (cursor && result.assets.items.length === 0) {
        if (++pending > 40) throw new Error('Album ranking timed out');
        await new Promise((resolve) => setTimeout(resolve, 500));
      } else {
        pending = 0;
      }
    } while (cursor);
    return sort === AlbumSortBy.ItemCount ? total : sort === AlbumSortBy.OldestPhoto ? first : last;
  } finally {
    if (cursor) void cancelUnifiedSearch(cursor).catch(() => {});
  }
}

async function metric(album: SmartAlbum, sort: string, signal: AbortSignal, excludedPeople: string[]) {
  const terms: SearchTerms = withTimelineVisibility({
    ...getSearchPresetQuery(album.preset.conditions, excludedPeople),
  });
  const ranked = unifiedTextQuery(terms) ?? (terms.queryAssetId ? terms : undefined);
  if (ranked) return rankedValue(ranked, sort, signal);
  if (sort === AlbumSortBy.ItemCount) {
    const stats = await searchAssetStatistics({ statisticsSearchDto: terms }, { signal });
    return stats.total;
  }
  const metadataSearchDto = {
    ...terms,
    page: 1,
    size: 1,
    forkAlbumBrowse: { order: sort === AlbumSortBy.OldestPhoto ? 'oldest' : 'latest' },
  };
  const result = await searchAssets({ metadataSearchDto }, { signal });
  return Date.parse(result.assets.items[0]?.fileCreatedAt ?? '');
}

export function getAlbumSortQuery(albums: SmartAlbum[], sort: string) {
  const enabled =
    albums.length > 0 &&
    ([AlbumSortBy.ItemCount, AlbumSortBy.MostRecentPhoto, AlbumSortBy.OldestPhoto] as string[]).includes(sort);
  const excludedPeople = personExclusionIds();
  return queryOptions({
    queryKey: ['album-sort', sort, excludedPeople, enabled ? albums.map((a) => [a.id, a.preset.conditions]) : []],
    enabled,
    staleTime: 30_000,
    queryFn: async ({ signal }) => {
      const values = new Map<string, number>();
      let index = 0,
        failed = false;
      // 限制同时运行的搜索，整组就绪后一次性重排，避免卡片连续跳动。
      await Promise.all(
        Array.from({ length: Math.min(albums.length, 4) }, async () => {
          while (index < albums.length) {
            signal.throwIfAborted();
            const album = albums[index++];
            try {
              values.set(album.id, await metric(album, sort, signal, excludedPeople));
            } catch {
              signal.throwIfAborted();
              failed = true;
            }
          }
        }),
      );
      return { values, failed };
    },
  });
}
