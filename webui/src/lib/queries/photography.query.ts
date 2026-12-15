import type { CompositionAnalysis } from '#lib/components/asset-viewer/composition-geometry.ts';
import { asMutation } from '#lib/queries/client.ts';
import type { SubjectEntry } from '#lib/queries/framing.query.ts';
import type { Point } from '#lib/utils/container-utils.ts';
import { getBaseUrl } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

export const photographyKey = 'photography-research';
export type ResearchField = {
  id: string;
  group: string;
  unit: string;
  source: string;
  version: number;
  edges?: number[];
  unavailable?: boolean;
};
export type ResearchFilter = { field: string; bucket: string };
export type ResearchSample = {
  evidence?: {
    portraitGuide?: import('./framing.query.ts').PortraitGuide;
    outlines?: Point[][];
    guide?: { from: Point; to: Point };
    anchor?: Point;
    subject?: Point;
    review?: boolean;
    points?: CompositionAnalysis['points'];
  };
  id: string;
  version: string;
  scene?: string;
  x: number | string | null;
  y: number | string | null;
};
export type ResearchQuery = {
  portraitSummary?: boolean;
  evidence?: boolean;
  from?: string;
  to?: string;
  x: string;
  y?: string;
  filters: ResearchFilter[];
  selection: ResearchFilter[];
  sort: string;
  seed: string;
  offset: number;
  limit: number;
};
export type ResearchResult = {
  covers?: Record<string, { id: string; version: string }>;
  facets: Record<string, Record<string, number>>;
  total: number;
  valid: number;
  missingX: number;
  missingY: number;
  cells: { x: string; y: string; count: number }[];
  photos: ResearchSample[];
  matched: number;
  nextOffset: number | null;
  elapsedMs: number;
  recipe: number;
};
export type BlindPreference = {
  a: { id: string; version: string };
  b: { id: string; version: string };
  winner: string;
};
async function request<T>(path: string, signal: AbortSignal, body?: unknown, method = 'POST'): Promise<T> {
  const response = await fetch(getBaseUrl() + '/fork/photography' + path, {
    credentials: 'include',
    cache: 'no-store',
    signal,
    ...(body !== undefined && { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }),
  });
  if (!response.ok) throw new Error('Photography request failed: ' + response.status);
  return response.status === 204 ? (undefined as T) : response.json();
}
export const getResearchFieldsQuery = (owner: string) =>
  queryOptions({
    queryKey: [photographyKey, owner, 'fields'],
    queryFn: ({ signal }) => request<ResearchField[]>('/fields', signal),
  });
export const getResearchQuery = (owner: string, query: ResearchQuery) =>
  queryOptions({
    queryKey: [photographyKey, owner, 'query', query],
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
    queryFn: ({ signal }) => request<ResearchResult>('/query', signal, query),
  });
export const readResearchScene = (id: string, signal: AbortSignal) =>
  request<{ items: SubjectEntry[] }>('/scenes/' + encodeURIComponent(id), signal);
export const preferenceMutation = () =>
  asMutation(
    async ({ preference, signal }: { preference: BlindPreference; signal: AbortSignal }) =>
      request<void>('/preference', signal, preference, 'PUT'),
    { meta: { error: { toast: false } } },
  );
export function bucketLabel(field: ResearchField | undefined, bucket: string, missing: string) {
  if (bucket === '__missing') return missing;
  if (!field?.edges) return bucket;
  const index = Number(bucket),
    lower = field.edges[index],
    upper = field.edges[index + 1];
  const format = (value: number) =>
    field.id === 'shutter' && value > 0 && value < 1
      ? '1/' + Math.round(1 / value)
      : Number(value.toFixed(3)).toString();
  return (
    (upper === undefined ? '≥ ' + format(lower) : format(lower) + ' – <' + format(upper)) +
    (field.unit ? ' ' + field.unit : '')
  );
}

export type Camera = { model: string; name?: string; format?: string; from?: string; to?: string; exclude?: string[] };
export type Gear = { revision: string; cameras: Camera[] };
export type Candidate = { model: string; count: number; first: string; last: string; lenses: string[] };
export type Counts = { total: number; favorites: number; rated: number; high: number };
export type ReportYear = { days: Record<string, boolean>; rows: Record<string, Record<string, Counts>> };
export type Report = { revision: string; reports: Record<string, { years: Record<string, ReportYear> }> };
export const gearQuery = (owner: string) =>
  queryOptions({
    queryKey: [photographyKey, owner, 'gear'],
    gcTime: 0,
    staleTime: 0,
    queryFn: ({ signal }) => request<Gear>('/gear', signal),
  });
export const candidatesQuery = (owner: string) =>
  queryOptions({
    queryKey: [photographyKey, owner, 'candidates'],
    gcTime: 0,
    refetchOnWindowFocus: false,
    queryFn: ({ signal }) => request<Candidate[]>('/candidates', signal),
  });
export const reportQuery = (owner: string, revision: string) =>
  queryOptions({
    queryKey: [photographyKey, owner, 'report', revision],
    gcTime: 0,
    staleTime: 0,
    queryFn: ({ signal }) => request<Report | { pending: true }>('/report', signal),
    refetchInterval: (q) => (q.state.data && 'pending' in q.state.data ? 2500 : false),
  });
export const registerMutation = () =>
  asMutation(async (gear: Gear) => request<Gear>('/gear', new AbortController().signal, gear, 'PUT'), {
    retry: false,
    meta: { error: { toast: false } },
  });
