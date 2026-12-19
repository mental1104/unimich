import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { AlbumSortBy, albumViewSettings, customAlbumOrders } from '#lib/stores/preferences.store.ts';
import { getBaseUrl } from '@immich/sdk';
import { toastManager } from '@immich/ui';
import { t } from 'svelte-i18n';
import { get } from 'svelte/store';

export type BrowseScope = 'map' | 'albums' | `album:${string}` | `person:${string}`;
type Snapshot = Record<string, string>;
type Entry = { loaded?: boolean; values: Snapshot; pending?: Promise<void> | undefined; revision: number };
const cache = new Map<string, Entry>();

function endpoint(user: string, scope: BrowseScope | 'album-order') {
  return `${getBaseUrl()}/fork/browse-preferences/${scope}?userId=${encodeURIComponent(user)}`;
}

function enqueue(entry: Entry, url: string, patch: Snapshot, settled?: (saved: boolean) => void) {
  // 同一对象连续切换时串行提交，其他对象互不阻塞。
  entry.revision++;
  const pending = (entry.pending ?? Promise.resolve())
    .then(async () => {
      const body = JSON.stringify(patch);
      const response = await fetch(url, {
        method: 'PATCH',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body,
        keepalive: body.length < 60_000,
        signal: AbortSignal.timeout(8000),
      });
      if (!response.ok) throw new Error('Browse snapshot update failed');
    })
    .then(() => settled?.(true))
    .catch(() => {
      settled?.(false);
      toastManager.danger(get(t)('errors.unable_to_save_settings'));
    })
    .finally(() => {
      if (entry.pending === pending) entry.pending = undefined;
    });
  entry.pending = pending;
  return pending;
}

export function snapshotFor(user: string, scope: string) {
  // 地图只同步城市门槛，评分等筛选仍由各浏览器单独记忆。
  const localOnly = (key: string) =>
    (scope === 'albums' && key !== 'categoryOrder') || (scope === 'map' && key !== 'cityMinimum');
  const entry = cache.get(user + '.' + scope);
  if (!entry) return;
  return {
    read: (key: string) => (localOnly(key) ? undefined : (entry.values[key] ?? (entry.loaded ? null : undefined))),
    save(key: string, value: string) {
      if (localOnly(key)) return;
      entry.values[key] = value;
      void enqueue(entry, endpoint(user, scope as BrowseScope), { [key]: value });
    },
  };
}

// 页面加载时按 ID 读取，不遍历人物或相簿列表。旧浏览器只可补齐尚未创建的快照。
export async function loadSnapshot(user: string, scope: BrowseScope) {
  if (scope !== 'map' && scope !== 'albums' && !/^(album:(smart:)?|person:)[a-zA-Z0-9_-]+$/.test(scope)) return;
  const key = user + '.' + scope;
  const entry: Entry = cache.get(key) ?? { values: {}, revision: 0 };
  cache.set(key, entry);
  const revision = ++entry.revision;
  const url = endpoint(user, scope);
  try {
    await entry.pending;
    const response = await fetch(url, { credentials: 'include', cache: 'no-store', signal: AbortSignal.timeout(4000) });
    if (!response.ok) return;
    const values: Snapshot = await response.json();
    if (entry.revision !== revision || !values || typeof values !== 'object' || Array.isArray(values)) return;
    const prefix = 'immich.browse.' + key + '.';
    if (Object.keys(values).length === 0) {
      const fields =
        scope === 'map'
          ? ['cityMinimum']
          : scope === 'albums'
            ? ['categoryOrder']
            : scope.startsWith('person:')
              ? ['sort', 'ratings']
              : ['sort', 'ratings', 'media', 'albumFilter'];
      const legacy: Snapshot = {};
      for (const field of fields) {
        const value = localStorage.getItem(prefix + field);
        if (value && (scope !== 'map' || ['1', '10', '20', '50', '100'].includes(value))) legacy[field] = value;
      }
      if (Object.keys(legacy).length > 0) {
        entry.values = legacy;
        void enqueue(entry, url + '&initial=true', legacy);
      }
      return;
    }
    entry.loaded = true;
    entry.values = values;
    for (const [field, value] of Object.entries(values)) localStorage.setItem(prefix + field, value);
  } catch {
    // 服务不可达或浏览器禁用存储时，保留内存与本机偏好。
  }
}

/** 返回该账号独立的相簿排序队列，避免与分区顺序互相覆盖。 */
function albumOrderEntry(user: string): Entry {
  const key = user + '.album-order';
  const entry = cache.get(key) ?? { values: {}, revision: 0 };
  cache.set(key, entry);
  return entry;
}

/** 将当前账号的完整混排顺序写入本地和服务端，连续拖动按发生顺序提交。 */
export function saveAlbumOrder(user: string, ids: string[]) {
  const entry = albumOrderEntry(user);
  // 每批拖动从上次稳定状态开始。只回滚队尾失败的写入，不覆盖后续拖动。
  if (!entry.pending) entry.values.order = get(customAlbumOrders)[user]?.join(',') ?? '';
  customAlbumOrders.update((orders) => ({ ...orders, [user]: ids }));
  const order = ids.join(',');
  const pending = enqueue(entry, endpoint(user, 'album-order'), { order }, (saved) => {
    if (saved) entry.values.order = order;
    else if (entry.pending === pending) {
      const previous = entry.values.order;
      customAlbumOrders.update((orders) => ({ ...orders, [user]: previous ? previous.split(',') : [] }));
    }
  });
  return pending;
}

/** 进入目录时恢复个人顺序。旧设备只能初始化空快照，迟到的读取不能覆盖新拖动。 */
export async function loadAlbumOrder() {
  if (!authManager.authenticated) return;
  const user = authManager.user.id;
  const entry = albumOrderEntry(user);
  const revision = ++entry.revision;
  const url = endpoint(user, 'album-order');
  await entry.pending;
  try {
    const response = await fetch(url, { credentials: 'include', cache: 'no-store', signal: AbortSignal.timeout(4000) });
    if (!response.ok) return;
    const values = await response.json();
    if (entry.revision !== revision || !authManager.authenticated || authManager.user.id !== user) return;
    const local = get(customAlbumOrders)[user];
    if (typeof values?.order === 'string' && values.order) {
      customAlbumOrders.update((orders) => ({ ...orders, [user]: values.order.split(',') }));
      // 新设备直接展示已保存的顺序，后续保留本机主动选择的日期等排序方式。
      if (!local?.length) albumViewSettings.update((settings) => ({ ...settings, sortBy: AlbumSortBy.Custom }));
    } else if (local?.length && values && !Array.isArray(values) && Object.keys(values).length === 0) {
      await enqueue(entry, url + '&initial=true', { order: local.join(',') });
    }
  } catch {
    // 网络不可用时沿用本机顺序，不能把读取失败当作空快照。
  }
}
