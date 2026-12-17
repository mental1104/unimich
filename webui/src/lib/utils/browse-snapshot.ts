import { getBaseUrl } from '@immich/sdk';
import { toastManager } from '@immich/ui';
import { t } from 'svelte-i18n';
import { get } from 'svelte/store';

export type BrowseScope = 'albums' | `album:${string}` | `person:${string}`;
type Snapshot = Record<string, string>;
type Entry = { loaded?: boolean; values: Snapshot; pending?: Promise<void> | undefined; revision: number };
const cache = new Map<string, Entry>();

function endpoint(user: string, scope: BrowseScope) {
  return `${getBaseUrl()}/fork/browse-preferences/${scope}?userId=${encodeURIComponent(user)}`;
}

function enqueue(entry: Entry, url: string, patch: Snapshot) {
  // 同一对象连续切换时串行提交，其他对象互不阻塞。
  entry.revision++;
  const pending = (entry.pending ?? Promise.resolve())
    .then(async () => {
      const response = await fetch(url, {
        method: 'PATCH',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(patch),
        keepalive: true,
        signal: AbortSignal.timeout(8000),
      });
      if (!response.ok) throw new Error('Browse snapshot update failed');
    })
    .catch(() => {
      toastManager.danger(get(t)('errors.unable_to_save_settings'));
    })
    .finally(() => {
      if (entry.pending === pending) entry.pending = undefined;
    });
  entry.pending = pending;
  return pending;
}

export function snapshotFor(user: string, scope: string) {
  const entry = cache.get(user + '.' + scope);
  if (!entry) return;
  return {
    read: (key: string) =>
      scope === 'albums' && key !== 'categoryOrder'
        ? undefined
        : (entry.values[key] ?? (entry.loaded ? null : undefined)),
    save(key: string, value: string) {
      if (scope === 'albums' && key !== 'categoryOrder') return;
      entry.values[key] = value;
      void enqueue(entry, endpoint(user, scope as BrowseScope), { [key]: value });
    },
  };
}

// 页面加载时按 ID 读取，不遍历人物或相簿列表。旧浏览器只可补齐尚未创建的快照。
export async function loadSnapshot(user: string, scope: BrowseScope) {
  if (scope !== 'albums' && !/^(album:(smart:)?|person:)[a-zA-Z0-9_-]+$/.test(scope)) return;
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
        scope === 'albums'
          ? ['categoryOrder']
          : scope.startsWith('person:')
            ? ['sort', 'ratings']
            : ['sort', 'ratings', 'media', 'albumFilter'];
      const legacy: Snapshot = {};
      for (const field of fields) {
        const value = localStorage.getItem(prefix + field);
        if (value) legacy[field] = value;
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
