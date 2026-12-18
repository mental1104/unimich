import { eventManager } from '#lib/managers/event-manager.svelte.ts';
import { getAssetInfo, updateAsset, updateAssets } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

// 版本条只返回摘要。查看当前版本时补取其对焦信息，翻片后不保留旧文件详情。
export const getStackPhotoDetails = (userId: string, id: string, checksum: string) =>
  queryOptions({
    queryKey: ['stack-photo-details', userId, id, checksum],
    queryFn: ({ signal }) => getAssetInfo({ id }, { signal }),
    retry: false,
    gcTime: 0,
  });

export async function saveAssetRating(ids: string[], rating: number | null) {
  if (ids.length === 0) return;
  if (ids.length === 1) {
    const asset = await updateAsset({ id: ids[0], updateAssetDto: { rating } });
    eventManager.emit('AssetUpdate', asset);
  } else {
    await updateAssets({ assetBulkUpdateDto: { ids, rating } });
  }
  eventManager.emit('PhotosChanged', ids, { rating });
}
