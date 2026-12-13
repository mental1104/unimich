import { getSearchPresetQuery } from '#lib/managers/search-manager.svelte.ts';
import { readSearchPresets } from '#lib/queries/search-preset.query.ts';
import { cancelUnifiedSearch, fetchUnifiedSearch, unifiedTextQuery } from '#lib/queries/unified-search.query.ts';
import {
  AssetVisibility,
  getBaseUrl,
  searchSmart,
  type AssetResponseDto,
  type MetadataSearchDto,
  type SmartSearchDto,
} from '@immich/sdk';

type Terms = MetadataSearchDto & Pick<SmartSearchDto, 'query' | 'queryAssetId'>;

export function withTimelineVisibility<T extends MetadataSearchDto | SmartSearchDto>(dto: T): T {
  if (!dto.filter) return { visibility: AssetVisibility.Timeline, ...dto } as T;
  const { visibility, ...rest } = dto;
  return {
    ...rest,
    filter: { ...dto.filter, visibility: dto.filter.visibility ?? { eq: visibility ?? AssetVisibility.Timeline } },
  } as T;
}

type Scope = { albumIds: string[] } | { rules: Terms[]; excludedIds: string[] };

// 普通规则交给数据库整组排除。动态排名必须读到最后一页，不能用封面或第一页代表整条规则。
async function pendingScope(
  signal: AbortSignal,
  language: string,
  clip: boolean,
  ratings?: (number | null)[],
): Promise<Scope> {
  const rules: Terms[] = [];
  const ids = new Set<string>();
  for (const preset of await readSearchPresets(signal)) {
    const terms: Terms = withTimelineVisibility({ withExif: true, ...getSearchPresetQuery(preset.conditions) });
    const unified = unifiedTextQuery({ ...terms, language });
    if (unified) {
      let cursor: string | undefined;
      try {
        do {
          signal.throwIfAborted();
          const result = await fetchUnifiedSearch(unified, cursor, signal);
          cursor = result.assets.nextCursor ?? undefined;
          if (result.semanticStatus === 'failed') throw new Error('Incomplete semantic results');
          for (const item of result.assets.items) ids.add(item.id);
          if (cursor && result.phase === 'semantic' && result.semanticStatus === 'pending')
            await new Promise((resolve) => setTimeout(resolve, 750));
        } while (cursor);
      } finally {
        if (cursor) void cancelUnifiedSearch(cursor).catch(() => {});
      }
    } else if (terms.queryAssetId && clip) {
      let page = 1;
      while (page) {
        const result = await searchSmart({ smartSearchDto: { ...terms, language, page } }, { signal });
        for (const item of result.assets.items) ids.add(item.id);
        page = Number(result.assets.nextPage) || 0;
      }
    } else {
      delete terms.queryAssetId;
      rules.push(terms);
    }
  }
  // 待整理规则按命中排除。SQL 的 NOT IN 不命中 NULL，未评级需单独处理。
  if (ratings) {
    const stars = ratings.filter((rating) => rating !== null);
    rules.push({ filter: { rating: stars.length > 0 ? { notIn: stars } : { ne: null } } });
    if (!ratings.includes(null)) rules.push({ filter: { rating: { eq: null } } });
  }
  return { rules, excludedIds: [...ids] };
}

export async function themeCovers(
  albumIds: string[],
  coverRatios: number[],
  signal: AbortSignal,
): Promise<Record<string, string>> {
  const response = await fetch(`${getBaseUrl()}/fork/search/collection`, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ mode: 'themeCovers', page: 1, albumIds, coverRatios }),
    signal,
  });
  if (!response.ok) throw new Error(`Theme covers failed: ${response.status}`);
  return response.json();
}

export async function latestPhotos(
  mode: 'latestCovers' | 'latestPhotos',
  signal: AbortSignal,
): Promise<{ items: AssetResponseDto[]; total: number; hasNext: false }> {
  const response = await fetch(`${getBaseUrl()}/fork/search/collection`, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ mode, page: 1 }),
    signal,
  });
  if (!response.ok) throw new Error(`Latest photos failed: ${response.status}`);
  return response.json();
}

export function collectionLoader(
  albumIds: string[] | undefined,
  language: string,
  clip: boolean,
  ratings?: (number | null)[],
  shuffleSeed?: number,
  latest = false,
) {
  let scope: Scope | undefined;
  async function request(page: number, signal: AbortSignal, mode?: 'page' | 'count') {
    scope ??= albumIds ? { albumIds } : await pendingScope(signal, language, clip, ratings);
    const response = await fetch(`${getBaseUrl()}/fork/search/collection`, {
      method: 'POST',
      credentials: 'include',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        ...scope,
        shuffleSeed: albumIds ? shuffleSeed : undefined,
        albumRatings: albumIds ? ratings?.map((value) => value ?? 0).join(',') : undefined,
        page,
        mode,
      }),
      signal,
    });
    if (!response.ok) throw new Error(`Collection failed: ${response.status}`);
    return response;
  }

  return {
    async page(page: number, signal: AbortSignal) {
      if (latest) {
        const result = await latestPhotos('latestPhotos', signal);
        return { albums: { items: [] }, assets: { ...result, nextPage: null } };
      }
      const response = await request(page, signal, albumIds ? undefined : 'page');
      const result: { items: AssetResponseDto[]; total?: number; hasNext: boolean } = await response.json();
      // 首屏已经包含全部结果时，不需要额外计数请求。
      const total = page === 1 && !result.hasNext ? result.items.length : result.total;
      return {
        albums: { items: [] },
        assets: { ...result, total, nextPage: result.hasNext ? String(page + 1) : null },
      };
    },
    async count(signal: AbortSignal): Promise<number> {
      const response = await request(1, signal, 'count');
      const { total } = await response.json();
      if (!Number.isSafeInteger(total) || total < 0) throw new Error('Invalid collection count');
      return total;
    },
  };
}
