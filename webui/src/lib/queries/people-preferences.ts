import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { queryClient } from '#lib/queries/client.ts';
import { customPeopleOrders } from '#lib/stores/preferences.store.ts';
import { getAllPeople, getBaseUrl } from '@immich/sdk';
import { toastManager } from '@immich/ui';
import { t } from 'svelte-i18n';
import { SvelteMap } from 'svelte/reactivity';
import { get } from 'svelte/store';

type Values = Record<string, string>;
const pending = new Map<string, Promise<void>>();
const exclusions = new SvelteMap<string, Values>();
const saving = new Set<string>();
const revisions = new Map<string, number>();

function endpoint(
  user: string,
  scope: 'people-graph' | 'people' | 'people-headings' | 'people-timeline' | 'people-ignored',
) {
  return `${getBaseUrl()}/fork/browse-preferences/${scope}?userId=${encodeURIComponent(user)}`;
}
async function read(url: string, signal?: AbortSignal): Promise<Values | undefined> {
  try {
    const timeout = AbortSignal.timeout(4000);
    const response = await fetch(url, {
      credentials: 'include',
      cache: 'no-store',
      signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
    });
    if (!response.ok) return;
    const values = await response.json();
    if (values && typeof values === 'object' && !Array.isArray(values)) return values;
  } catch {
    // 暂时无法连接时沿用当前账号已加载的偏好。
  }
}
async function write(url: string, patch: Values) {
  const body = JSON.stringify(patch);
  const response = await fetch(url, {
    method: 'PATCH',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body,
    keepalive: body.length < 60_000,
    signal: AbortSignal.timeout(8000),
  });
  if (!response.ok) throw new Error('People preferences update failed');
}
function failed() {
  toastManager.danger(get(t)('errors.unable_to_save_settings'));
}
function displayOrder(user: string, ids: string[]) {
  customPeopleOrders.update((orders) => ({ ...orders, [user]: ids }));
}
export async function loadPeopleOrder() {
  const user = authManager.user.id;
  await pending.get(user);
  const url = endpoint(user, 'people');
  const local = get(customPeopleOrders)[user];
  const values = await read(url);
  if (!values || local !== get(customPeopleOrders)[user]) return;
  if (values.order) displayOrder(user, values.order.split(','));
  else if (local?.length) await write(url + '&initial=true', { order: local.join(',') }).catch(failed);
}
export function savePeopleOrder(ids: string[]) {
  const user = authManager.user.id;
  displayOrder(user, ids);
  // 每次提交完整顺序，连续拖动按发生顺序写入。
  void queueOrderUpdate(user, () => write(endpoint(user, 'people'), { order: ids.join(',') })).catch(failed);
}
export function movePersonFirst(id: string) {
  const user = authManager.user.id;
  return queueOrderUpdate(user, async () => {
    // 详情页可能从照片直接进入，先读取完整顺序，读取失败时避免覆盖其他人物的排序。
    const url = endpoint(user, 'people');
    const values = await read(url);
    if (!values) throw new Error('People order unavailable');
    const local = get(customPeopleOrders)[user];
    const order = values.order ? values.order.split(',') : (local ?? []);
    const ids = [id, ...order.filter((other) => other !== id)];
    if (values.order !== ids.join(',')) await write(url, { order: ids.join(',') });
    if (local === get(customPeopleOrders)[user]) displayOrder(user, ids);
    toastManager.primary(get(t)('person_moved_first'));
  }).catch(failed);
}
function queueOrderUpdate(user: string, update: () => Promise<void>) {
  const request = (pending.get(user) ?? Promise.resolve()).then(update);
  // 调用方处理本次失败，后续排序仍可继续。
  const settled = request
    .catch(() => undefined)
    .finally(() => {
      if (pending.get(user) === settled) pending.delete(user);
    });
  pending.set(user, settled);
  return request;
}
export function getOrderedPeople(params: Parameters<typeof getAllPeople>[0], custom?: boolean, ignored = false) {
  return getAllPeople(params, {
    headers: {
      'X-Unimich-People-Visibility': ignored ? 'ignored' : 'regular',
      'X-Unimich-People-Order': custom === undefined ? 'saved' : custom ? 'grouped' : 'recent',
    },
  });
}

export async function loadPersonExclusions(signal?: AbortSignal) {
  if (!authManager.authenticated || authManager.isSharedLink) return [];
  const user = authManager.user.id;
  const revision = revisions.get(user);
  const values = await read(endpoint(user, 'people-timeline'), signal);
  if (values && revisions.get(user) === revision) exclusions.set(user, values);
  return personExclusionIds();
}

export function personExclusionIds(): string[] {
  if (!authManager.authenticated || authManager.isSharedLink) return [];
  const current = exclusions.get(authManager.user.id) ?? {};
  return Object.keys(current).filter((id) => current[id] === 'true');
}
export function isPersonExcluded(id: string) {
  return authManager.authenticated && exclusions.get(authManager.user.id)?.[id] === 'true';
}
export async function togglePersonTimeline(id: string) {
  try {
    await setPeopleTimelineExcluded([id], !isPersonExcluded(id));
  } catch {
    failed();
  }
}

export async function setPeopleTimelineExcluded(ids: string[], excluded: boolean) {
  if (ids.length === 0) return;
  const user = authManager.user.id;
  const keys = ids.map((id) => user + '.' + id);
  if (keys.some((key) => saving.has(key))) throw new Error('People preferences update in progress');
  const patch = Object.fromEntries(ids.map((id) => [id, String(excluded)]));
  for (const key of keys) saving.add(key);
  try {
    await write(endpoint(user, 'people-timeline'), patch);
    revisions.set(user, (revisions.get(user) ?? 0) + 1);
    exclusions.set(user, { ...exclusions.get(user), ...patch });
    queryClient.removeQueries({ queryKey: ['search', 'random-photos'], type: 'inactive' });
    for (const key of ['explore-home', 'explore-topics', 'theme-counts']) {
      queryClient.removeQueries({ queryKey: [key, user] });
    }
  } finally {
    for (const key of keys) saving.delete(key);
  }
}

export async function loadPeopleHeadings() {
  const snapshot = await read(endpoint(authManager.user.id, 'people-headings'));
  if (!snapshot) return;
  const { headingOrder, ...titles } = snapshot;
  const order: string[] = headingOrder ? JSON.parse(headingOrder) : [];
  return { titles, order };
}
export type PeoplePlacement = { previous: string[]; next: string[] };
export function savePeopleHeadings(user: string, patch: Values, placement?: PeoplePlacement) {
  const url = endpoint(user, 'people-headings');
  if (!placement) return write(url, patch);

  // 跨组落位先保存顺序，改组成功后再一起显示，避免分页刷新读到旧顺序。
  return queueOrderUpdate(user, async () => {
    const orderUrl = endpoint(user, 'people');
    await write(orderUrl, { order: placement.next.join(',') });
    try {
      await write(url, patch);
    } catch (error) {
      await write(orderUrl, { order: placement.previous.join(',') });
      throw error;
    }
    displayOrder(user, placement.next);
  });
}

const ignoredByUser = new SvelteMap<string, Values>();
export function isIgnoredPerson(id: string) {
  return authManager.authenticated && ignoredByUser.get(authManager.user.id)?.[id] === 'true';
}
export async function loadIgnoredPeople() {
  if (!authManager.authenticated || authManager.isSharedLink) return;
  const user = authManager.user.id;
  const before = ignoredByUser.get(user);
  const values = await read(endpoint(user, 'people-ignored'));
  if (values && before === ignoredByUser.get(user)) ignoredByUser.set(user, values);
}
export async function setIgnoredPeople(ids: string[], ignored: boolean) {
  const user = authManager.user.id;
  const patch = Object.fromEntries(ids.map((id) => [id, String(ignored)]));
  await write(endpoint(user, 'people-ignored'), patch);
  ignoredByUser.set(user, { ...ignoredByUser.get(user), ...patch });
}

export function graphPreferences(user: string) {
  const url = endpoint(user, 'people-graph');
  return { load: () => read(url), save: (patch: Values) => write(url, patch) };
}
