import { getSearchPresetQuery } from '#lib/managers/search-manager.svelte.ts';
import { asMutation, queryClient } from '#lib/queries/client.ts';
import { pendingScope, withTimelineVisibility } from '#lib/queries/collection.query.ts';
import { getSearchCatalogQuery, type SearchPreset } from '#lib/queries/search-preset.query.ts';
import {
  gameCandidates,
  pendingGroups,
  repairTargets,
  type AlbumDay,
  type PendingPhoto,
  type VisualMatch,
} from '#lib/utils/pending-groups.ts';
import type { SearchPresetConditions } from '#lib/utils/search-presets.ts';
import { getBaseUrl, searchAssetStatistics, searchAssets } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

interface Page {
  items: PendingPhoto[];
  albums: AlbumDay[];
  albumsTruncated: boolean;
  hasNext: boolean;
  nextCursor?: string;
}

async function request<T>(endpoint: string, body: unknown, signal?: AbortSignal): Promise<T> {
  const response = await fetch(getBaseUrl() + '/fork/' + endpoint, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal,
  });
  if (!response.ok) throw new Error('Pending request failed: ' + response.status);
  return response.json();
}

// 只有打开智能分组时才分析。每轮最多 5 万项，用户可接着分析更早的一批，不在浏览器中累计整座图库。
export async function loadPendingGroups(
  signal: AbortSignal,
  language: string,
  clip: boolean,
  ratings: (number | null)[] | undefined,
  progress: (count: number) => void,
) {
  const catalog = await queryClient.query(getSearchCatalogQuery());
  const scope = await pendingScope(signal, language, clip, ratings);
  const targets = repairTargets(catalog.presets);
  let page = 1;
  let cursor: string | undefined;
  let albums: AlbumDay[] = [];
  let truncated = false;
  return async function next() {
    const items = new Map<string, PendingPhoto>();
    for (let index = 0; index < 10; index++) {
      signal.throwIfAborted();
      const data: Page = await request('search/collection', { ...scope, mode: 'suggestions', page, cursor }, signal);
      if (page === 1) {
        albums = data.albums ?? [];
        truncated = data.albumsTruncated;
      }
      for (const item of data.items ?? []) items.set(item.id, item);
      progress(items.size);
      page++;
      if (data.hasNext && (!data.nextCursor || data.nextCursor === cursor)) throw new Error('Missing cursor');
      cursor = data.nextCursor;
      if (!cursor) break;
    }
    const photos = [...items.values()];
    const visual = new Map<string, VisualMatch>();
    let unavailable = false;
    if (clip) {
      for (const [presetId, ids] of gameCandidates(photos, targets)) {
        try {
          for (let i = 0; i < ids.length; i += 200) {
            const data = await request<{ items: VisualMatch[] }>(
              'search/suggest-prefixes',
              { presetId, assetIds: ids.slice(i, i + 200) },
              signal,
            );
            for (const match of data.items ?? []) visual.set(match.id, match);
          }
        } catch {
          signal.throwIfAborted();
          unavailable = true;
          break;
        }
      }
    }
    signal.throwIfAborted();
    return {
      groups: pendingGroups(photos, albums, targets, visual),
      photos,
      targets,
      visual,
      folders: catalog.folders,
      hasNext: !!cursor,
      truncated,
      unavailable,
    };
  };
}
export type GroupLoader = Awaited<ReturnType<typeof loadPendingGroups>>;
export type PendingAnalysis = Awaited<ReturnType<GroupLoader>>;

export const pendingQueryKey = ['pending-review'] as const;
export function getRuleSizeQuery(conditions: SearchPresetConditions) {
  return queryOptions({
    queryKey: [...pendingQueryKey, 'size', conditions],
    staleTime: 0,
    gcTime: 0,
    queryFn: async ({ signal }) => {
      const terms = getSearchPresetQuery(conditions);
      const statisticsSearchDto = withTimelineVisibility(terms);
      const result = await searchAssetStatistics({ statisticsSearchDto }, { signal });
      return result.total;
    },
  });
}
export function getReferencesQuery(target: SearchPreset) {
  return queryOptions({
    queryKey: [...pendingQueryKey, 'references', target.id, target.conditions],
    staleTime: 0,
    gcTime: 0,
    queryFn: async ({ signal }) => {
      const metadataSearchDto = withTimelineVisibility({ ...getSearchPresetQuery(target.conditions), size: 3 });
      const result = await searchAssets({ metadataSearchDto }, { signal });
      return result.assets.items;
    },
  });
}

export interface RepairInput {
  presetId: string;
  assetId: string;
  action: 'directory' | 'prefix';
}
export interface RepairPlan {
  from: string;
  to: string;
  proof: string;
  applied: boolean;
}
export const previewRepair = ({ presetId, ...command }: RepairInput, signal: AbortSignal) =>
  request<RepairPlan>('search-presets/' + presetId + '/correct-pending', command, signal);
export const repairMutation = () =>
  asMutation(
    async ({ presetId, ...command }: RepairInput & { confirm: string }) => {
      if (!command.confirm) throw new Error('Missing confirmation');
      const result = await request<RepairPlan>('search-presets/' + presetId + '/correct-pending', command);
      if (!result.applied) throw new Error('Correction was not applied');
      return result;
    },
    {
      meta: { error: { toast: false } },
      onSuccess: async () => {
        await queryClient.invalidateQueries({ queryKey: pendingQueryKey });
      },
    },
  );
