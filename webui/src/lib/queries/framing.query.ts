import type { CompositionAnalysis } from '#lib/components/asset-viewer/composition-geometry.ts';
import type { Point } from '#lib/utils/container-utils.ts';
import { getAssetInfo, getBaseUrl } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

export const framingKey = 'framing';
export const framingTopics = ['snow', 'portrait'] as const;
export const framingModes = ['featured', 'all', 'review'] as const;
export type FramingMode = (typeof framingModes)[number];
export type Topic = (typeof framingTopics)[number];
export type Label = 'yes' | 'no' | 'unsure' | 'example';
export type FramingEntry = {
  id: string;
  version: string;
  snow: number;
  portrait: number;
  analysis?: CompositionAnalysis;
  snowLabel?: Label;
  portraitLabel?: Label;
  manual?: Point;
};
export type Correction = { topic: Topic; label?: Label | 'reset'; manual?: Point | null };
export type FramePage = { items: FramingEntry[]; nextOffset: number | null };

async function request<T>(path: string, signal: AbortSignal, body?: Correction & { version: string }): Promise<T> {
  const response = await fetch(getBaseUrl() + '/fork/framing' + path, {
    credentials: 'include',
    cache: 'no-store',
    signal,
    ...(body && { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }),
  });
  if (!response.ok) throw new Error('Framing request failed: ' + response.status);
  return response.json();
}
export function readFramingPage(topic: Topic, mode: FramingMode, offset: number, signal: AbortSignal, limit = 48) {
  return request<FramePage>(
    '?' + new URLSearchParams({ topic, mode, offset: String(offset), limit: String(limit) }),
    signal,
  );
}
export const getFramingCoverQuery = (owner: string, topic: Topic) =>
  queryOptions({
    queryKey: [framingKey, owner, topic, 'cover'],
    queryFn: ({ signal }) => readFramingPage(topic, 'featured', 0, signal, 1),
    retry: false,
    gcTime: 0,
  });
export function saveCorrection(entry: FramingEntry, fields: Correction, signal: AbortSignal) {
  return request<FramingEntry>('/' + encodeURIComponent(entry.id), signal, { ...fields, version: entry.version });
}
export async function reviewDetails(id: string, signal: AbortSignal) {
  const [asset, entry] = await Promise.all([
    getAssetInfo({ id }, { signal }),
    request<FramingEntry>('/' + encodeURIComponent(id), signal),
  ]);
  if (entry.id !== id || asset.id !== id) throw new Error('Unexpected asset');
  return { asset, entry };
}
// 标注改变排序时，不能用页内下标作为资产身份。
export function mergeFramingPage(items: FramingEntry[], page: FramePage) {
  const map = new Map(items.map((item) => [item.id, item]));
  for (const item of page.items) map.set(item.id, item);
  return [...map.values()];
}
