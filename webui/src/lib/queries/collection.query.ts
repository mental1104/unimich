import type { albumBrowse } from '#lib/components/album-page/album-browse.svelte.ts';
import { getSearchPresetQuery, structuredTerms } from '#lib/managers/search-manager.svelte.ts';
import { readAlbumCategories } from '#lib/queries/album-category.query.ts';
import { readSearchPresets, type SearchPreset } from '#lib/queries/search-preset.query.ts';
import { cancelUnifiedSearch, fetchUnifiedSearch, unifiedTextQuery } from '#lib/queries/unified-search.query.ts';
import { lang } from '#lib/stores/preferences.store.ts';
import {
  AssetVisibility,
  getBaseUrl,
  searchAssets,
  searchSmart,
  type AssetResponseDto,
  type MetadataSearchDto,
  type SmartSearchDto,
} from '@immich/sdk';
import { shuffle } from 'lodash-es';
import { get } from 'svelte/store';

export type SearchTerms = MetadataSearchDto &
  Pick<SmartSearchDto, 'query' | 'queryAssetId'> & {
    forkAlbumBrowse?: ReturnType<typeof albumBrowse>['query'] & { order?: string; shuffleSeed?: number };
  };

export function withTimelineVisibility<T extends MetadataSearchDto | SmartSearchDto>(dto: T): T {
  if (!dto.filter) return { visibility: AssetVisibility.Timeline, ...dto } as T;
  const { visibility, ...rest } = dto;
  return {
    ...rest,
    filter: { ...dto.filter, visibility: dto.filter.visibility ?? { eq: visibility ?? AssetVisibility.Timeline } },
  } as T;
}

type Scope = { albumIds: string[] } | { rules: SearchTerms[]; excludedIds: string[] };

// 普通规则交给数据库整组排除。动态排名必须读到最后一页，不能用封面或第一页代表整条规则。
async function pendingScope(
  signal: AbortSignal,
  language: string,
  clip: boolean,
  ratings?: (number | null)[],
): Promise<Scope> {
  const { rules, excludedIds } = await resolveRules(await readSearchPresets(signal), signal, language, clip);
  return { rules: [...rules, ...ratingRules(ratings)], excludedIds };
}

async function resolveRules(presets: SearchPreset[], signal: AbortSignal, language: string, clip: boolean) {
  const rules: SearchTerms[] = [];
  const ids = new Set<string>();
  for (const preset of presets) {
    const terms: SearchTerms = withTimelineVisibility({ withExif: true, ...getSearchPresetQuery(preset.conditions) });
    if (await addRankedIds(terms, ids, signal, language, clip)) {
      continue;
    }

    delete terms.queryAssetId;

    rules.push(terms);
  }
  return { rules, excludedIds: [...ids] };
}
function ratingRules(ratings?: (number | null)[]) {
  const rules: SearchTerms[] = [];
  // 待整理规则按命中排除。SQL 的 NOT IN 不命中 NULL，未评级需单独处理。
  if (ratings) {
    const stars = ratings.filter((rating) => rating !== null);
    rules.push({ filter: { rating: stars.length > 0 ? { notIn: stars } : { ne: null } } });
    if (!ratings.includes(null)) rules.push({ filter: { rating: { eq: null } } });
  }
  return rules;
}

export async function exploreCoverIds(
  albumIds: string[] | undefined,
  signal: AbortSignal,
): Promise<Record<string, string[]>> {
  // 探索的主题与最新入库均不应用个人时间线排除，封面和打开后的集合保持一致。
  const response = await fetch(`${getBaseUrl()}/fork/search/collection`, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ mode: 'coverIds', page: 1, albumIds }),
    signal,
  });
  if (!response.ok) throw new Error(`Explore covers failed: ${response.status}`);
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
  oldest = false,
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
        oldest: (albumIds && oldest) || undefined,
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

async function addRankedIds(
  terms: SearchTerms,
  ids: Set<string>,
  signal: AbortSignal,
  language: string,
  clip: boolean,
) {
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
  } else return false;
  return true;
}

export type AlbumSearchScope = { key: string; name: string; browse: ReturnType<typeof albumBrowse>['query'] } & (
  { albumId: string; preset?: never } | { preset: SearchPreset; albumId?: never }
);

// 查询参数只携带临时条件，原规则始终独立求交，避免同名字段相互覆盖。
export function albumSearch(
  terms: SearchTerms,
  scope?: AlbumSearchScope,
): { terms: SearchTerms; membership?: SearchTerms } {
  if (!scope) return { terms };
  const extra: SearchTerms = { ...structuredTerms(terms), forkAlbumBrowse: scope.browse };
  const filter = extra.filter ?? {};
  if (scope.albumId) {
    return {
      terms: {
        ...extra,
        filter: {
          ...filter,
          albumIds: { any: [scope.albumId] },
          visibility: filter.visibility ?? { in: [AssetVisibility.Timeline, AssetVisibility.Archive] },
        },
      },
    };
  }
  if (!scope.preset) throw new Error('Invalid search scope');
  const saved: SearchTerms = { ...getSearchPresetQuery(scope.preset.conditions), forkAlbumBrowse: scope.browse };
  const base: SearchTerms = { ...structuredTerms(saved), forkAlbumBrowse: scope.browse };
  // 后端以根条件 AND (分支1 OR 分支2) 查询。将追加条件分配到文件名分支，保留原有前缀、路径等限制。
  const { or: savedNames, ...savedFilter } = base.filter ?? {};
  const { or: extraNames, ...extraFilter } = filter;
  const visibility = savedFilter.visibility ?? { eq: AssetVisibility.Timeline };
  const newText = extra.query || extra.queryAssetId;
  // 两组独立的文件名候选或两次文字排名都无法无损合成一个请求，按原规则全部命中的 ID 求交。
  if ((savedNames && extraNames) || (newText && (base.query || base.queryAssetId))) {
    return { terms: { ...extra, filter: { visibility, ...filter } }, membership: saved };
  }
  const names = savedNames ?? extraNames;
  const or = names
    ? names.map((branch) => ({ ...extraFilter, ...branch }))
    : Object.keys(extraFilter).length > 0
      ? [extraFilter]
      : undefined;
  return { terms: { ...(newText ? extra : base), filter: { ...savedFilter, visibility, or } } };
}

export async function albumMemberIds(terms: SearchTerms, signal: AbortSignal, language: string, clip: boolean) {
  const ids = new Set<string>();
  const query = withTimelineVisibility({ ...terms, withExif: true });
  if (await addRankedIds(query, ids, signal, language, clip)) return ids;
  if (query.queryAssetId) throw new Error('Smart album search unavailable');
  let page = 1;
  while (page) {
    const { assets } = await searchAssets({ metadataSearchDto: { ...query, page } }, { signal });
    for (const item of assets.items) ids.add(item.id);
    page = Number(assets.nextPage) || 0;
  }
  return ids;
}

// 排名查询先耗尽文字和语义游标，仅保留唯一 ID。分段取详情后按本轮顺序还原。
export async function rankedAlbumShuffle(terms: SearchTerms, signal: AbortSignal, language: string, clip: boolean) {
  const ids = new Set<string>();
  const query = withTimelineVisibility({ ...terms, withExif: false });
  if (query.queryAssetId && query.filter && clip) {
    // 结构化以图搜图的官方接口不提供续页。Fork 接口按游标读取，浏览筛选在取详情时求交。
    let cursor: string | undefined;
    do {
      const response = await fetch(`${getBaseUrl()}/fork/search/smart`, {
        method: 'POST',
        credentials: 'include',
        signal,
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          queryAssetId: query.queryAssetId,
          filter: query.filter,
          language,
          size: 250,
          withExif: false,
          cursor,
        }),
      });
      if (!response.ok) throw new Error(`Smart album search failed: ${response.status}`);
      const { assets }: { assets: { items: Pick<AssetResponseDto, 'id'>[]; nextCursor?: string | null } } =
        await response.json();
      for (const item of assets.items) ids.add(item.id);
      cursor = assets.nextCursor ?? undefined;
    } while (cursor);
  } else if (!(await addRankedIds(query, ids, signal, language, clip)))
    throw new Error('Smart album search unavailable');
  signal.throwIfAborted();
  const order = shuffle([...ids]);
  const size = 60;
  return async (page: number, signal: AbortSignal) => {
    const end = page * size;
    const batch = order.slice(end - size, end);
    const items: AssetResponseDto[] = [];
    if (batch.length > 0) {
      const { assets } = await searchAssets(
        {
          metadataSearchDto: {
            filter: {
              visibility: query.filter?.visibility ?? { eq: query.visibility ?? AssetVisibility.Timeline },
              trashedAt: query.filter?.trashedAt ?? { eq: null },
              or: batch.map((id) => ({ id: { eq: id } })),
            },
            forkAlbumBrowse: terms.forkAlbumBrowse,
            size,
            withExif: true,
          } as SearchTerms,
        },
        { signal },
      );
      const byId = new Map(assets.items.map((asset) => [asset.id, asset]));
      for (const id of batch) {
        const asset = byId.get(id);
        if (asset) items.push(asset);
      }
    }
    return { albums: { items: [] }, assets: { items, nextPage: end < order.length ? String(page + 1) : null } };
  };
}

export async function timelineExclusions(signal: AbortSignal) {
  const { timelineExclusions: keys = [] } = await readAlbumCategories(signal);
  if (keys.length === 0) return;
  const albumIds = keys.filter((key) => !key.startsWith('smart:'));
  const smart = new Set(keys.filter((key) => key.startsWith('smart:')));
  if (smart.size === 0) return { albumIds };
  const all = await readSearchPresets(signal);
  const presets = all.filter((p) => smart.has('smart:' + p.id));
  return { albumIds, ...(await resolveRules(presets, signal, get(lang), true)) };
}
