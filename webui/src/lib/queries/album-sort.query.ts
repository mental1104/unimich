import { getSmartAlbumQuery } from '#lib/managers/search-manager.svelte.ts';
import { withTimelineVisibility, type SearchTerms } from '#lib/queries/collection.query.ts';
import { personExclusionIds } from '#lib/queries/people-preferences.ts';
import { cancelUnifiedSearch, fetchUnifiedSearch, unifiedTextQuery } from '#lib/queries/unified-search.query.ts';
import { AlbumSortBy } from '#lib/stores/preferences.store.ts';
import type { DirectoryAlbum } from '#lib/utils/album-directory.ts';
import type { SmartAlbum } from '#lib/utils/album-utils.ts';
import { ExecutorQueue } from '#lib/utils/executor-queue.ts';
import { AssetVisibility, searchAssetStatistics, searchAssets, type AssetTypeEnum } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

// 排名查询按相关性返回，必须合并全部游标页才能得到数量和日期边界。
async function rankedValue(query: SearchTerms, sort: string, signal: AbortSignal, media?: AssetTypeEnum) {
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
        if (media) {
          if (item.type === media) return 1;
          continue;
        }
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

async function metric(
  album: Pick<SmartAlbum, 'preset'>,
  sort: string,
  signal: AbortSignal,
  excludedPeople: string[],
  media?: AssetTypeEnum,
) {
  const terms: SearchTerms = withTimelineVisibility({
    ...getSmartAlbumQuery(album.preset.conditions, excludedPeople),
  });
  const ranked = unifiedTextQuery(terms) ?? (terms.queryAssetId ? terms : undefined);
  if (ranked) return rankedValue(ranked, sort, signal, media);
  if (media) {
    const fixed = terms.filter?.type?.eq ?? terms.type;
    if (fixed && fixed !== media) return 0;
    if (terms.filter) terms.filter = { ...terms.filter, type: { eq: media } };
    else terms.type = media;
  }
  if (sort === AlbumSortBy.ItemCount) {
    const stats = await searchAssetStatistics(
      { statisticsSearchDto: terms },
      { signal, headers: media ? undefined : { 'X-Unimich-Album-Count': '1' } },
    );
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

const countQueue = new ExecutorQueue({ concurrency: 3 });

// 只按相册本身的规则统计，浏览时的星级和媒体筛选不改变封面总数。
export function getSmartAlbumCountQuery(preset: SmartAlbum['preset']) {
  const excludedPeople = personExclusionIds();
  return queryOptions({
    queryKey: ['smart-album-count', preset.id, preset.folderId, preset.updatedAt, preset.conditions, excludedPeople],
    staleTime: 30_000,
    retry: false,
    queryFn: ({ signal }) =>
      countQueue.addTask(() => {
        signal.throwIfAborted();
        return metric({ preset }, AlbumSortBy.ItemCount, signal, excludedPeople);
      }),
  });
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
      return readMetrics(albums, signal, (album) => metric(album, sort, signal, excludedPeople));
    },
  });
}

async function readMetrics<T extends DirectoryAlbum>(
  albums: T[],
  signal: AbortSignal,
  read: (album: T) => Promise<number>,
) {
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
          values.set(album.id, await read(album));
        } catch {
          signal.throwIfAborted();
          failed = true;
        }
      }
    }),
  );
  return { values, failed };
}

export function getAlbumMediaQuery(albums: DirectoryAlbum[], media?: AssetTypeEnum) {
  const excludedPeople = personExclusionIds();
  return queryOptions({
    queryKey: [
      'album-media',
      media,
      excludedPeople,
      media
        ? albums.map((a) =>
            'preset' in a
              ? [a.id, a.preset.conditions]
              : [a.id, a.assetCount, a.updatedAt, a.lastModifiedAssetTimestamp],
          )
        : [],
    ],
    enabled: Boolean(media && albums.length > 0),
    queryFn: ({ signal }) =>
      readMetrics(albums, signal, async (album) => {
        if (!media) return 0;
        if ('preset' in album) return metric(album, AlbumSortBy.ItemCount, signal, excludedPeople, media);
        if (!album.assetCount) return 0;
        const stats = await searchAssetStatistics(
          {
            statisticsSearchDto: {
              filter: {
                albumIds: { any: [album.id] },
                visibility: { in: [AssetVisibility.Timeline, AssetVisibility.Archive] },
                type: { eq: media },
              },
            },
          },
          { signal },
        );
        return stats.total;
      }),
  });
}
