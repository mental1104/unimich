import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { getBaseUrl } from '@immich/sdk';

// 合并同一轮渲染的可见堆叠。只查询当前窗口，不阻塞缩略图，也不跨账号缓存结果。
type Request = { id: string; signal: AbortSignal; resolve: (matched: boolean) => void };
let pending: Request[] = [];
async function query(requests: Request[]) {
  const ids = [...new Set(requests.map((item) => item.id))];
  let matches = new Set<string>();
  try {
    const response = await fetch(getBaseUrl() + '/fork/photo-versions/query', {
      method: 'POST',
      credentials: 'include',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ids }),
      signal: AbortSignal.timeout(5000),
    });
    if (response.ok) {
      const result: unknown = await response.json();
      if (Array.isArray(result)) matches = new Set(result);
    }
  } catch {
    /* 旧服务或离线时保持普通分组。 */
  }
  for (const item of requests) if (!item.signal.aborted) item.resolve(matches.has(item.id));
}

function flush() {
  const items = pending.filter((item) => !item.signal.aborted);
  pending = [];
  for (let i = 0; i < items.length; i += 250) void query(items.slice(i, i + 250));
}

export function versionLabel(stackId: () => string | undefined) {
  let matched = $state(false);
  $effect(() => {
    const id = stackId();
    matched = false;
    if (!id || authManager.isSharedLink || !authManager.authenticated) return;
    const controller = new AbortController();
    if (pending.length === 0) queueMicrotask(flush);
    pending.push({ id, signal: controller.signal, resolve: (value) => (matched = value) });
    return () => controller.abort();
  });
  return {
    get matched() {
      return matched;
    },
  };
}
