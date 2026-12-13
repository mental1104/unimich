import { getBaseUrl } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

export type SceneProgress = {
  available: boolean;
  phase: string;
  generatedAt: string;
  candidates: number;
  successful: number;
  failed: number;
  published: number;
};
async function getSceneProgress({ signal }: { signal: AbortSignal }): Promise<SceneProgress> {
  const response = await fetch(getBaseUrl() + '/admin/fork/scene-progress', { credentials: 'include', signal });
  if (!response.ok) throw new Error('Scene progress unavailable');
  const data: SceneProgress = await response.json();
  if (
    !data.available ||
    !Number.isFinite(Date.parse(data.generatedAt)) ||
    [data.candidates, data.successful, data.failed, data.published].some((n) => !Number.isSafeInteger(n) || n < 0) ||
    data.successful + data.failed > data.candidates
  )
    throw new Error('Invalid scene progress');
  return data;
}

export const sceneProgressKey = ['scene-progress'] as const;
export const getSceneProgressQuery = () =>
  queryOptions({ queryKey: sceneProgressKey, queryFn: getSceneProgress, retry: false });
