import type { CompositionAnalysis } from '#lib/components/asset-viewer/composition-geometry.ts';
import { asMutation, queryClient } from '#lib/queries/client.ts';
import type { Point } from '#lib/utils/container-utils.ts';
import { AssetTypeEnum, AssetVisibility, getAssetInfo, getBaseUrl } from '@immich/sdk';
import { infiniteQueryOptions, queryOptions } from '@tanstack/svelte-query';

export const framingKey = 'framing';
export const framingTopics = ['snow', 'portrait'] as const;
export const framingModes = ['featured', 'all', 'review'] as const;
export type FramingMode = (typeof framingModes)[number];
export type Topic = (typeof framingTopics)[number];
export type Label = 'yes' | 'no' | 'unsure' | 'example';
export type PortraitGuide = {
  source?: 'pose' | 'outline' | 'group';
  scenic?: PortraitGuide;
  patterns?: string[];
  body: { from: Point; to: Point };
  axis?: { from: Point; to: Point };
  target: Point;
  reference: Point;
  point?: boolean;
  eyes?: boolean;
  head?: Point;
  layout: string;
  lesson?: string;
  aligned?: boolean;
};
export type FramingEntry = {
  portraitGuide?: PortraitGuide;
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

async function request<T>(
  path: string,
  signal: AbortSignal,
  body?: (Correction | { choice: SubjectChoice | null }) & { version: string },
): Promise<T> {
  const response = await fetch(getBaseUrl() + '/fork/framing' + path, {
    credentials: 'include',
    cache: 'no-store',
    signal,
    ...(body && { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }),
  });
  if (!response.ok) throw new FramingError(response.status);
  return response.json();
}
export function portraitGuideQuery(owner: string, id: string, revision: string) {
  return queryOptions({
    queryKey: [framingKey, owner, 'portrait-guide', id, revision],
    retry: false,
    gcTime: 0,
    queryFn: async ({ signal }) => {
      const entry = await request<FramingEntry>('/' + encodeURIComponent(id), signal);
      return entry.id === id ? (entry.portraitGuide ?? null) : null;
    },
  });
}
export function readFramingPage(topic: Topic, mode: FramingMode, offset: number, signal: AbortSignal, limit = 48) {
  return request<FramePage>(
    '?' + new URLSearchParams({ topic, mode, offset: String(offset), limit: String(limit) }),
    signal,
  );
}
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

export class FramingError extends Error {
  constructor(readonly status: number) {
    super('Framing request failed: ' + status);
  }
}

export const subjectRoles = ['single', 'group', 'overall', 'uncertain'] as const;
export const lightTypes = ['bright', 'dark', 'layered', 'balanced'] as const;
export type SubjectRole = (typeof subjectRoles)[number];
export type LightType = (typeof lightTypes)[number];
export type SubjectFilter = SubjectRole | LightType | 'scenes' | 'all';
export type SubjectChoice = { role: SubjectRole; points: Point[] };
export type ReviewObject = Point & {
  classId: number;
  score: number;
  area: number;
  density: number;
  delta: number | null;
  outline?: Point[];
};
export type SubjectEntry = {
  id: string;
  version: string;
  scene?: string;
  choice?: SubjectChoice | null;
  review: {
    role: SubjectRole;
    light: LightType;
    a50: number;
    vertical: number;
    bands: number[];
    spots: (Point & { mass: number })[];
    objects: ReviewObject[];
    picks: number[];
    heat?: string;
    truncated: boolean;
  };
};

const subjectKey = (owner: string) => [framingKey, owner, 'subjects'];
type SubjectPage = { items: SubjectEntry[]; nextOffset: number | null };

export const getSubjectsQuery = (owner: string, filter: SubjectFilter) =>
  infiniteQueryOptions({
    queryKey: [...subjectKey(owner), 'list', filter],
    gcTime: 0,
    initialPageParam: 0,
    queryFn: ({ signal, pageParam }) =>
      request<SubjectPage>(
        '/subjects?' + new URLSearchParams({ filter, offset: String(pageParam), limit: '36' }),
        signal,
      ),
    getNextPageParam: (last) => last.nextOffset ?? undefined,
  });

async function readSubject(
  { id, version }: Pick<SubjectEntry, 'id' | 'version'>,
  signal: AbortSignal,
  choice?: SubjectChoice | null,
) {
  const value = await request<SubjectEntry>(
    '/subjects/' + encodeURIComponent(id),
    signal,
    choice === undefined ? undefined : { version, choice },
  );
  if (value.id !== id || !value.version || value.version !== version) throw new FramingError(409);
  return value;
}

export const getSubjectQuery = (owner: string, entry: Pick<SubjectEntry, 'id' | 'version'>) =>
  queryOptions({
    queryKey: [...subjectKey(owner), 'detail', entry.id, entry.version],
    queryFn: ({ signal }) => readSubject(entry, signal),
    gcTime: 0,
  });

export const saveSubjectMutation = () =>
  asMutation(
    async ({
      entry,
      choice,
      signal,
    }: {
      owner: string;
      entry: SubjectEntry;
      choice: SubjectChoice | null;
      signal: AbortSignal;
    }) => readSubject(entry, signal, choice),
    {
      meta: { error: { toast: false } },
      gcTime: 0,
      onSuccess: (value, [{ owner, signal }]) => {
        if (!signal.aborted) queryClient.setQueryData(getSubjectQuery(owner, value).queryKey, value);
      },
    },
  );

export type ScenePair = [SubjectEntry, SubjectEntry];
export const getScenePairQuery = (owner: string, pair?: ScenePair) =>
  queryOptions({
    queryKey: [...subjectKey(owner), 'pair', pair?.map(({ id, version }) => [id, version])],
    enabled: !!pair,
    gcTime: 0,
    queryFn: ({ signal }) => {
      if (!pair || pair[0].id === pair[1].id || !pair[0].scene || pair[0].scene !== pair[1].scene)
        throw new FramingError(409);
      return Promise.all(
        pair.map(async (item) => {
          const [asset, entry] = await Promise.all([
            getAssetInfo({ id: item.id }, { signal }),
            readSubject(item, signal),
          ]);
          if (
            asset.id !== item.id ||
            asset.ownerId !== owner ||
            asset.type !== AssetTypeEnum.Image ||
            asset.visibility !== AssetVisibility.Timeline ||
            asset.isTrashed ||
            entry.scene !== item.scene
          )
            throw new FramingError(409);
          return { asset, entry };
        }),
      );
    },
  });

export function studioFrameQuery(owner: string, id: string) {
  return queryOptions({
    queryKey: [framingKey, owner, 'studio', id],
    enabled: !!id,
    gcTime: 0,
    retry: false,
    queryFn: async ({ signal }) => {
      const entry = await request<FramingEntry>('/' + encodeURIComponent(id), signal);
      return entry.id === id ? entry : null;
    },
  });
}
