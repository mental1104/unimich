import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { getSmartAlbumQuery, structuredTerms } from '#lib/managers/search-manager.svelte.ts';
import { albumCategoriesQueryKey } from '#lib/queries/album-category.query.ts';
import { invalidateAlbums } from '#lib/queries/album.query.ts';
import { asMutation, executeMutation, queryClient } from '#lib/queries/client.ts';
import { personExclusionIds } from '#lib/queries/people-preferences.ts';
import { cancelUnifiedSearch, fetchUnifiedSearch, unifiedTextQuery } from '#lib/queries/unified-search.query.ts';
import { ExecutorQueue } from '#lib/utils/executor-queue.ts';
import type { SearchPresetConditions } from '#lib/utils/search-presets.ts';
import {
  AssetVisibility,
  deleteAlbum,
  getBaseUrl,
  searchAssets,
  type MetadataSearchDto,
  type SmartSearchDto,
} from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

/** 当前账号登记项；内置登记项不存储在用户表中。 */
export interface SearchPreset {
  createdAt?: string;
  updatedAt?: string;
  id: string;
  name: string;
  conditions: SearchPresetConditions;
  countsAsOrganized?: boolean;
  folderId?: string | null;
  sharedAlbumId?: string;
  coverAssetId?: string | null;
}
export const searchPresetsQueryKey = ['fork-search-presets'];

/** @param signal 关闭页面时取消。@returns 当前账号全部登记项；失败由弹框提供重试。 */
export async function readSearchPresets(signal?: AbortSignal): Promise<SearchPreset[]> {
  const response = await fetch(`${getBaseUrl()}/fork/search-presets`, { credentials: 'include', signal });
  if (!response.ok) throw new Error(`Search preset read failed: ${response.status}`);
  return response.json();
}

/** @returns 每次打开核对账号登记项的独立查询。 */
export const getSearchPresetsQuery = () =>
  queryOptions({ queryKey: searchPresetsQueryKey, queryFn: ({ signal }) => readSearchPresets(signal), staleTime: 0 });

/** 单次登记写命令；没有客户端提供的用户范围。 */
export type SearchPresetCommand =
  | {
      method: 'POST' | 'PATCH';
      id?: string;
      name: string;
      conditions: SearchPresetConditions;
      countsAsOrganized?: boolean;
      folderId?: string | null;
    }
  | { method: 'DELETE'; id: string };

/** @param command 自有登记项的新增、覆盖或删除。@returns 新增或更新后的规则，删除返回空；失败不修改缓存。 */
export async function writeSearchPreset(command: SearchPresetCommand): Promise<SearchPreset | undefined> {
  const suffix = command.method === 'POST' ? '' : `/${command.id}`;
  const response = await fetch(`${getBaseUrl()}/fork/search-presets${suffix}`, {
    method: command.method,
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: command.method === 'DELETE' ? undefined : JSON.stringify(command),
  });
  if (command.method === 'DELETE' && response.status === 409) throw new SharedPresetConflict();
  if (!response.ok) throw new Error(`Search preset update failed: ${response.status}`);
  return command.method === 'DELETE' ? undefined : response.json();
}

class SharedPresetConflict extends Error {}

/** 仅在删除冲突且用户确认后删除共享快照。二次核对关联，避免删除刚替换的相册。 */
export async function deleteSmartAlbum(id: string, confirmShare: (name: string) => Promise<boolean>) {
  const remove = () => writeSearchPreset({ method: 'DELETE', id });
  const current = async () => {
    const catalog = await queryClient.fetchQuery(getSearchCatalogQuery());
    return catalog.presets.find((p) => p.id === id);
  };
  try {
    await remove();
  } catch (error) {
    if (!(error instanceof SharedPresetConflict)) throw error;
    const preset = await current();
    if (!preset?.sharedAlbumId) return 'stale';
    if (!(await confirmShare(preset.name))) return 'cancelled';
    const latest = await current();
    if (latest?.sharedAlbumId !== preset.sharedAlbumId || latest.name !== preset.name) return 'stale';
    const albumId = preset.sharedAlbumId;
    await deleteAlbum({ id: albumId });
    queryClient.removeQueries({ queryKey: ['album', albumId] });
    void invalidateAlbums();
    void queryClient.invalidateQueries({ queryKey: ['shared-links'] });
    try {
      await remove();
    } catch {
      await refreshPresets();
      return 'partial';
    }
  }
  await refreshPresets();
  return 'deleted';
}

const refreshPresets = async () => {
  await Promise.all(
    [albumCategoriesQueryKey, searchPresetsQueryKey, searchCatalogQueryKey].map((queryKey) =>
      queryClient.invalidateQueries({ queryKey }),
    ),
  );
};

/** @returns 写入成功后刷新个人登记缓存，失败由共享错误处理显示。 */
export const searchPresetMutation = () =>
  asMutation(writeSearchPreset, {
    onSuccess: refreshPresets,
    meta: { error: { toast: 'errors.something_went_wrong' } },
  });

/** 当前账号的一级目录；文件夹不含父级，规则不保存照片ID清单。 */
export interface SearchPresetFolder {
  id: string;
  name: string;
}
/** 完整的自有规则目录；内置规则由Web提供。 */
export interface SearchPresetCatalog {
  presets: SearchPreset[];
  folders: SearchPresetFolder[];
}
export const searchCatalogQueryKey = ['fork-search-catalog'];
/** @returns 每次进入管理页重新读取账号目录；读取失败由页面重试。 */
export const getSearchCatalogQuery = () =>
  queryOptions({
    queryKey: searchCatalogQueryKey,
    queryFn: async ({ signal }): Promise<SearchPresetCatalog> => {
      const response = await fetch(`${getBaseUrl()}/fork/search-presets/catalog`, { credentials: 'include', signal });
      if (!response.ok) throw new Error(`Search catalog read failed: ${response.status}`);
      return response.json();
    },
    staleTime: 0,
  });
/** 文件夹单次写命令；删除只解除分组，不删除规则。 */
type FolderCommand = { method: 'POST' | 'PATCH'; id?: string; name: string } | { method: 'DELETE'; id: string };
/** @param command 新建、重命名或删除自有文件夹。@returns 写入完成；失败不刷新目录。 */
async function writeFolder(command: FolderCommand): Promise<void> {
  const suffix = command.method === 'POST' ? '' : `/${command.id}`;
  const response = await fetch(`${getBaseUrl()}/fork/search-presets/folders${suffix}`, {
    method: command.method,
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: command.method === 'DELETE' ? undefined : JSON.stringify({ name: command.name }),
  });
  if (!response.ok) throw new Error(`Search folder update failed: ${response.status}`);
}
/** @returns 写入后刷新目录和旧登记弹框；失败由统一toast说明。 */
export const searchFolderMutation = () =>
  asMutation(writeFolder, {
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: albumCategoriesQueryKey }),
        queryClient.invalidateQueries({ queryKey: searchCatalogQueryKey }),
        queryClient.invalidateQueries({ queryKey: searchPresetsQueryKey }),
      ]);
    },
    meta: { error: { toast: 'errors.something_went_wrong' } },
  });

/** 一次移动只描述规则位置，不提交名称或搜索条件。 */
export interface SearchPresetMove {
  id: string;
  folderId: string | null;
  beforeId: string | null;
}
/** @param command 规则ID、目标组、插入前的规则ID；空锚点表示末尾。@returns 完成持久化；失败抛错，由统一toast显示。 */
async function moveSearchPreset({ id, ...position }: SearchPresetMove): Promise<void> {
  const response = await fetch(`${getBaseUrl()}/fork/search-presets/${id}/position`, {
    method: 'PATCH',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(position),
  });
  if (!response.ok) throw new Error(`Search rule move failed: ${response.status}`);
}
/** @returns 移动成功后重新读取服务器目录，保持跨刷新、跨浏览器一致。 */
export const searchPresetMoveMutation = () =>
  asMutation(moveSearchPreset, {
    onSuccess: async () => {
      await Promise.all(
        [searchCatalogQueryKey, albumCategoriesQueryKey].map((queryKey) => queryClient.invalidateQueries({ queryKey })),
      );
    },
    meta: { error: { toast: 'errors.something_went_wrong' } },
  });

/** 封面单独写入，避免覆盖其他浏览器刚修改的搜索条件。 */
export const searchPresetCoverMutation = () =>
  asMutation(
    async ({ id, assetId }: { id: string; assetId: string | null }) => {
      const response = await fetch(`${getBaseUrl()}/fork/search-presets/${id}/cover`, {
        method: 'PATCH',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ assetId }),
      });
      if (!response.ok) throw new Error(`Search cover update failed: ${response.status}`);
    },
    {
      onSuccess: () => queryClient.invalidateQueries({ queryKey: searchCatalogQueryKey }),
      meta: { error: { toast: 'errors.something_went_wrong' } },
    },
  );

// 只按已保存的条件判断成员，不带入浏览时的临时星级、收藏、媒体和排序。
async function coverCandidate(preset: SearchPreset, signal: AbortSignal, excludedPeople: string[], id?: string) {
  const raw = getSmartAlbumQuery(preset.conditions, excludedPeople);
  // 语义搜索不接受顶层 id，必须和其他条件一起放进 filter。
  const terms = ('query' in raw || 'queryAssetId' in raw ? structuredTerms(raw) : raw) as MetadataSearchDto &
    Pick<SmartSearchDto, 'query' | 'queryAssetId'>;
  const options = {
    ...terms,
    size: 1,
    forkAlbumBrowse: id ? {} : { order: 'random', shuffleSeed: crypto.getRandomValues(new Uint32Array(1))[0] },
    ...(terms.filter
      ? {
          filter: {
            ...terms.filter,
            trashedAt: { eq: null },
            visibility: terms.filter.visibility ?? { eq: AssetVisibility.Timeline },
            ...(id && { id: { eq: id } }),
          },
        }
      : { id, visibility: terms.visibility ?? AssetVisibility.Timeline }),
  };
  const unified = unifiedTextQuery(options) ?? (terms.queryAssetId ? options : undefined);
  if (!unified) {
    const result = await searchAssets({ metadataSearchDto: options }, { signal });
    return result.assets.items[0]?.id ?? null;
  }
  let cursor: string | undefined;
  try {
    for (let attempt = 0; attempt < 40; attempt++) {
      signal.throwIfAborted();
      const result = await fetchUnifiedSearch({ ...unified, size: 1 }, cursor, signal);
      cursor = result.assets.nextCursor ?? undefined;
      if (result.assets.items.length > 0) return result.assets.items[0].id;
      if (result.semanticStatus === 'failed') throw new Error('Cover search failed');
      if (!cursor) return null;
      if (result.phase === 'semantic' && result.semanticStatus === 'pending')
        await new Promise((resolve) => setTimeout(resolve, 500));
    }
    throw new Error('Cover search still pending');
  } finally {
    if (cursor) void cancelUnifiedSearch(cursor).catch(() => {});
  }
}

// 封面独立于媒体筛选，短时间内复用已验证的候选，避免切换时重复校验。
const coverQueue = new ExecutorQueue({ concurrency: 3 });

export const getSearchPresetCoverQuery = (preset: SearchPreset, excludedPeople = personExclusionIds()) =>
  queryOptions({
    queryKey: [
      'saved-search-cover',
      authManager.user.id,
      preset.id,
      preset.updatedAt,
      preset.conditions,
      preset.coverAssetId,
      excludedPeople,
    ],
    staleTime: 60_000,
    queryFn: ({ signal }) =>
      coverQueue.addTask(async () => {
        signal.throwIfAborted();
        const current = preset.coverAssetId ?? null;
        if (current) {
          const match = await coverCandidate(preset, signal, excludedPeople, current);
          if (match === current) return current;
          if (match) throw new Error('Unexpected cover candidate');
        }
        const next = await coverCandidate(preset, signal, excludedPeople);
        signal.throwIfAborted();
        // 人物偏好仅影响展示，不能用临时封面覆盖用户保存的选择。
        if (next === current || (current && excludedPeople.length > 0)) return next;
        // 初次选取和失效重选都写回同一条记录，写前再次检查其他窗口是否已更新。
        const catalog = await queryClient.fetchQuery(getSearchCatalogQuery());
        const fresh = catalog.presets.find((p) => p.id === preset.id);
        signal.throwIfAborted();
        if (
          !fresh ||
          (fresh.coverAssetId ?? null) !== current ||
          JSON.stringify(fresh.conditions) !== JSON.stringify(preset.conditions)
        )
          return null;
        await executeMutation(searchPresetCoverMutation, [{ id: preset.id, assetId: next }]);
        return next;
      }),
  });

/** 移动目录只提交一个锚点，保留其他浏览器编辑的名称及目录内规则。 */
export const searchFolderMoveMutation = () =>
  asMutation(
    async ({ id, beforeId }: { id: string; beforeId: string | null }) => {
      const response = await fetch(`${getBaseUrl()}/fork/search-presets/folders/${id}/position`, {
        method: 'PATCH',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ beforeId }),
      });
      if (!response.ok) throw new Error(`Search folder move failed: ${response.status}`);
    },
    {
      onSuccess: () => queryClient.invalidateQueries({ queryKey: searchCatalogQueryKey }),
      meta: { error: { toast: 'errors.something_went_wrong' } },
    },
  );

/** 仅保存时为普通分组建立对应目录，取消编辑不改变目录。 */
export async function resolveAlbumFolder(name: string): Promise<string | null | undefined> {
  if (!name) return null;
  const find = () =>
    queryClient.getQueryData<SearchPresetCatalog>(searchCatalogQueryKey)?.folders.find((f) => f.name.trim() === name)
      ?.id;
  const existing = find();
  if (existing) return existing;
  await executeMutation(searchFolderMutation, [{ method: 'POST', name }]);
  return find();
}

/** 仅更新归属，失败后也重新读取已成功的部分。 */
export const moveSmartAlbumsMutation = () =>
  asMutation(
    async ({ presets, folderId }: { presets: SearchPreset[]; folderId: string | null }) => {
      for (const preset of presets) {
        if ((preset.folderId ?? null) !== folderId) await moveSearchPreset({ id: preset.id, folderId, beforeId: null });
      }
      return true;
    },
    {
      onSettled: async () => {
        await Promise.all(
          [searchCatalogQueryKey, albumCategoriesQueryKey, searchPresetsQueryKey].map((queryKey) =>
            queryClient.invalidateQueries({ queryKey }),
          ),
        );
      },
      meta: { error: { toast: 'errors.something_went_wrong' } },
    },
  );
