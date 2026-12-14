import { getBaseUrl } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

export type PhotographyProgress = {
  available: boolean;
  phase: 'running' | 'publishing' | 'idle' | 'error';
  device: 'nas' | 'mac' | 'cuda' | 'cpu';
  generatedAt: string;
  total: number;
  completed: number;
  deferred: number;
  failed: number;
  batchSize: number;
  batchDone: number;
};

async function getPhotographyProgress({ signal }: { signal: AbortSignal }): Promise<PhotographyProgress> {
  const response = await fetch(getBaseUrl() + '/admin/fork/photography-progress', {
    credentials: 'include',
    cache: 'no-store',
    signal,
  });
  if (!response.ok) throw new Error('Photography progress unavailable');
  const data: PhotographyProgress = await response.json();
  if (
    !data.available ||
    !Number.isFinite(Date.parse(data.generatedAt)) ||
    !['running', 'publishing', 'idle', 'error'].includes(data.phase) ||
    !['nas', 'mac', 'cuda', 'cpu'].includes(data.device) ||
    [data.total, data.completed, data.deferred, data.failed, data.batchSize, data.batchDone].some(
      (n) => !Number.isSafeInteger(n) || n < 0,
    ) ||
    data.completed + data.deferred + data.failed > data.total ||
    data.batchSize > data.total ||
    data.batchDone > data.batchSize
  )
    throw new Error('Invalid photography progress');
  return data;
}

export const getPhotographyProgressQuery = () =>
  queryOptions({
    queryKey: ['photography-progress'],
    queryFn: getPhotographyProgress,
    structuralSharing: false,
    retry: false,
  });
