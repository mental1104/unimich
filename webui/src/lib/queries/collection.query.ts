import type { albumBrowse } from '#lib/components/album-page/album-browse.svelte.ts';
import { getSearchPresetQuery, structuredTerms } from '#lib/managers/search-manager.svelte.ts';
import { readAlbumCategories } from '#lib/queries/album-category.query.ts';
import { personExclusionIds } from '#lib/queries/people-preferences.ts';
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
export async function pendingScope(
  signal: AbortSignal,
  language: string,
  clip: boolean,
  ratings?: (number | null)[],
): Promise<{ rules: SearchTerms[]; excludedIds: string[] }> {
  const saved = await readSearchPresets(signal);
  const presets = saved.filter((preset) => preset.countsAsOrganized !== false);
  const { rules, excludedIds } = await resolveRules(presets, signal, language, clip);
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

export async function exploreCovers(
  seed: number,
  signal: AbortSignal,
): Promise<{ themes: Record<string, { ids: string[]; total: number }>; themesUnavailable?: boolean }> {
  return readExploreCovers('covers', seed, signal);
}

export async function exploreTopics(
  seed: number,
  signal: AbortSignal,
): Promise<{ themes: Record<string, { ids: string[]; total: number; zh: string; en: string }> }> {
  return readExploreCovers('topics', seed, signal);
}

async function readExploreCovers(mode: 'topics' | 'covers', seed: number, signal: AbortSignal) {
  const response = await fetch(`${getBaseUrl()}/fork/search/explore`, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ mode, seed }),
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

export type ExploreScope = { theme: string; seed: number; anchor?: string };

// 每次进入专题固定种子和初始封面。用服务端扫描游标翻页，页面请求失败时保留原游标重试。
function explorePager({ theme, seed, anchor }: ExploreScope) {
  let after: string | undefined;
  const cursors = new Set<string>();
  return async (page: number, signal: AbortSignal) => {
    const response = await fetch(`${getBaseUrl()}/fork/search/explore`, {
      method: 'POST',
      credentials: 'include',
      cache: 'no-store',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ mode: 'page', theme, seed, anchor, after }),
      signal,
    });
    if (!response.ok) throw new Error(`Explore failed: ${response.status}`);
    const result: { items: AssetResponseDto[]; total: number; hasNext: boolean; next?: string } = await response.json();
    if (result.hasNext) {
      if (!result.next || cursors.has(result.next)) throw new Error('Invalid explore cursor');
      cursors.add(result.next);
      after = result.next;
    }
    return {
      albums: { items: [] },
      assets: { ...result, nextPage: result.hasNext ? String(page + 1) : null },
    };
  };
}

export function collectionLoader(
  albumIds: string[] | undefined,
  language: string,
  clip: boolean,
  ratings?: (number | null)[],
  shuffleSeed?: number,
  latest = false,
  oldest = false,
  explore?: ExploreScope,
) {
  const explorePage = explore && explorePager(explore);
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
      if (explorePage) return explorePage(page, signal);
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
  const saved: SearchTerms = {
    ...getSearchPresetQuery(scope.preset.conditions, personExclusionIds()),
    forkAlbumBrowse: scope.browse,
  };
  const base: SearchTerms = { ...structuredTerms(saved), forkAlbumBrowse: scope.browse };
  // 后端以根条件 AND (分支1 OR 分支2) 查询。将追加条件分配到文件名分支，保留原有前缀、路径等限制。
  const { or: savedNames, ...savedFilter } = base.filter ?? {};
  const { or: extraNames, ...extraFilter } = filter;
  const visibility = savedFilter.visibility ?? { eq: AssetVisibility.Timeline };
  const newText = extra.query || extra.queryAssetId;
  // 两组独立的文件名候选或两次文字排名都无法无损合成一个请求，按原规则全部命中的 ID 求交。
  if ('forkGroups' in extraFilter || (savedNames && extraNames) || (newText && (base.query || base.queryAssetId))) {
    return { terms: { ...extra, filter: { visibility, ...filter, trashedAt: { eq: null } } }, membership: saved };
  }
  const names = savedNames ?? extraNames;
  const or = names
    ? names.map((branch) => ({ ...extraFilter, ...branch }))
    : Object.keys(extraFilter).length > 0
      ? [extraFilter]
      : undefined;
  return {
    terms: { ...(newText ? extra : base), filter: { ...savedFilter, visibility, trashedAt: { eq: null }, or } },
  };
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

type TimelineExclusions = { albumIds: string[]; rules?: SearchTerms[]; excludedIds?: string[] };

export async function timelineExclusions(
  signal: AbortSignal,
  includePeople = false,
): Promise<TimelineExclusions | undefined> {
  if (!includePeople) return;
  const { loadPersonExclusions } = await import('./people-preferences.ts');
  const [scope, ids] = await Promise.all([albumExclusions(signal), loadPersonExclusions(signal)]);
  if (ids.length === 0) return scope;
  const rule: SearchTerms = { filter: { personIds: { any: ids } } };
  return {
    albumIds: scope?.albumIds ?? [],
    rules: [...(scope && 'rules' in scope ? scope.rules : []), rule],
    excludedIds: scope && 'excludedIds' in scope ? scope.excludedIds : [],
  };
}
async function albumExclusions(signal: AbortSignal) {
  const { timelineExclusions: keys = [] } = await readAlbumCategories(signal);
  if (keys.length === 0) return;
  const albumIds = keys.filter((key) => !key.startsWith('smart:'));
  const smart = new Set(keys.filter((key) => key.startsWith('smart:')));
  if (smart.size === 0) return { albumIds };
  const all = await readSearchPresets(signal);
  const presets = all.filter((p) => smart.has('smart:' + p.id));
  return { albumIds, ...(await resolveRules(presets, signal, get(lang), true)) };
}
