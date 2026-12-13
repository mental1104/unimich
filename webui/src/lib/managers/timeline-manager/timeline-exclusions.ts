import type { timelineExclusions } from '#lib/queries/collection.query.ts';
import { getBaseUrl, type TimeBucketAssetResponseDto, type TimeBucketsResponseDto } from '@immich/sdk';
import type { TimelineManagerOptions } from './types';

// 月计数与分月加载复用同一次规则解析结果，避免动态搜索在翻页中途改变。
export async function postTimeline<T extends 'bucket' | 'buckets'>(
  path: T,
  options: TimelineManagerOptions & { timeBucket?: string },
  scope: Awaited<ReturnType<typeof timelineExclusions>>,
  signal?: AbortSignal,
  random?: { after?: string; selectedIds?: string[] },
): Promise<T extends 'bucket' ? TimeBucketAssetResponseDto : TimeBucketsResponseDto[]> {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(options)) {
    if (typeof value === 'string' || typeof value === 'boolean') query.set(key, String(value));
  }
  const response = await fetch(`${getBaseUrl()}/fork/timeline/${path}?${query}`, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(
      options.timeBucket === 'random'
        ? {
            ...scope,
            selectedIds: random?.selectedIds,
            forkShuffle: { seed: options.shuffleSeed, after: random?.after },
          }
        : scope,
    ),
    signal,
  });
  if (!response.ok) throw new Error(`Timeline failed: ${response.status}`);
  return response.json();
}
