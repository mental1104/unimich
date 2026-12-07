import { asMutation, queryClient } from '#lib/queries/client.ts';
import type { SearchPresetConditions } from '#lib/utils/search-presets.ts';
import { getBaseUrl } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

/** 当前账号登记项；内置登记项不存储在用户表中。 */
export interface SearchPreset {
  id: string;
  name: string;
  conditions: SearchPresetConditions;
  folderId?: string | null;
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
    onSuccess: () => queryClient.invalidateQueries({ queryKey: searchCatalogQueryKey }),
    meta: { error: { toast: 'errors.something_went_wrong' } },
  });
