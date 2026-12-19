import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { getSmartAlbumQuery } from '#lib/managers/search-manager.svelte.ts';
import { queryClient } from '#lib/queries/client.ts';
import { withTimelineVisibility, type SearchTerms } from '#lib/queries/collection.query.ts';
import { personExclusionIds } from '#lib/queries/people-preferences.ts';
import { cancelUnifiedSearch, fetchUnifiedSearch, unifiedTextQuery } from '#lib/queries/unified-search.query.ts';
import { AlbumSortBy } from '#lib/stores/preferences.store.ts';
import type { DirectoryAlbum } from '#lib/utils/album-directory.ts';
import type { SmartAlbum } from '#lib/utils/album-utils.ts';
import { ExecutorQueue } from '#lib/utils/executor-queue.ts';
import { AssetTypeEnum, AssetVisibility, getBaseUrl, searchAssetStatistics, searchAssets } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

// 排名查询按相关性返回，必须合并全部游标页才能得到数量和日期边界。
async function rankedValue(query: SearchTerms, sort: string, signal: AbortSignal, media?: MediaPresence) {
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
          if (item.type === AssetTypeEnum.Video) media.video = true;
          if (item.type === AssetTypeEnum.Image) media.image = true;
          if (media.video && media.image) return 0;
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

async function metric(album: Pick<SmartAlbum, 'preset'>, sort: string, signal: AbortSignal, excludedPeople: string[]) {
  const terms: SearchTerms = withTimelineVisibility({
    ...getSmartAlbumQuery(album.preset.conditions, excludedPeople),
  });
  const ranked = unifiedTextQuery(terms) ?? (terms.queryAssetId ? terms : undefined);
  if (ranked) return rankedValue(ranked, sort, signal);
  if (sort === AlbumSortBy.ItemCount) {
    const stats = await searchAssetStatistics(
      { statisticsSearchDto: terms },
      { signal, headers: { 'X-Unimich-Album-Count': '1' } },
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
    queryKey: [
      'smart-album-count',
      authManager.user.id,
      preset.id,
      preset.folderId,
      preset.updatedAt,
      preset.conditions,
      excludedPeople,
    ],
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
    queryKey: [
      'album-sort',
      authManager.user.id,
      sort,
      excludedPeople,
      enabled ? albums.map((a) => [a.id, a.preset.conditions]) : [],
    ],
    enabled,
    staleTime: 30_000,
    queryFn: async ({ signal }) => {
      // 筛选只改变可见集合，未过期的单本日期和总数仍可用于排序。
      return readMetrics(albums, signal, (album) => {
        if (sort === AlbumSortBy.ItemCount) return queryClient.fetchQuery(getSmartAlbumCountQuery(album.preset));
        return queryClient.fetchQuery({
          queryKey: ['album-sort-value', authManager.user.id, sort, excludedPeople, album.id, album.preset.conditions],
          staleTime: 30_000,
          queryFn: ({ signal }) => metric(album, sort, signal, excludedPeople),
        });
      });
    },
  });
}

async function readMetrics<T extends { id: string }, V>(
  albums: T[],
  signal: AbortSignal,
  read: (album: T) => Promise<V>,
) {
  const values = new Map<string, V>();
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

type MediaPresence = { image: boolean; video: boolean };

async function readAlbumMedia(albums: DirectoryAlbum[], excludedPeople: string[], signal: AbortSignal) {
  const batch: { id: string; terms: SearchTerms }[] = [];
  const ranked: { id: string; terms: SearchTerms }[] = [];
  let failed = false;
  for (const album of albums) {
    const id = album.id;
    if ('preset' in album) {
      try {
        const terms: SearchTerms = withTimelineVisibility({
          ...getSmartAlbumQuery(album.preset.conditions, excludedPeople),
        });
        const query = unifiedTextQuery(terms) ?? (terms.queryAssetId ? terms : undefined);
        if (query) ranked.push({ id, terms: query });
        else batch.push({ id, terms });
      } catch {
        failed = true;
      }
    } else if (album.assetCount) {
      batch.push({
        id,
        terms: {
          filter: { albumIds: { any: [id] }, visibility: { in: [AssetVisibility.Timeline, AssetVisibility.Archive] } },
        },
      });
    }
  }
  const values = new Map<string, MediaPresence>();
  // 每次只发送一个批次，服务端限制数据库并发。两种媒体共用结果。
  for (let start = 0; start < batch.length; start += 128) {
    const chunk = batch.slice(start, start + 128);
    const response = await fetch(getBaseUrl() + '/fork/albums/media', {
      method: 'POST',
      credentials: 'include',
      signal,
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(chunk.map(({ terms }) => terms)),
    });
    if (!response.ok) throw new Error('Album media unavailable');
    const result: (MediaPresence | null)[] = await response.json();
    if (!Array.isArray(result) || result.length !== chunk.length) throw new Error('Invalid album media result');
    for (const [index, item] of result.entries()) {
      if (item && typeof item.image === 'boolean' && typeof item.video === 'boolean') values.set(chunk[index].id, item);
      else failed = true;
    }
  }
  // 语义排序需要真实游标，单次遍历同时判断两种媒体，不能用普通统计替代。
  const matches = await readMetrics(ranked, signal, async ({ terms }) => {
    const media = { image: false, video: false };
    await rankedValue(terms, AlbumSortBy.ItemCount, signal, media);
    return media;
  });
  for (const [id, item] of matches.values) values.set(id, item);
  return { values, failed: failed || matches.failed };
}

export function getAlbumMediaQuery(albums: DirectoryAlbum[], enabled: boolean) {
  const excludedPeople = personExclusionIds();
  return queryOptions({
    queryKey: [
      'album-media',
      authManager.user.id,
      excludedPeople,
      albums.map((a) =>
        'preset' in a ? [a.id, a.preset.conditions] : [a.id, a.assetCount, a.updatedAt, a.lastModifiedAssetTimestamp],
      ),
    ],
    enabled: enabled && albums.length > 0,
    staleTime: 60_000,
    queryFn: ({ signal }) => readAlbumMedia(albums, excludedPeople, signal),
  });
}
