import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { toISOYearMonthUTC } from '#lib/utils/timeline-util.ts';
import { getTimeBucket } from '@immich/sdk';
import { postTimeline } from '../timeline-exclusions.ts';
import { TimelineManager } from '../timeline-manager.svelte';
import type { TimelineMonth } from '../timeline-month.svelte';
import type { TimelineManagerOptions } from '../types';

export async function loadFromTimeBuckets(
  timelineManager: TimelineManager,
  timelineMonth: TimelineMonth,
  options: TimelineManagerOptions,
  signal: AbortSignal,
): Promise<void> {
  if (timelineMonth.getFirstAsset()) {
    return;
  }

  const timeBucket = toISOYearMonthUTC(timelineMonth.yearMonth);
  const { sceneStacks, ...nativeOptions } = options;
  const bucketResponse = timelineManager.exclusions
    ? await postTimeline('bucket', { ...nativeOptions, timeBucket }, timelineManager.exclusions, signal)
    : await getTimeBucket(
        {
          ...authManager.params,
          ...nativeOptions,
          timeBucket,
        },
        { signal },
      );

  if (!bucketResponse || signal.aborted) {
    return;
  }

  const membershipAlbumId =
    options.timelineAlbumId ??
    (options.withStacked && bucketResponse.stack?.some(Boolean) ? options.albumId : undefined);
  if (membershipAlbumId) {
    const albumAssets = await getTimeBucket(
      {
        ...authManager.params,
        albumId: membershipAlbumId,
        timeBucket,
      },
      { signal },
    );
    if (!albumAssets || signal.aborted) {
      return;
    }
    const members = options.timelineAlbumId ? timelineManager.albumAssets : timelineManager.albumStackAssetIds;
    for (const id of albumAssets.id) {
      members.add(id);
    }
  }

  const visible = sceneStacks
    ? await timelineManager.sceneStacks.prepare(timelineMonth, bucketResponse, signal)
    : bucketResponse;
  if (signal.aborted) {
    return;
  }
  const unprocessedAssets = timelineMonth.addAssets(visible, true);
  timelineManager.sceneStacks.decorate(timelineMonth);
  if (unprocessedAssets.length > 0) {
    console.error(
      `Warning: getTimeBucket API returning assets not in requested month: ${timelineMonth.yearMonth.month}, ${JSON.stringify(
        unprocessedAssets.map((unprocessed) => ({
          id: unprocessed.id,
          localDateTime: unprocessed.localDateTime,
        })),
      )}`,
    );
  }
}
