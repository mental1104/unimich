import { getSearchPresetQuery } from '#lib/managers/search-manager.svelte.ts';
import { albumCategoriesQueryKey } from '#lib/queries/album-category.query.ts';
import { asMutation, executeMutation, queryClient } from '#lib/queries/client.ts';
import { unifiedTextQuery } from '#lib/queries/unified-search.query.ts';
import type { SearchPresetConditions } from '#lib/utils/search-presets.ts';
import {
  AssetOrder,
  AssetVisibility,
  SearchOrderField,
  getBaseUrl,
  searchAssets,
  searchSmart,
  type MetadataSearchDto,
  type SmartSearchDto,
} from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

/** 当前账号登记项；内置登记项不存储在用户表中。 */
export interface SearchPreset {
  id: string;
  name: string;
  conditions: SearchPresetConditions;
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
  if (!response.ok) throw new Error(`Search preset update failed: ${response.status}`);
  return command.method === 'DELETE' ? undefined : response.json();
}

/** @returns 写入成功后刷新个人登记缓存，失败由共享错误处理显示。 */
export const searchPresetMutation = () =>
  asMutation(writeSearchPreset, {
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: albumCategoriesQueryKey }),
        queryClient.invalidateQueries({ queryKey: searchPresetsQueryKey }),
        queryClient.invalidateQueries({ queryKey: searchCatalogQueryKey }),
      ]);
    },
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

/** 卡片自动封面读取；文字匹配直接取最新照片，不创建后台语义搜索。 */
export const getSearchPresetCoverQuery = (preset: SearchPreset) =>
  queryOptions({
    queryKey: ['saved-search-latest', preset.id, preset.conditions],
    staleTime: 30_000,
    queryFn: async ({ signal }) => {
      const terms = getSearchPresetQuery(preset.conditions) as MetadataSearchDto &
        Pick<SmartSearchDto, 'query' | 'queryAssetId'>;
      const options = {
        ...terms,
        page: 1,
        size: 1,
        ...(terms.filter
          ? {
              orderBy: { field: SearchOrderField.FileCreatedAt, direction: AssetOrder.Desc },
              filter: { ...terms.filter, visibility: terms.filter.visibility ?? { eq: AssetVisibility.Timeline } },
            }
          : { order: AssetOrder.Desc, visibility: terms.visibility ?? AssetVisibility.Timeline }),
      };
      const unified = unifiedTextQuery(options);
      if (unified) {
        const response = await fetch(`${getBaseUrl()}/fork/search-presets/cover-preview`, {
          method: 'POST',
          credentials: 'include',
          signal,
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(unified),
        });
        if (!response.ok) throw new Error(`Search cover preview failed: ${response.status}`);
        return ((await response.json()) as { assetId: string | null }).assetId;
      }
      const result = terms.queryAssetId
        ? await searchSmart({ smartSearchDto: options }, { signal })
        : await searchAssets({ metadataSearchDto: options }, { signal });
      return result.assets.items[0]?.id ?? null;
    },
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
