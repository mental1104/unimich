import { asMutation } from '#lib/queries/client.ts';
import { getBaseUrl } from '@immich/sdk';
import { infiniteQueryOptions, queryOptions } from '@tanstack/svelte-query';

export interface GeoPoint {
  latitude: number;
  longitude: number;
}
export interface GeoHeatPoint extends GeoPoint {
  id: string;
  count: number;
}
export interface GeoHeatBounds {
  west: number;
  east: number;
  south: number;
  north: number;
}
export interface GeoPhoto extends Partial<GeoPoint> {
  id: string;
  takenAt: string;
  localDateTime: string;
  camera: string;
  iso?: number;
  fNumber?: number;
  fileName: string;
  batch?: string;
  embedded?: boolean;
}
export type GeoMode = 'missing' | 'filled';
interface GeoPage {
  items: GeoPhoto[];
  nextCursor?: string;
}
interface GeoFilters {
  camera: string;
  year: string;
  albumId: string;
}
export interface GeoWindow {
  from: string;
  until: string;
}
export interface GeoBatch {
  ids: string[];
  batch: string;
}

export class GeoFillError extends Error {
  constructor(readonly status: number) {
    super('Location request failed');
  }
}

async function request<T>(path: string, options: RequestInit): Promise<T> {
  const response = await fetch(`${getBaseUrl()}/fork/geo-fill${path}`, {
    credentials: 'include',
    cache: 'no-store',
    ...options,
  });
  if (!response.ok) throw new GeoFillError(response.status);
  return response.status === 204 ? (undefined as T) : response.json();
}

const key = ['fork-geo-fill'];
export const getGeoOptionsQuery = () =>
  queryOptions({
    queryKey: [...key, 'options'],
    queryFn: ({ signal }) => request<{ cameras: string[]; years: number[] }>('/options', { signal }),
    gcTime: 0,
  });

function page(filters: Record<string, string>, cursor: string | undefined, signal: AbortSignal) {
  const params = new URLSearchParams();
  for (const [k, v] of Object.entries(filters)) if (v) params.set(k, v);
  if (cursor) params.set('cursor', cursor);
  return request<GeoPage>('?' + params, { signal });
}

export const getGeoPhotosQuery = (mode: GeoMode, filters: GeoFilters) =>
  infiniteQueryOptions({
    queryKey: [...key, mode, filters],
    gcTime: 0,
    initialPageParam: undefined as string | undefined,
    queryFn: ({ signal, pageParam }) => page({ mode, ...filters }, pageParam, signal),
    getNextPageParam: (last) => last.nextCursor || undefined,
  });

export const getGeoReferencesQuery = (range: GeoWindow | undefined) =>
  queryOptions({
    queryKey: [...key, 'references', range],
    enabled: !!range,
    gcTime: 0,
    queryFn: async ({ signal }) => {
      const items: GeoPhoto[] = [];
      if (!range) return items;
      const seen = new Set<string>();
      let cursor: string | undefined;
      // 必须读完同一窗口的所有页，避免截断后把并非最近的照片当作建议。
      do {
        const result = await page({ mode: 'references', ...range }, cursor, signal);
        items.push(...result.items);
        cursor = result.nextCursor;
        if (cursor && seen.has(cursor)) throw new Error('Repeated location cursor');
        if (cursor) seen.add(cursor);
      } while (cursor);
      return items;
    },
  });

// 省略范围只取常拍地点。视口请求始终有四条边，避免将世界视图误作常拍地点。
export const getGeoHeatQuery = (enabled: boolean, bounds?: GeoHeatBounds | null) =>
  queryOptions({
    queryKey: [...key, 'heat', bounds === undefined ? 'frequent' : bounds],
    enabled,
    staleTime: 60_000,
    gcTime: 0,
    queryFn: async ({ signal }) => {
      const params = new URLSearchParams();
      if (bounds) for (const [edge, value] of Object.entries(bounds)) params.set(edge, String(value));
      const result = await request<{ items: GeoHeatPoint[] }>(bounds ? '/heat?' + params : '/heat', { signal });
      return result.items;
    },
  });

type Command =
  | { action: 'confirm'; data: GeoPoint & { ids: string[] } }
  | { action: 'undo'; data: GeoBatch }
  | { action: 'embed'; data: { id: string; batch: string } };
export const geoFillMutation = () =>
  asMutation(
    async ({ action, data }: Command) =>
      request<{ batch: string } | undefined>('/' + action, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data),
      }),
    { meta: { error: { toast: false } } },
  );
